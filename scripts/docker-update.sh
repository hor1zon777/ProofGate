#!/usr/bin/env bash
# Run from a dedicated Linux Git checkout with the stock Compose configuration.
set -euo pipefail
umask 077
export GIT_TERMINAL_PROMPT=0
cd "$(dirname "$0")/.."

die() { echo "ProofGate: $*" >&2; exit 1; }
compose() { docker compose -f compose.yaml "$@"; }

# Resolve one release per job. The admin can choose a transport, never the
# repository. A prefix mirror is not authoritative for the release tag.
fetch_release() {
    local route=direct source=origin download=origin endpoint selected advertised
    local -a remote_git=(git)
    if [[ -n ${PROOFGATE_JOB:-} ]]; then
        failure=proxy_config_error
        route=$(curl -q -fsS --noproxy '*' --max-time 8 --max-filesize 512 \
            --unix-socket /run/proofgate/updates.sock "http://localhost/github-proxy/$PROOFGATE_JOB")
    fi
    if [[ $route != direct ]]; then
        source=$(git remote get-url origin)
        [[ $source =~ ^https://github\.com/[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+/?$ ]] ||
            die "加速仅支持无凭据的 GitHub HTTPS 仓库"
        source=${source%/}
        download=$source
        # Revalidate the socket response independently. Never export a
        # process-wide proxy or modify Git configuration on the host.
        local authority='([a-zA-Z0-9.-]+|\[[0-9a-fA-F:]+\])(:[0-9]{1,5})?'
        local forward="^forward (https?|socks5h)://$authority$"
        local prefix="^prefix https://$authority(/[a-zA-Z0-9_-][a-zA-Z0-9._-]*)*$"
        endpoint=${route#* }
        remote_git=(timeout -k 5 180 git -c credential.helper= -c http.extraHeader=
            -c http.sslVerify=true -c http.followRedirects=false -c fetch.fsckObjects=true)
        if [[ $route =~ $forward ]]; then
            remote_git+=(-c "http.proxy=$endpoint")
            event proxy_forward
        elif [[ $route =~ $prefix ]]; then
            download="$endpoint/$source"
            event proxy_prefix
        else
            die "GitHub 加速代理配置无效"
        fi
    fi
    failure=check_error
    if [[ $route != direct ]]; then failure=proxy_tags_error; fi
    selected=$("${remote_git[@]}" ls-remote --tags --refs "$source" 'v*' |
        awk '$2 ~ /^refs\/tags\/v[0-9]+\.[0-9]+(\.[0-9]+)?$/ {sub(/^refs\/tags\//,"",$2); print $2,$1}' |
        sort -V | tail -n 1)
    read -r tag advertised <<< "$selected"
    [[ -n $tag && $advertised =~ ^[0-9a-f]{40}([0-9a-f]{24})?$ ]] || die "未找到正式版本标签"
    if [[ $route != direct ]]; then failure=proxy_fetch_error; fi
    "${remote_git[@]}" fetch --no-tags "$download" "refs/tags/$tag"
    # --refs advertises the tag object, not the peeled commit for annotated tags.
    failure=tag_mismatch
    [[ $(git rev-parse --verify FETCH_HEAD) == "$advertised" ]] || die "下载的标签与源仓库不一致"
    target=$(git rev-parse --verify "$advertised^{commit}")
    failure=check_error
}

event() {
    if [[ -n ${PROOFGATE_JOB:-} ]]; then
        printf '%s %s %s\n' "$PROOFGATE_JOB" "$(date +%s)" "$1" >> "$PROOFGATE_EVENTS/events" ||
            echo "无法记录更新事件 $1" >&2
    fi
}

build_log() {
    # Pass full diagnostic output to Docker logs only. The web log uses
    # fixed event names, never arbitrary text from the build context.
    local line code
    local -A seen=()
    while IFS= read -r line; do
        printf '%s\n' "$line"
        case "$line" in
            *'RUN npm ci'*) code=npm ;;
            *'RUN npm run build'*) code=frontend ;;
            *'RUN go mod download'*) code=modules ;;
            *'go build -trimpath'*) code=backend ;;
            *'exporting to image'*) code='export' ;;
            *) continue ;;
        esac
        if [[ ! ${seen[$code]:-} ]]; then event "$code"; seen[$code]=1; fi
    done
}

# Read only the selected tag's section, never execute or render release text.
report_release() {
    local tag=$1 target=$2 state=$3 notes=''
    if [[ -z ${PROOFGATE_JOB:-} ]]; then return; fi
    if git cat-file -e "$target:CHANGELOG.md" 2>/dev/null; then
        notes=$(git show "$target:CHANGELOG.md" | LC_ALL=C awk -v tag="$tag" '
            { sub(/\r$/, "") }
            /^## / { active=($2==tag); next }
            active && NF && size+length($0)+1<=30000 {print; size+=length($0)+1}
        ')
    fi
    if [[ -z $notes ]]; then
        notes=$(git log -1 --format='- %s' "$target" | LC_ALL=C awk 'length<=30000')
    fi
    printf '%s' "$notes" | curl -q -fsS --max-time 8 --unix-socket /run/proofgate/updates.sock \
        --data-binary @- "http://localhost/release/$PROOFGATE_JOB/$tag/$target/$state"
}

healthy() {
    local body
    if [[ -n ${PROOFGATE_JOB:-} ]]; then
        local endpoint=healthz
        if [[ ${1:-} == before ]]; then endpoint="ready/$PROOFGATE_JOB"; fi
        if [[ ${1:-} == before && -n ${rollback_id:-} ]]; then endpoint+="?source=$rollback_id"; fi
        if [[ ${1:-} == before && ${mode:-} == program ]]; then endpoint+="&mode=program&schema=$schema"; fi
        if [[ ${1:-} == candidate ]]; then endpoint="probe/$PROOFGATE_JOB"; fi
        body=$(curl -q -fsS --max-time 5 --unix-socket /run/proofgate/updates.sock "http://localhost/$endpoint") || return 1
    else
        body=$(curl -q -fsS --max-time 5 "${PROOFGATE_HEALTH_URL:-http://127.0.0.1:8787/healthz}") || return 1
    fi
    [[ $body == '{"ok":true}' ]]
}

wait_for_service() {
    local expected=$1 phase=$2 id attempt good=0
    for ((attempt=0; attempt<30; attempt++)); do
        id=$(compose ps --status running -q proofgate) || id=''
        if [[ -n $id && $(docker inspect -f '{{.Image}}' "$id") == "$expected" ]] && healthy "$phase"; then
            good=$((good+1))
            if [[ $phase != candidate || $good -ge 3 ]]; then return 0; fi
        else
            good=0
        fi
        sleep 2
    done
    return 1
}

recreate() {
    compose up -d --no-build --pull never --no-deps --force-recreate proofgate
}

rollback() {
    event rollback
    # Never replay a partially completed restore after another interruption.
    mv "$state/armed" "$state/recovering" || return 1
    compose stop proofgate || return 1
    local users
    users=$(docker ps -q --filter volume=proofgate-state) || return 1
    [[ -z $users && $(git rev-parse HEAD) == "$current" ]] || return 1
    event restore
    # Extract into an empty directory on the same volume, then swap names.
    # Never overlay old SQLite files onto a migrated database or discard it.
    docker run --rm -i --network none --read-only --user 0:0 \
        -v proofgate-state:/var/lib/proofgate -w /var/lib/proofgate \
        --entrypoint sh "$image" -ec '
        stage="restore-$1"
        failed="failed-$1"
        test -d data && test ! -L data && test ! -e "$failed" || exit 1
        mkdir -m 0700 "$stage"
        tar -xpf - -C "$stage"
        test -f "$stage/data/master.key"
        test -f "$stage/data/ACTIVE"
        active=$(cat "$stage/data/ACTIVE")
        case "$active" in ""|*[!a-zA-Z0-9_-]*) exit 1;; esac
        test -f "$stage/data/db/$active/platform.sqlite"
        mv data "$failed"
        mv "$stage/data" data
        rmdir "$stage"
    ' restore "$PROOFGATE_JOB" < "$state/pending.tar" || return 1
    event restart
    docker image tag "$image" proofgate:local || return 1
    rm -f -- "$PROOFGATE_EVENTS/hold" || return 1
    recreate || return 1
    event verify_old
    wait_for_service "$image" restored || return 1
    printf '%s\n' "$PROOFGATE_JOB" > "$PROOFGATE_EVENTS/rolledback" || return 1
    rm "$state/recovering" "$state/pending" || return 1
    if [[ -n ${rollback_id:-} ]]; then event rollback_aborted; else event rolledback; fi
}

# Until stopping is renamed to armed, no migration or data replacement can
# have started. Restart precisely the original container, never unpack a tar.
restart_original() {
    if [[ -n ${PROOFGATE_JOB:-} ]]; then
        [[ ! -e $PROOFGATE_EVENTS/hold || $(cat "$PROOFGATE_EVENTS/hold") == "$PROOFGATE_JOB" ]] || return 1
        rm -f -- "$PROOFGATE_EVENTS/hold" || return 1
    fi
    docker start "$restart" && wait_for_service "$image" restored || return 1
    if [[ -n ${PROOFGATE_JOB:-} ]]; then
        rm -f -- "$state/state.tar.part" "$state/pending" "$state/stopping" || return 1
    fi
    event resumed
}

resume_stopping() {
    local saved_job image current restart users
    [[ ! -e $state/armed && ! -e $state/recovering ]] || return 1
    read -r saved_job image current _ restart < "$state/stopping" || return 1
    [[ $saved_job == "$PROOFGATE_JOB" && $saved_job =~ ^[a-zA-Z0-9_-]{16}$ &&
       $(git rev-parse HEAD) == "$current" && -n $restart &&
       $(compose ps --all -q proofgate) == "$restart" &&
       $(docker inspect -f '{{.Image}}' "$restart") == "$image" &&
       $(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/proofgate"}}{{.Name}}{{end}}{{end}}' "$restart") == proofgate-state ]] || return 1
    users=$(docker ps --no-trunc -q --filter volume=proofgate-state) || return 1
    [[ -z $users || $users == "$restart" ]] || return 1
    event interrupted
    restart_original
}

cleanup() {
    local status=$?
    trap - EXIT
    set +e
    if [[ ${trial_volume:-} =~ ^[a-f0-9]{64}$ ]]; then docker volume rm "$trial_volume" >/dev/null; fi
    rm -f -- "$state/state.tar.part"
    if ((status!=0)); then
        event "${failure:-failed}"
        if [[ $cutover == yes && -n ${PROOFGATE_JOB:-} ]]; then
            rollback || echo "自动回滚失败，请按 docs/RECOVERY.md 处理。" >&2
        elif [[ -n $restart ]]; then
            if ! restart_original; then
                echo "旧容器启动失败 $restart" > "$state/pending"
            fi
        fi
    fi
    if [[ -f $state/pending ]]; then
        event blocked
        echo "升级未完成，已暂停后续更新。请检查容器日志和 $state/pending，按 docs/RECOVERY.md 处理。" >&2
    fi
    if [[ -n $tmp ]]; then rm -rf -- "$tmp"; fi
    exit "$status"
}

# This is only invoked on worker startup, never by a web request. A matching
# hold is proof that the candidate has not yet been released to accept traffic.
resume_cutover() {
    local saved_job
    [[ -s $state/pending && -s $state/armed && ! -e $state/recovering ]] || return 1
    # Older armed records have no container ID and an empty source on upgrades.
    read -r saved_job image current rollback_id _ < "$state/armed" || return 1
    if [[ $rollback_id == - ]]; then rollback_id=''; fi
    [[ $saved_job == "$PROOFGATE_JOB" && $saved_job =~ ^[a-zA-Z0-9_-]{16}$ &&
       $(cat "$PROOFGATE_EVENTS/hold") == "$saved_job" &&
       $(docker image inspect -f '{{.Id}}' proofgate:recovery) == "$image" &&
       $(git rev-parse HEAD) == "$current" ]] || return 1
    event interrupted
    rollback
}

snapshot() {
    event stopping
    failure=backup_error
    if [[ -n ${PROOFGATE_JOB:-} ]]; then
        printf '%s %s %s %s %s\n' "$PROOFGATE_JOB" "$image" "$current" "${rollback_id:--}" "$old" > "$state/stopping.part"
        mv "$state/stopping.part" "$state/stopping"
    fi
    restart=$old
    compose stop proofgate
    event backup
    docker run --rm --network none --read-only --volumes-from "$old:ro" \
        --entrypoint tar "$image" -C /var/lib/proofgate -cf - data > "$state/state.tar.part"
    tar -tf "$state/state.tar.part" > "$tmp/contents"
    grep -Fxq 'data/master.key' "$tmp/contents" || die "备份缺少主密钥"
    grep -Fxq 'data/ACTIVE' "$tmp/contents" || die "备份缺少 ACTIVE 文件"
    local active
    active=$(tar -xOf "$state/state.tar.part" data/ACTIVE)
    [[ $active =~ ^[a-zA-Z0-9_-]+$ ]] || die "备份 ACTIVE 文件无效"
    grep -Fxq "data/db/$active/platform.sqlite" "$tmp/contents" || die "备份缺少当前数据库"
    mv "$state/state.tar.part" "$state/pending.tar"
    event verified
}

arm_cutover() {
    docker image tag "$image" proofgate:recovery
    printf '%s -> %s (%s)\nprevious image: %s\njob: %s\n' "$current" "$target" "$tag" "$image" "${PROOFGATE_JOB:-cli}" > "$state/pending"
    if [[ -n ${PROOFGATE_JOB:-} ]]; then
        printf '%s\n' "$PROOFGATE_JOB" > "$PROOFGATE_EVENTS/hold.part"
        mv "$PROOFGATE_EVENTS/hold.part" "$PROOFGATE_EVENTS/hold"
        mv "$state/stopping" "$state/armed"
    fi
    restart=
    cutover=yes
}

check_current_copy() {
    failure=compat_error
    event compat_copy
    # The probe has no host mounts, live volume, Docker socket or network.
    trial_volume=$(docker volume create --label "proofgate.rollback-check=$PROOFGATE_JOB")
    [[ $trial_volume =~ ^[a-f0-9]{64}$ ]] || die "无法创建兼容性检查卷"
    docker run --rm -i --network none --read-only --user 0:0 \
        -v "$trial_volume:/trial" --entrypoint tar "$candidate" -C /trial -xpf - data < "$state/pending.tar"
    event compat_verify
    docker run --rm --network none --read-only --tmpfs /tmp:mode=1777,nosuid,nodev \
        -v "$trial_volume:/trial" "$candidate" -data=/trial/data "-check-rollback-data=$PROOFGATE_JOB"
    docker volume rm "$trial_volume" >/dev/null
    trial_volume=''
    event compatible
}

manual_rollback() {
    local source installed installed_image checksum actual old candidate target tag=rollback schema=''
    failure=point_error
    event validate_point
    [[ $rollback_id =~ ^[a-zA-Z0-9_-]{16}$ && -n ${PROOFGATE_JOB:-} && $(cat "$PROOFGATE_EVENTS/previous") == "$rollback_id" ]] || die "回滚点不可用"
    read -r source target installed candidate installed_image checksum < "$state/previous"
    [[ $source == "$rollback_id" && $current == "$installed" && $(git branch --show-current) == main &&
        -z $changes && -z ${COMPOSE_FILE:-} && ! -e compose.override.yaml && ! -e compose.override.yml &&
        $target =~ ^[0-9a-f]{40}([0-9a-f]{24})?$ && $(docker image inspect -f '{{.Id}}' proofgate:previous) == "$candidate" ]] ||
        die "分支、镜像或部署配置与回滚点不一致"
    git merge-base --is-ancestor "$target" "$current" || die "上版源码不匹配"
    git diff --quiet "$target" "$current" -- compose.yaml || die "上版 Compose 配置不同"
    if [[ $mode == program ]]; then
        failure=schema_error
        event schema_check
        schema=$(docker run --rm --network none --read-only --tmpfs /tmp:mode=1777,nosuid,nodev "$candidate" -rollback-schema)
        [[ $schema =~ ^[a-zA-Z0-9_-]{43}$ ]] || die "旧版不支持兼容性检查"
    else
        actual=$(sha256sum "$state/state.tar")
        [[ ${actual%% *} == "$checksum" ]] || die "回滚备份校验失败"
    fi
    failure=point_error
    old=$(compose ps --status running -q proofgate)
    [[ -n $old && $old != *$'\n'* ]] || die "需要一个运行中的容器"
    image=$(docker inspect -f '{{.Image}}' "$old")
    [[ $image == "$installed_image" && $(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/proofgate"}}{{.Name}}{{end}}{{end}}' "$old") == proofgate-state ]] || die "当前镜像或数据卷不匹配"
    if [[ $mode == program ]]; then failure=schema_error; fi
    healthy before || die "回滚任务未就绪"
    tmp=$(mktemp -d)
    snapshot
    if [[ $mode == program ]]; then check_current_copy; fi
    arm_cutover
    if [[ $mode == rollback ]]; then prepare_snapshot; fi
    event restart
    failure=launch_error
    docker image tag "$candidate" proofgate:local
    recreate
    failure=health_error
    event verify_old
    wait_for_service "$candidate" candidate || die "上版健康检查超时"
    failure=activate_error
    [[ $(git rev-parse HEAD) == "$current" && -z $(git status --porcelain --untracked-files=normal) ]] || die "回滚期间工作区发生变化"
    git reset --keep "$target"
    cutover=no
    mv "$state/pending.tar" "$state/before-rollback-$PROOFGATE_JOB.tar"
    rm "$PROOFGATE_EVENTS/previous" "$state/previous"
    rm "$PROOFGATE_EVENTS/hold" "$state/armed" "$state/pending"
    event reverted
}

prepare_snapshot() {
    failure=prepare_error
    event prepare
    # Stage only the old database. Keep current audit files, keys and archives.
    docker run --rm -i --network none --read-only --user 0:0 \
        -v proofgate-state:/var/lib/proofgate -w /var/lib/proofgate \
        --entrypoint sh "$candidate" -ec '
        mkdir -m 0700 "trial-$1"
        tar -xpf - -C "trial-$1" data/ACTIVE data/db
        chown 10001:10001 "trial-$1" "trial-$1/data" "trial-$1/data/db"
    ' prepare "$PROOFGATE_JOB" < "$state/state.tar"
    docker run --rm --network none --read-only --tmpfs /tmp:mode=1777,nosuid,nodev \
        -v proofgate-state:/var/lib/proofgate "$candidate" -data=/var/lib/proofgate/data "-prepare-version-rollback=$PROOFGATE_JOB"
}

main() {
    local tag target changes old candidate checksum
    state=backups/docker-update
    mkdir -p "$state"
    exec 9>"$state/lock"
    flock -n 9 || die "无法获取更新锁，请检查 flock 或运行中的任务"
    if [[ ${1:-} == --resume && -n ${PROOFGATE_JOB:-} ]]; then
        if [[ -e $state/stopping ]]; then
            resume_stopping || die "无法确认停服前的容器，请检查 stopping 和部署状态"
        else
            resume_cutover || die "无法自动恢复中断的升级，请检查 pending"
        fi
        return
    fi
    [[ $# == 0 || ( $# == 1 && $1 == --check ) || ( $# == 2 && ( $1 == --rollback || $1 == --program ) ) ]] || die "用法: bash scripts/docker-update.sh [--check]"
    [[ ! -e $state/pending && ! -e $state/stopping ]] || die "上次升级未完成，请检查 $state/pending 和 $state/stopping"
    tmp='' restart='' cutover=no trial_volume='' mode=''
    if [[ -n ${PROOFGATE_JOB:-} ]]; then
        [[ $PROOFGATE_JOB =~ ^[a-zA-Z0-9_-]{16}$ && -d ${PROOFGATE_EVENTS:-} ]] || die "更新任务无效"
        : > "$PROOFGATE_EVENTS/events"
        chmod 0644 "$PROOFGATE_EVENTS/events"
    fi
    trap cleanup EXIT
    failure=check_error
    changes=$(git status --porcelain --untracked-files=normal)
    current=$(git rev-parse HEAD)
    rollback_id=''
    if [[ ${1:-} == --rollback || ${1:-} == --program ]]; then
        mode=${1#--}
        rollback_id=$2
        manual_rollback
        return
    fi
    event checking
    fetch_release
    if git merge-base --is-ancestor "$target" "$current"; then
        report_release "$tag" "$target" current
        event current
        echo "无需更新，当前版本已包含 $tag。"
        return
    fi
    if [[ $(git branch --show-current) != main || -n $changes || -n ${COMPOSE_FILE:-} || -e compose.override.yaml || -e compose.override.yml ]] ||
        ! git merge-base --is-ancestor "$current" "$target" || ! git diff --quiet "$current" "$target" -- compose.yaml; then
        report_release "$tag" "$target" manual
        event manual
        if [[ ${1:-} == --check && -n ${PROOFGATE_JOB:-} ]]; then return; fi
        die "请检查 main 分支、工作区和 Compose 配置，需手动升级"
    fi
    report_release "$tag" "$target" available
    event available
    echo "可更新至 $tag ($current -> $target)"
    if [[ ${1:-} == --check ]]; then return; fi

    failure=preflight_error
    old=$(compose ps --status running -q proofgate)
    [[ -n $old && $old != *$'\n'* ]] || die "需要一个运行中的 ProofGate 容器"
    image=$(docker inspect -f '{{.Image}}' "$old")
    [[ $(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/var/lib/proofgate"}}{{.Name}}{{end}}{{end}}' "$old") == proofgate-state ]] ||
        die "运行中的数据卷与默认配置不符"
    healthy before || die "当前服务未就绪，请检查健康状态、更新计划和备份任务"

    tmp=$(mktemp -d)
    failure=build_error
    event building
    git archive "$target" | tar -x -C "$tmp"
    # Keep the current image and checkout intact until the candidate builds.
    export PROOFGATE_BUILD_DIR="$tmp"
    BUILDKIT_PROGRESS=plain compose -f - build proofgate 2>&1 <<'YAML' | build_log
services:
  proofgate:
    image: proofgate:candidate
    build:
      context: ${PROOFGATE_BUILD_DIR}
YAML
    candidate=$(docker image inspect -f '{{.Id}}' proofgate:candidate)
    event built
    failure=preflight_error
    changes=$(git status --porcelain --untracked-files=normal)
    [[ -z $changes && $(compose ps --status running -q proofgate) == "$old" && $(git rev-parse HEAD) == "$current" ]] ||
        die "构建期间部署发生变化，已取消更新"
    healthy before || die "当前服务未就绪，请检查健康状态、更新计划和备份任务"

    # Capture a consistent copy including the master key, SQLite WAL and backups.
    snapshot
    arm_cutover
    checksum=$(sha256sum "$state/pending.tar")
    event launch
    failure=launch_error
    docker image tag "$candidate" proofgate:local
    recreate
    event health
    failure=health_error
    wait_for_service "$candidate" candidate || die "新版健康检查超时"
    event activate
    failure=activate_error
    # Keep the old checkout intact for rollback until the candidate is healthy.
    git merge --ff-only --no-overwrite-ignore --no-edit "$target"
    cutover=no
    docker image tag "$image" proofgate:previous
    mv "$state/pending.tar" "$state/state.tar"
    if [[ -n ${PROOFGATE_JOB:-} ]]; then
        printf '%s %s %s %s %s %s\n' "$PROOFGATE_JOB" "$current" "$target" "$image" "$candidate" "${checksum%% *}" > "$state/previous"
        printf '%s\n' "$PROOFGATE_JOB" > "$PROOFGATE_EVENTS/previous"
        chmod 0644 "$PROOFGATE_EVENTS/previous"
        rm "$PROOFGATE_EVENTS/hold" "$state/armed"
    fi
    rm "$state/pending"
    event complete
    echo "ProofGate 已更新至 $tag ($target)，健康检查通过。"
}

main "$@"
