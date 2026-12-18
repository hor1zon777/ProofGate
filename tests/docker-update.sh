#!/usr/bin/env bash
# Exercise real Git fetch/archive/merge and tar with a simulated Docker host.
set -euo pipefail
cd "$(dirname "$0")/.."
testdir=$(mktemp -d)
export testdir
trap 'rm -rf -- "$testdir"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
git init -qb main "$testdir/origin"
mkdir "$testdir/origin/scripts"
cp scripts/docker-update.sh scripts/docker-updater.sh "$testdir/origin/scripts/"
cp .gitignore compose.yaml "$testdir/origin/"
cd "$testdir/origin"
git config user.email test@example.org
git config user.name Test
echo base > version
git add .
git commit -qm base
git tag v1.9
git clone -q . ../live
echo stable > version
printf '## v1.10 · 新功能\n\n- 正式版日志\n\n## v1.9\n\n- 旧版日志\n' > CHANGELOG.md
git add CHANGELOG.md
git commit -qam stable
git tag -a v1.10 -m release
echo main > version
git commit -qam main
git tag v1.11-rc1
cd ../live
echo 'PROOFGATE_DEMO=off' > .env
mkdir -p "$testdir/data/db/gen"
touch "$testdir/data/master.key" "$testdir/data/ACTIVE" "$testdir/data/db/gen/platform.sqlite"
echo gen > "$testdir/data/ACTIVE"
echo original > "$testdir/data/db/gen/platform.sqlite"
export PROOFGATE_EVENTS="$testdir/events"
mkdir "$PROOFGATE_EVENTS"

docker() {
    echo "$*" >> "$testdir/log"
    case "$*" in
        version|'compose version'|'buildx version') ;;
        'volume create --label proofgate.rollback-check='*) printf '%064d\n' 0 ;;
        'volume rm '*) echo removed >> "$testdir/volumes" ;;
        'run --rm --network none --read-only --tmpfs '*' -rollback-schema') printf '%043d\n' 0 ;;
        'run --rm -i '*' --entrypoint tar sha256:old -C /trial -xpf - data')
            [[ $(tar -xOf - data/db/gen/platform.sqlite) == postupgrade ]] ;;
        'run --rm --network none --read-only --tmpfs '*' -check-rollback-data='*)
            [[ $* != *proofgate-state* && $fail != compat ]] ;;
        'compose -f compose.yaml ps --status running -q proofgate') cat "$testdir/container" ;;
        'compose -f compose.yaml ps --all -q proofgate') echo "${original_container:-old}" ;;
        'ps --no-trunc -q --filter volume=proofgate-state') if [[ -e $testdir/occupied ]]; then echo other; fi ;;
        'inspect -f {{.Image}} old') echo sha256:old ;;
        'image inspect -f {{.Id}} proofgate:previous'|'image inspect -f {{.Id}} proofgate:recovery') echo sha256:old ;;
        'image inspect -f {{.Id}} proofgate:candidate'|'inspect -f {{.Image}} new') echo sha256:new ;;
        'inspect -f '*'.Mounts'*' old'|'inspect -f '*'.Mounts'*' new') echo proofgate-state ;;
        'compose -f compose.yaml -f - build proofgate')
            grep -F 'proofgate:candidate' >/dev/null
            echo '#12 RUN npm run build'
            echo 'private build output'
            [[ $(cat "$PROOFGATE_BUILD_DIR/version") == "$expected" && $fail != build ]] ;;
        'compose -f compose.yaml stop proofgate') echo stopped > "$testdir/container" ;;
        'run '*' --volumes-from old:ro '*|'run '*' --volumes-from new:ro '*)
            [[ $(cat "$testdir/container") == stopped && $fail != backup ]] || return 1
            if [[ $fail == interrupted ]]; then
                # Simulate loss of the updater process, without running its EXIT trap.
                printf 'partial backup'
                trap - EXIT
                exit 77
            fi
            tar -C "$testdir" -cf - data ;;
        'ps -q --filter volume=proofgate-state') [[ $(cat "$testdir/container") == stopped ]] ;;
        'run --rm -i '*' prepare '*)
            [[ $(cat "$testdir/container") == stopped ]] || return 1
            mkdir -p "$testdir/trial"
            tar -C "$testdir/trial" -xf - data/ACTIVE data/db ;;
        'run --rm --network none --read-only --tmpfs '*' -prepare-version-rollback='*)
            [[ $fail != prepare ]] || return 1
            cp "$testdir/trial/data/db/gen/platform.sqlite" "$testdir/data/db/gen/platform.sqlite" ;;
        'run --rm -i '*' --entrypoint sh sha256:'*)
            [[ $fail != restore ]] || return 1
            while [[ $1 != -ec ]];do shift;done
            (cd "$testdir" && sh "$@") ;;
        'start old') echo old > "$testdir/container" ;;
        'start new') echo new > "$testdir/container" ;;
        'image tag sha256:old proofgate:previous'|'image tag '*' proofgate:recovery') ;;
        'image tag sha256:new proofgate:local') echo new > "$testdir/image" ;;
        'image tag sha256:old proofgate:local') echo old > "$testdir/image" ;;
        'compose -f compose.yaml up -d --no-build --pull never --no-deps --force-recreate proofgate')
            cat "$testdir/image" > "$testdir/container"
            if [[ $(cat "$testdir/image") == new ]]; then
                echo migrated > "$testdir/data/db/gen/platform.sqlite"
                [[ $fail != launch ]]
            fi ;;
        *) echo "unexpected docker command: $*" >&2; return 1 ;;
    esac
}
curl() {
    case "${!#}" in
        http://localhost/github-proxy/*)
            [[ ${!#} == "http://localhost/github-proxy/$PROOFGATE_JOB" && $fail != proxy_config ]] || return 1
            echo "${proxy_route:-direct}"; return ;;
        http://localhost/poll*)
            if [[ $fail == resume ]]; then [[ ${!#} == *'poll?resume' ]]; return; fi
            echo "${jobid:-Abc-1234_5678901}${action:-}"; return ;;
        http://localhost/release/*)
            echo "${!#}" >> "$testdir/releases"
            cat > "$testdir/notes"
            [[ $fail != changed ]]
            return ;;
        http://localhost/result/*) echo "${!#}" >> "$testdir/result"; return ;;
        http://localhost/ready/*)
            if [[ ${action:-} == ' program '* ]];then
                [[ ${!#} == *'&mode=program&schema='* && $fail != schema ]] || return 1
            fi
            echo ready >> "$testdir/checks" ;;
        http://localhost/probe/*)
            [[ -e $PROOFGATE_EVENTS/hold ]] || return 1
            echo probe >> "$testdir/checks" ;;
        http://localhost/healthz) echo health >> "$testdir/checks" ;;
    esac
    if [[ $fail == health || $fail == restore ]]; then
        [[ $(cat "$testdir/container") != new ]] || return 1
    fi
    echo '{"ok":true}'
}
sleep() {
    if [[ $1 == 15 && -e $testdir/occupied ]]; then
        [[ $(cat "$testdir/container") == stopped && -s backups/docker-update/stopping ]]
        rm "$testdir/occupied"
        return
    fi
    if [[ $1 == 3 || $1 == 15 ]]; then exit 0; fi
}
flock() { [[ $fail != lock ]]; }
export -f docker curl sleep flock
export fail='' expected=stable
echo old > "$testdir/container"
update() { bash scripts/docker-update.sh "$@"; }
reject() {
    if update "$@"; then echo 'expected failure' >&2; exit 1; fi
}

update --check
reject --main
fail=lock reject
touch untracked
reject
rm untracked
touch compose.override.yaml
reject
rm compose.override.yaml
[[ ! -e $testdir/log && $(cat version) == base ]]
export COMPOSE_PROJECT_NAME=proofgate-test
# Keep Git and the annotated tag real. Substitute the network only for the
# bounded Git calls, recording their exact arguments before local transport.
timeout() {
    [[ $1 == -k && $2 == 5 && $3 == 180 && $4 == git ]] || return 1
    shift 4
    printf '%s\n' "$*" >> "$testdir/git-requests"
    if [[ $fail == proxy && $* == *' fetch '* ]]; then return 1; fi
    if [[ $fail == mismatch && $* == *' fetch '* ]]; then
        git fetch --no-tags "$testdir/origin" refs/tags/v1.9
        return
    fi
    git -c "url.$testdir/origin.insteadOf=https://github.com/team/project.git" \
        -c "url.$testdir/origin.insteadOf=https://mirror.example/path/https://github.com/team/project.git" "$@"
}
export -f timeout
saved_origin=$(git remote get-url origin)
export PROOFGATE_JOB=proxytest0000001
proxy_route='forward http://proxy.example:7890' reject --check
git remote set-url origin https://github.com/team/project.git
fail=proxy_config reject --check
grep -q ' proxy_config_error$' "$PROOFGATE_EVENTS/events"
proxy_route='prefix https://mirror.example/path?bad=1' reject --check
[[ ! -e $testdir/git-requests ]]
proxy_route='forward socks5h://proxy.example:1080' update --check
grep -Fq 'http.proxy=socks5h://proxy.example:1080 ls-remote --tags --refs https://github.com/team/project.git' "$testdir/git-requests"
grep -Fq 'http.proxy=socks5h://proxy.example:1080 fetch --no-tags https://github.com/team/project.git refs/tags/v1.10' "$testdir/git-requests"
grep -q ' proxy_forward$' "$PROOFGATE_EVENTS/events"
: > "$testdir/git-requests"
export proxy_route='prefix https://mirror.example/path'
update --check
grep -Fq 'ls-remote --tags --refs https://github.com/team/project.git' "$testdir/git-requests"
grep -Fq 'fetch --no-tags https://mirror.example/path/https://github.com/team/project.git refs/tags/v1.10' "$testdir/git-requests"
grep -q ' proxy_prefix$' "$PROOFGATE_EVENTS/events"
jobid=proxyautotest001 fail=build bash scripts/docker-updater.sh worker
grep -Fq 'http://localhost/result/proxyautotest001/failed' "$testdir/result"
grep -q ' proxy_prefix$' "$PROOFGATE_EVENTS/events"
grep -q ' build_error$' "$PROOFGATE_EVENTS/events"
if grep -q 'stop proofgate' "$testdir/log"; then exit 1; fi
: > "$testdir/log"
: > "$testdir/checks"
fail=proxy reject
grep -q ' proxy_fetch_error$' "$PROOFGATE_EVENTS/events"
fail=mismatch reject
grep -q ' tag_mismatch$' "$PROOFGATE_EVENTS/events"
[[ ! -s $testdir/log && $(git remote get-url origin) == https://github.com/team/project.git ]]
if git config --get http.proxy; then exit 1; fi
git remote set-url origin "$saved_origin"
unset proxy_route PROOFGATE_JOB
action=' check' bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/Abc-1234_5678901/checked' "$testdir/result"
grep -Fxq "http://localhost/release/Abc-1234_5678901/v1.10/$(git rev-parse 'FETCH_HEAD^{commit}')/available" "$testdir/releases"
[[ $(cat "$testdir/notes") == '- 正式版日志' && $(cat version) == base ]]
action=' upgrade' fail=changed bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/Abc-1234_5678901/failed' "$testdir/result"
if grep -q 'build proofgate\|stop proofgate' "$testdir/log"; then exit 1; fi
fail=build reject
if grep -q 'stop proofgate' "$testdir/log"; then exit 1; fi
fail=backup reject
[[ $(cat version) == base && $(cat "$testdir/container") == old ]]
grep -qx 'start old' "$testdir/log"
rm "$testdir/data/master.key"
reject
[[ ! -e backups/docker-update/state.tar.part && ! -e backups/docker-update/state.tar ]]
[[ $(cat version) == base && $(cat "$testdir/container") == old ]]
touch "$testdir/data/master.key"

# Restarting the worker mid-backup must resume the original container without
# trusting the partial archive, switching images or replaying the upgrade.
interrupt_backup() {
    local status=0
    TMPDIR="$testdir" PROOFGATE_JOB=backupinterrup01 fail=interrupted update "$@" || status=$?
    [[ $status == 77 && $(cat "$testdir/container") == stopped ]]
    [[ -s backups/docker-update/stopping && -s backups/docker-update/state.tar.part ]]
    [[ ! -e backups/docker-update/armed && ! -e "$PROOFGATE_EVENTS/hold" ]]
    : > "$testdir/log"
    PROOFGATE_JOB=backupinterrup02 reject --resume
    original_container=replaced PROOFGATE_JOB=backupinterrup01 reject --resume
    [[ $(cat "$testdir/container") == stopped && -s backups/docker-update/stopping ]]
    touch "$testdir/occupied"
    fail=resume bash scripts/docker-updater.sh worker
    [[ ! -e $testdir/occupied && $(cat "$testdir/container") == "$original_container" ]]
    [[ ! -e backups/docker-update/stopping && ! -e backups/docker-update/pending && ! -e backups/docker-update/state.tar.part ]]
    grep -qx "start $original_container" "$testdir/log"
    grep -q ' resumed$' "$PROOFGATE_EVENTS/events"
    if grep -q 'image tag\|--entrypoint sh\|stop proofgate' "$testdir/log"; then exit 1; fi
    : > "$testdir/checks"
}
original_container=old interrupt_backup
[[ $(cat version) == base && $(cat "$testdir/data/db/gen/platform.sqlite") == original ]]

action=' upgrade' bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/Abc-1234_5678901/updated' "$testdir/result"
[[ $(cat "$testdir/checks") == $'ready\nready\nprobe\nprobe\nprobe' ]]
grep -q ' frontend$' "$PROOFGATE_EVENTS/events"
grep -q ' complete$' "$PROOFGATE_EVENTS/events"
if grep -q 'private' "$PROOFGATE_EVENTS/events";then exit 1;fi
[[ ! -e $PROOFGATE_EVENTS/hold ]]
[[ $(cat version) == stable && $(cat .env) == PROOFGATE_DEMO=off ]]
tar -tf backups/docker-update/state.tar | grep -Fx data/master.key
[[ ! -e backups/docker-update/pending && $(cat "$testdir/container") == new ]]
[[ $(cat "$PROOFGATE_EVENTS/previous") == Abc-1234_5678901 ]]
export action=' program Abc-1234_5678901'
echo postupgrade > "$testdir/data/db/gen/platform.sqlite"
original_container=new interrupt_backup --program Abc-1234_5678901
[[ $(cat version) == stable && $(cat "$testdir/data/db/gen/platform.sqlite") == postupgrade ]]
: > "$testdir/log"
jobid=programcheck0001 fail=schema bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/programcheck0001/failed' "$testdir/result"
if grep -q 'stop proofgate' "$testdir/log"; then exit 1;fi
jobid=programcheck0002 fail=compat bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/programcheck0002/failed' "$testdir/result"
[[ $(cat version) == stable && $(cat "$testdir/container") == new && -s $PROOFGATE_EVENTS/previous ]]
[[ ! -e backups/docker-update/pending && $(cat "$testdir/data/db/gen/platform.sqlite") == postupgrade ]]
grep -q ' compat_error$' "$PROOFGATE_EVENTS/events"
jobid=programcheck0003 bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/programcheck0003/rolledback' "$testdir/result"
[[ $(cat version) == base && $(cat "$testdir/container") == old ]]
[[ $(cat "$testdir/data/db/gen/platform.sqlite") == postupgrade && $(wc -l < "$testdir/volumes") == 2 ]]
grep -q ' compatible$' "$PROOFGATE_EVENTS/events"
if grep -q 'prepare-version-rollback' "$testdir/log"; then exit 1;fi
echo original > "$testdir/data/db/gen/platform.sqlite"
action=' upgrade' bash scripts/docker-updater.sh worker
[[ $(cat version) == stable ]]
export action=' rollback Abc-1234_5678901'
echo postupgrade > "$testdir/data/db/gen/platform.sqlite"
cp backups/docker-update/state.tar "$testdir/good.tar"
echo damaged >> backups/docker-update/state.tar
jobid=manualrollback00 bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/manualrollback00/failed' "$testdir/result"
[[ $(cat version) == stable && $(cat "$testdir/container") == new ]]
cp "$testdir/good.tar" backups/docker-update/state.tar
jobid=manualrollback03 fail=prepare bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/manualrollback03/failed' "$testdir/result"
[[ $(cat version) == stable && $(cat "$testdir/container") == new && -s $PROOFGATE_EVENTS/previous ]]
echo postupgrade > "$testdir/data/db/gen/platform.sqlite"
jobid=manualrollback01 bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/manualrollback01/rolledback' "$testdir/result"
[[ $(cat version) == base && $(cat "$testdir/container") == old ]]
[[ $(cat "$testdir/data/db/gen/platform.sqlite") == original ]]
[[ $(tar -xOf backups/docker-update/before-rollback-manualrollback01.tar data/db/gen/platform.sqlite) == postupgrade ]]
[[ ! -e $PROOFGATE_EVENTS/previous ]]
jobid=manualrollback02 bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/manualrollback02/failed' "$testdir/result"
unset action
action=' upgrade' bash scripts/docker-updater.sh worker
[[ $(cat version) == stable ]]
: > "$testdir/log"
bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/Abc-1234_5678901/current' "$testdir/result"
: > "$testdir/log"
update
[[ ! -s $testdir/log ]]

git fetch -q origin main
git merge -q --ff-only origin/main
update
[[ $(cat version) == main && ! -s $testdir/log ]]
echo patch > ../origin/version
git -C ../origin commit -qam patch
git -C ../origin tag v1.10.1
echo old > "$testdir/container"
echo original > "$testdir/data/db/gen/platform.sqlite"
for mode in health launch;do
    id="rollback01$mode"
    expected=patch fail="$mode" jobid="$id" action=' upgrade' bash scripts/docker-updater.sh worker
    grep -Fxq "http://localhost/result/$id/rolledback" "$testdir/result"
    [[ ! -e backups/docker-update/pending && $(cat version) == main ]]
    [[ $(cat "$testdir/container") == old && ! -e $PROOFGATE_EVENTS/hold ]]
    [[ $(cat "$testdir/data/db/gen/platform.sqlite") == original ]]
    [[ $(cat "$testdir/failed-$id/db/gen/platform.sqlite") == migrated ]]
    grep -q ' rolledback$' "$PROOFGATE_EVENTS/events"
done
echo interruptedjob01 > "$PROOFGATE_EVENTS/hold"
echo interrupted > backups/docker-update/pending
echo "interruptedjob01 sha256:old $(git rev-parse HEAD)" > backups/docker-update/armed
echo migrated > "$testdir/data/db/gen/platform.sqlite"
PROOFGATE_JOB=interruptedjob01 update --resume
[[ $(cat "$testdir/data/db/gen/platform.sqlite") == original && $(cat "$testdir/container") == old ]]
[[ ! -e backups/docker-update/pending && ! -e $PROOFGATE_EVENTS/hold ]]
PROOFGATE_JOB=interruptedjob01 reject --resume
expected=patch fail=restore action=' upgrade' bash scripts/docker-updater.sh worker
grep -Fxq 'http://localhost/result/Abc-1234_5678901/blocked' "$testdir/result"
[[ -s backups/docker-update/pending && $(cat version) == main && $(cat "$testdir/container") == stopped ]]
if grep -q 'start old' "$testdir/log"; then exit 1; fi
reject
echo 'Docker update tests passed'
