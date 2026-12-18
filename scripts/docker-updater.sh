#!/usr/bin/env bash
# Only the dedicated Compose service runs this loop. Keep checkout ownership and
# use the socket's group for Docker access, including non-root deployments.
set -euo pipefail
if [[ ${1:-} != worker ]]; then
    [[ -d .git && -S /var/run/docker.sock ]] || { echo "需要 Git 工作区和 Docker 套接字" >&2; exit 1; }
    chown "$(stat -c %u .git)" /run/proofgate-events
    chmod 0755 /run/proofgate-events
    exec su-exec "$(stat -c %u .git):$(stat -c %g /var/run/docker.sock)" bash "$0" worker
fi
export HOME=/tmp
: "${PROOFGATE_EVENTS:?missing update events directory}"
: "${COMPOSE_PROJECT_NAME:?missing Compose project name}"
git rev-parse --verify HEAD >/dev/null
docker version >/dev/null
docker compose version
docker buildx version

post() {
    curl -q -fs --max-time 8 --max-filesize 64 --unix-socket /run/proofgate/updates.sock \
        -X POST "http://localhost/$1"
}

poll='poll?resume'
if [[ -s backups/docker-update/armed && -s $PROOFGATE_EVENTS/hold ]]; then
    if read -r job < "$PROOFGATE_EVENTS/hold" && [[ $job =~ ^[a-zA-Z0-9_-]{16}$ ]] &&
        PROOFGATE_JOB="$job" bash scripts/docker-update.sh --resume; then
        # The next resume poll reconciles the durable terminal event.
        echo "恢复流程完成，等待更新服务重新连接"
    fi
fi
while true; do
    # The backup helper may still hold the volume after the worker exits.
    # Retry only the pre-cutover restart while the app remains unreachable.
    if [[ $poll == 'poll?resume' && -s backups/docker-update/stopping ]] &&
        read -r job _ < backups/docker-update/stopping && [[ $job =~ ^[a-zA-Z0-9_-]{16}$ ]]; then
        PROOFGATE_JOB="$job" bash scripts/docker-update.sh --resume || echo "恢复旧容器失败，请按 docs/RECOVERY.md 处理" >&2
    fi
    if [[ -e backups/docker-update/pending || -e backups/docker-update/stopping ]]; then poll='poll?pending'; fi
    if ! job=$(post "$poll"); then
        poll='poll?resume'
        sleep 15
        continue
    fi
    poll=poll
    if [[ $job =~ ^([a-zA-Z0-9_-]{16})([[:space:]](check|upgrade|rollback|program)([[:space:]]([a-zA-Z0-9_-]{16}))?)?$ ]]; then
        job=${BASH_REMATCH[1]}
        kind=${BASH_REMATCH[3]:-auto}
        source_id=${BASH_REMATCH[5]:-}
        args=()
        if [[ $kind == check ]]; then args=(--check); fi
        if [[ $kind == rollback ]]; then args=(--rollback "$source_id"); fi
        if [[ $kind == program ]]; then args=(--program "$source_id"); fi
        result=failed
        if previous=$(git rev-parse HEAD) && PROOFGATE_JOB="$job" bash scripts/docker-update.sh "${args[@]}"; then
            if [[ $kind == check ]]; then result=checked
            elif [[ $kind == rollback || $kind == program ]]; then result=rolledback
            elif [[ $(git rev-parse HEAD) == "$previous" ]]; then result=current
            else result=updated
            fi
        elif [[ -e backups/docker-update/pending ]]; then
            result=blocked
        elif [[ $kind != rollback && $kind != program && -f $PROOFGATE_EVENTS/rolledback && $(cat "$PROOFGATE_EVENTS/rolledback") == "$job" ]]; then
            result=rolledback
        fi
        echo "ProofGate update $job: $result"
        poll='poll?resume'
        for ((attempt=0; attempt<12; attempt++)); do
            if post "result/$job/$result"; then break; fi
            sleep 5
        done
    fi
    sleep 3
done
