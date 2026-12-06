#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

fail() {
    printf '%s\n' "$*" >&2
    exit 1
}

sha_pattern='[0-9a-f]{40}'
digest_pattern='sha256:[0-9a-f]{64}'
ssh_deploy_pattern="^deploy ($sha_pattern) ($digest_pattern) ($digest_pattern) ($digest_pattern)$"

if [[ ${SSH_ORIGINAL_COMMAND+x} ]]; then
    if [[ $# == 0 && $SSH_ORIGINAL_COMMAND == check ]]; then
        printf 'WeKnora deployment key ready\n'
        exit 0
    fi
    [[ $# == 0 && $SSH_ORIGINAL_COMMAND =~ $ssh_deploy_pattern ]] || fail 'Invalid deployment command'
    set -- "${BASH_REMATCH[@]:1}"
else
    [[ $# == 4 ]] || fail "Usage: $0 <full-commit-sha> <app-digest> <ui-digest> <docreader-digest>"
fi

release=$1
shift
[[ $release =~ ^$sha_pattern$ ]] || fail 'Invalid release commit'
for digest in "$@"; do
    [[ $digest =~ ^$digest_pattern$ ]] || fail 'Invalid image digest'
done

if [[ ${WEKNORA_GHCR_AUTH:-false} == true ]]; then
    if ! IFS= read -r registry_token || [[ -z $registry_token ]]; then
        fail 'Missing registry credential'
    fi
fi

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
cd -- "${WEKNORA_DEPLOY_DIR:-/opt/weknora}"
[[ -f .env && -f docker-compose.yml && -f config/config.yaml ]] || fail 'Expected existing production Compose deployment'
[[ $(uname -m) == x86_64 ]] || fail 'Published release images require x86_64'

state_dir=.production-deploy
[[ ! -L $state_dir && ! -L $state_dir/lock && ! -L $state_dir/compose.yml ]] || fail 'Invalid deployment state path'
mkdir -p -- "$state_dir"
exec 9>"$state_dir/lock"
flock -n 9 || fail 'Another deployment is running'
marker=$state_dir/interrupted
[[ ! -e $marker && ! -L $marker ]] || fail "Previous deployment needs manual recovery: $marker"

base=(docker compose --env-file .env -f docker-compose.yml)
if [[ -n ${WEKNORA_COMPOSE_OVERRIDE:-} ]]; then
    [[ -f $WEKNORA_COMPOSE_OVERRIDE ]] || fail 'Configured Compose override does not exist'
    base+=(-f "$WEKNORA_COMPOSE_OVERRIDE")
fi
active=$state_dir/compose.yml
current=("${base[@]}")
[[ ! -f $active ]] || current+=(-f "$active")

services=(app frontend docreader)
package_names=(app ui docreader)
old_images=()
new_images=()
backup=$(mktemp -d "$state_dir/backup-$(date -u +%Y%m%dT%H%M%SZ)-XXXXXX")
previous=$backup/previous.yml
candidate=$backup/candidate.yml

database() {
    docker exec "$postgres_id" sh -ec '
        program=$1
        shift
        # libpq 也会把 -d 中的连接串当成连接参数，而不只当成库名。
        case "$POSTGRES_DB" in *=*|postgres://*|postgresql://*) exit 1 ;; esac
        export PGPASSWORD="$POSTGRES_PASSWORD"
        exec "$program" --no-password -h 127.0.0.1 -p 5432 -U "$POSTGRES_USER" -d "$POSTGRES_DB" "$@"
    ' sh "$@"
}

schema() {
    database psql -XAt -v ON_ERROR_STOP=1 -c "SELECT version::text || ':' || dirty::text FROM public.schema_migrations"
}

app_id=$("${current[@]}" ps -q app)
postgres_id=$("${current[@]}" ps -q postgres)
[[ -n $app_id && $app_id != *$'\n'* ]] || fail 'Expected one running app container'
[[ -n $postgres_id && $postgres_id != *$'\n'* ]] || fail 'Expected one running PostgreSQL container'
pgdata=$(database psql -XAt -v ON_ERROR_STOP=1 -c 'SHOW data_directory')

write_override() {
    local variant=$1 service_index
    shift
    printf 'services:\n'
    for service_index in "${!services[@]}"; do
        printf '  %s:\n    image: %s\n' "${services[service_index]}" "$1"
        if [[ $variant == candidate ]]; then
            printf '    platform: linux/amd64\n'
        fi
        if [[ ${services[service_index]} == app ]]; then
            printf "    environment:\n      AUTO_MIGRATE: 'true'\n      AUTO_RECOVER_DIRTY: 'false'\n"
        fi
        shift
    done
}

for service_index in "${!services[@]}"; do
    new_images+=("ghcr.io/a1364702/weknora-${package_names[service_index]}@$1")
    shift
done

write_override candidate "${new_images[@]}" > "$candidate"
next=("${base[@]}" -f "$candidate")

python3 "$script_dir/check_data_targets.py" "$app_id" "$postgres_id" "$pgdata" "${next[@]}"
before=$(schema)
[[ $before =~ ^(0|[1-9][0-9]{0,17}):false$ ]] || fail 'Current PostgreSQL migration state is not clean'
before_version=${BASH_REMATCH[1]}

pull_images() (
    client=(docker)
    if [[ ${WEKNORA_GHCR_AUTH:-false} == true ]]; then
        [[ $(docker context show) == default ]] || fail 'Temporary GHCR authentication requires the default Docker context'
        auth_dir=$(mktemp -d)
        trap 'rm -rf -- "$auth_dir"' EXIT
        # 避免 Docker 自动选择持久化的凭据助手，临时令牌只保存在这个目录。
        printf '{"auths":{"ghcr.io":{}}}\n' > "$auth_dir/config.json"
        client+=(--config "$auth_dir")
        printf '%s\n' "$registry_token" | "${client[@]}" login ghcr.io --username a1364702 --password-stdin
    fi
    for image in "${new_images[@]}"; do
        "${client[@]}" pull --platform linux/amd64 "$image"
    done
)

pull_images
unset registry_token

for service_index in "${!services[@]}"; do
    service=${services[service_index]}
    image=${new_images[service_index]}
    revision=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")
    [[ $revision == "$release" ]] || fail "Image revision mismatch for $service"

    container_id=$("${current[@]}" ps -q "$service")
    [[ -n $container_id && $container_id != *$'\n'* ]] || fail "Expected one running $service container"
    [[ $service != app || $container_id == "$app_id" ]] || fail 'App container changed during preflight'
    old_id=$(docker inspect --format '{{.Image}}' "$container_id")
    old_ref="weknora-rollback/$service:${old_id#sha256:}"
    docker tag "$old_id" "$old_ref"
    old_images+=("$old_ref")
done

expected=$(docker image inspect --format '{{index .Config.Labels "io.weknora.postgres-schema"}}' "${new_images[0]}")
[[ $expected =~ ^(0|[1-9][0-9]{0,17})$ && $expected -ge $before_version ]] || fail 'Invalid schema metadata or attempted schema downgrade'

write_override previous "${old_images[@]}" > "$previous"
restore=("${base[@]}" -f "$previous")

mkdir -- "$backup/config"
cp -p -- .env docker-compose.yml "$backup/"
cp -p -- config/config.yaml "$backup/config/config.yaml"
[[ -z ${WEKNORA_COMPOSE_OVERRIDE:-} ]] || cp -p -- "$WEKNORA_COMPOSE_OVERRIDE" "$backup/override.yml"
[[ ! -f $active ]] || cp -p -- "$active" "$backup/active-before.yml"

# 拉取镜像期间配置可能变化，在停服前再次确认备份的数据仍是部署目标。
[[ $(database psql -XAt -v ON_ERROR_STOP=1 -c 'SHOW data_directory') == "$pgdata" ]] ||
    fail 'PostgreSQL data directory changed during preflight'
python3 "$script_dir/check_data_targets.py" "$app_id" "$postgres_id" "$pgdata" "${next[@]}"
[[ $(schema) == "$before" ]] || fail 'Current PostgreSQL migration state changed during preflight'

frontend_home() {
    "$@" exec -T frontend wget -q -T 10 -O /dev/null http://127.0.0.1/
}

resume_old() {
    "${current[@]}" start --wait --wait-timeout 180 app frontend && frontend_home "${current[@]}"
}

recover() {
    local result=$?
    trap - EXIT
    [[ $result != 0 && -f $marker ]] || exit "$result"

    case $stage in
    backup)
        if resume_old; then
            rm -f -- "$marker"
        fi
        ;;
    docreader)
        if [[ $(schema || true) == "$before" ]] &&
            "${restore[@]}" up -d --no-deps --no-build --pull never --wait --wait-timeout 180 docreader &&
            resume_old; then
            rm -f -- "$marker"
            echo 'Restored previous containers before the new app started.' >&2
        fi
        ;;
    app)
        "${next[@]}" stop frontend app || true
        echo 'The new app may have written data; no automatic rollback, even when the schema version is unchanged.' >&2
        ;;
    commit)
        echo 'Interrupted while recording the active configuration; verify running containers and active configuration before clearing the marker.' >&2
        ;;
    esac
    printf 'Deployment failed during %s. Recovery files: %s\n' "$stage" "$backup" >&2
    exit "$result"
}

trap recover EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP

stage=backup
printf '%s\n' "$backup" > "$backup/interrupted"
mv -- "$backup/interrupted" "$marker"
"${current[@]}" stop frontend app

database pg_dump --format=custom > "$backup/postgres.dump"
test -s "$backup/postgres.dump"
docker exec -i "$postgres_id" pg_restore --list < "$backup/postgres.dump" > /dev/null

docker cp "$app_id:/data/files/." - | gzip -c > "$backup/files.tar.gz"
gzip -t "$backup/files.tar.gz"

stage=docreader
"${next[@]}" up -d --no-deps --no-build --pull never --wait --wait-timeout 180 docreader

stage=app
"${next[@]}" up -d --no-deps --no-build --pull never --wait --wait-timeout 180 app
[[ $(schema) == "$expected:false" ]] || fail 'Target PostgreSQL schema was not applied cleanly'

"${next[@]}" up -d --no-deps --no-build --pull never --wait --wait-timeout 60 frontend
frontend_home "${next[@]}"
"${next[@]}" exec -T frontend wget -q -T 10 -O - http://127.0.0.1/api/v1/auth/config |
    python3 -c 'import json, sys; sys.exit(0 if json.load(sys.stdin).get("success") is True else 1)' ||
    fail 'Frontend API smoke check failed'

# 活动覆盖层可能已替换；这时不能自动切回旧容器。
stage=commit
cp -- "$candidate" "$backup/compose.next.yml"
mv -- "$backup/compose.next.yml" "$active"
rm -f -- "$marker"
printf 'Deployed %s; backup: %s\n' "$release" "$backup"
