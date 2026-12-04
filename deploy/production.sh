#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

fail() { printf '%s\n' "$*" >&2; exit 1; }

if [[ ${SSH_ORIGINAL_COMMAND+x} ]]; then
    if [[ $# == 0 && $SSH_ORIGINAL_COMMAND == check ]]; then
        printf 'WeKnora deployment key ready\n'
        exit 0
    fi
    [[ $# == 0 && $SSH_ORIGINAL_COMMAND =~ ^deploy\ ([0-9a-f]{40})$ ]] || fail 'Invalid deployment command'
    release=${BASH_REMATCH[1]}
else
    [[ $# == 1 && $1 =~ ^[0-9a-f]{40}$ ]] || fail "Usage: $0 <full-commit-sha>"
    release=$1
fi

if [[ ${WEKNORA_GHCR_AUTH:-false} == true ]]; then
    IFS= read -r registry_token && [[ -n $registry_token ]] || fail 'Missing registry credential'
fi

cd -- "${WEKNORA_DEPLOY_DIR:-/opt/weknora}"
[[ -f .env && -f docker-compose.yml && -f config/config.yaml ]] || fail 'Expected existing production Compose deployment'
[[ $(uname -m) == x86_64 ]] || fail 'Published release images require x86_64'
state_dir=.production-deploy
mkdir -p -- "$state_dir"
exec 9>"$state_dir/lock"
flock -n 9 || fail 'Another deployment is running'
marker=$state_dir/interrupted
[[ ! -e $marker ]] || fail "Previous deployment needs manual recovery: $marker"

base=(docker compose --env-file .env -f docker-compose.yml)
backup_config=(.env docker-compose.yml config/config.yaml)
if [[ -n ${WEKNORA_COMPOSE_OVERRIDE:-} ]]; then
    [[ -f $WEKNORA_COMPOSE_OVERRIDE ]] || fail 'Configured Compose override does not exist'
    base+=(-f "$WEKNORA_COMPOSE_OVERRIDE")
    backup_config+=("$WEKNORA_COMPOSE_OVERRIDE")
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
    "${current[@]}" exec -T postgres sh -ec '
        program=$1; shift
        export PGPASSWORD="$POSTGRES_PASSWORD"
        exec "$program" --no-password -U "$POSTGRES_USER" -d "$POSTGRES_DB" "$@"
    ' sh "$@"
}

schema() {
    database psql -XAt -v ON_ERROR_STOP=1 -c "SELECT version::text || ':' || dirty::text FROM public.schema_migrations"
}

app_id=$("${current[@]}" ps -q app)
[[ -n $app_id ]] || fail 'The existing app must be running'
app_env=$("${current[@]}" exec -T app sh -ec '
    test "$DB_DRIVER" = postgres && test "$DB_HOST" = postgres && test "$DB_PORT" = 5432 || exit 1
    test "$STORAGE_TYPE" = local && test "${LOCAL_STORAGE_BASE_DIR:-/data/files}" = /data/files || exit 1
    test "${AUTO_MIGRATE:-true}" != false || exit 1
    printf "%s\n%s" "$DB_USER" "$DB_NAME"
') || fail 'This script supports bundled PostgreSQL and local file storage only'
postgres_env=$("${current[@]}" exec -T postgres sh -ec 'printf "%s\n%s" "$POSTGRES_USER" "$POSTGRES_DB"')
[[ -n $app_env && $app_env == "$postgres_env" ]] || fail 'App database does not match the bundled PostgreSQL database'
before=$(schema)
[[ $before =~ ^([0-9]+):false$ ]] || fail 'Current PostgreSQL migration state is not clean'
before_version=${BASH_REMATCH[1]}

write_override() {
    local service_index
    printf 'services:\n'
    for service_index in "${!services[@]}"; do
        printf '  %s:\n    image: %s\n' "${services[service_index]}" "$1"
        if [[ ${services[service_index]} == app ]]; then
            printf "    environment:\n      AUTO_MIGRATE: 'true'\n      AUTO_RECOVER_DIRTY: 'false'\n"
        fi
        shift
    done
}

if [[ ${WEKNORA_GHCR_AUTH:-false} == true ]]; then
    export DOCKER_CONFIG
    DOCKER_CONFIG=$(mktemp -d)
    trap 'rm -rf -- "$DOCKER_CONFIG"' EXIT
    printf '%s\n' "$registry_token" | docker login ghcr.io --username a1364702 --password-stdin
    unset registry_token
fi

for service_index in "${!services[@]}"; do
    service=${services[service_index]}
    container_id=$("${current[@]}" ps -q "$service")
    [[ -n $container_id ]] || fail "Expected a running $service container"
    old_id=$(docker inspect --format '{{.Image}}' "$container_id")
    old_ref="weknora-rollback/$service:${old_id#sha256:}"
    docker tag "$old_id" "$old_ref"
    old_images+=("$old_ref")

    tag="ghcr.io/a1364702/weknora-${package_names[service_index]}:$release"
    docker pull "$tag"
    revision=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$tag")
    [[ $revision == "$release" ]] || fail "Image revision mismatch for $service"
    digest=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$tag" | awk -v repo="${tag%:*}" 'index($0, repo "@sha256:")==1 && !found++ {print}')
    [[ -n $digest ]] || fail "No repository digest for $service"
    new_images+=("$digest")
done
if [[ ${WEKNORA_GHCR_AUTH:-false} == true ]]; then
    rm -rf -- "$DOCKER_CONFIG"
    unset DOCKER_CONFIG
    trap - EXIT
fi
expected=$(docker image inspect --format '{{index .Config.Labels "io.weknora.postgres-schema"}}' "${new_images[0]}")
[[ $expected =~ ^[0-9]+$ && $expected -ge $before_version ]] || fail 'Invalid schema metadata or attempted schema downgrade'
write_override "${old_images[@]}" > "$previous"
write_override "${new_images[@]}" > "$candidate"
next=("${base[@]}" -f "$candidate")
restore=("${base[@]}" -f "$previous")
"${next[@]}" config -q

recover() {
    result=$?
    trap - EXIT
    [[ $result != 0 && -f $marker ]] || exit "$result"
    if [[ $stage == backup ]]; then
        if "${current[@]}" start app frontend; then rm -f -- "$marker"; fi
    elif [[ ( $stage == docreader || $expected == "$before_version" ) && $(schema || true) == "$before" ]]; then
        if "${restore[@]}" up -d --no-deps --no-build --pull never --wait --wait-timeout 180 docreader app frontend; then
            rm -f -- "$marker"
            echo 'Restored previous containers; database schema did not change.' >&2
        fi
    else
        "${next[@]}" stop frontend app || true
        echo 'A database upgrade was attempted or the schema cannot be verified; no automatic database rollback.' >&2
    fi
    printf 'Deployment failed. Recovery files: %s\n' "$backup" >&2
    exit "$result"
}

trap recover EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP
stage=backup
printf '%s\n' "$backup" > "$marker"
"${current[@]}" stop frontend app
database pg_dump --format=custom > "$backup/postgres.dump"
test -s "$backup/postgres.dump"
docker cp "$app_id:/data/files/." - | gzip -c > "$backup/files.tar.gz"
gzip -t "$backup/files.tar.gz"
cp -p -- "${backup_config[@]}" "$backup/"

stage=docreader
"${next[@]}" up -d --no-deps --no-build --pull never --wait --wait-timeout 180 docreader
stage=app
"${next[@]}" up -d --no-deps --no-build --pull never --wait --wait-timeout 180 app
[[ $(schema) == "$expected:false" ]] || fail 'Target PostgreSQL schema was not applied cleanly'
"${next[@]}" up -d --no-deps --no-build --pull never --wait --wait-timeout 60 frontend
"${next[@]}" exec -T frontend wget -q -T 10 -O /dev/null http://127.0.0.1/
cp -- "$candidate" "$state_dir/compose.next.yml"
mv -- "$state_dir/compose.next.yml" "$active"
rm -f -- "$marker"
printf 'Deployed %s; backup: %s\n' "$release" "$backup"
