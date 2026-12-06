#!/usr/bin/env bash
set -euo pipefail

: "${EXPECTED_ARCH:?set EXPECTED_ARCH to amd64 or arm64}"

# Shell environment takes precedence over --env-file in Compose.
unset COMPOSE_PROJECT_NAME COMPOSE_REMOVE_ORPHANS ZKIT_PGDATA_VOLUME ZKIT_UPLOADS_VOLUME \
    ZKIT_APP_IMAGE ZKIT_POSTGRES_IMAGE ZKIT_APP_BIND ZKIT_APP_PORT POSTGRES_USER POSTGRES_DB \
    POSTGRES_PASSWORD JWT_SECRET AUTH_DISABLE_PUBLIC_BOOTSTRAP TRUSTED_PROXIES

mask() {
    if [[ ${GITHUB_ACTIONS:-} == true ]]; then printf '::add-mask::%s\n' "$@"; fi
}

umask 077
scratch=$(mktemp -d)
nonce=$(openssl rand -hex 6)
source_project="opssrc${nonce}"
recovery_project="opsrestore${nonce}"
image="zkit-ops:${nonce}"
port=${ZKIT_OPS_TEST_PORT:-18080}
if [[ ! $port =~ ^[0-9]{1,5}$ ]] || (( 10#$port < 1024 || 10#$port > 65535 )); then
    echo 'ZKIT_OPS_TEST_PORT must be a TCP port between 1024 and 65535' >&2
    exit 1
fi
base="http://127.0.0.1:${port}"

db_password=$(openssl rand -hex 32)
jwt_secret=$(openssl rand -hex 32)
mask "$db_password" "$jwt_secret"
{
    printf 'POSTGRES_PASSWORD=%s\n' "$db_password"
    printf 'JWT_SECRET=%s\n' "$jwt_secret"
    printf 'ZKIT_APP_IMAGE=%s\n' "$image"
    printf 'ZKIT_APP_BIND=127.0.0.1\nZKIT_APP_PORT=%s\n' "$port"
} > "$scratch/common.env"
cp "$scratch/common.env" "$scratch/source.env"
printf 'COMPOSE_PROJECT_NAME=%s\nZKIT_PGDATA_VOLUME=%s_pgdata\nZKIT_UPLOADS_VOLUME=%s_uploads\n' \
    "$source_project" "$source_project" "$source_project" >> "$scratch/source.env"

compose_source() { docker compose -f docker-compose.yml --env-file "$scratch/source.env" "$@"; }
compose_recovery() { docker compose -f docker-compose.yml --env-file "$scratch/recovery.env" "$@"; }
cleanup() {
    status=$?
    if [[ $status != 0 ]]; then
        compose_source logs --tail 60 || true
        if [[ -f "$scratch/recovery.env" ]]; then compose_recovery logs --tail 60 || true; fi
    fi
    compose_source down --volumes || true
    if [[ -f "$scratch/recovery.env" ]]; then compose_recovery down --volumes || true; fi
    docker image rm "$image" > /dev/null 2>&1 || true
    rm -rf "$scratch"
}
trap cleanup EXIT

for key in POSTGRES_PASSWORD JWT_SECRET; do
    if POSTGRES_PASSWORD="$db_password" JWT_SECRET="$jwt_secret" env -u "$key" \
        docker compose -f docker-compose.yml --env-file /dev/null config --quiet > /dev/null 2>&1; then
        echo "Compose should refuse an unset $key" >&2
        exit 1
    fi
done

compose_source config --format json | python3 -c '
import json, sys
c = json.load(sys.stdin)
assert not c["services"]["postgres"].get("ports")
assert c["services"]["app"]["environment"]["AUTH_DISABLE_PUBLIC_BOOTSTRAP"] == "true"
'
case "$EXPECTED_ARCH:$(uname -m)" in
    amd64:x86_64|arm64:aarch64) ;;
    *) echo "expected native $EXPECTED_ARCH runner" >&2; exit 1 ;;
esac

docker buildx build --load --platform "linux/$EXPECTED_ARCH" --tag "$image" .
[[ $(docker image inspect --format '{{.Architecture}}' "$image") == "$EXPECTED_ARCH" ]]
docker run --rm "$image" version

compose_source up -d --wait postgres
email=ops@example.com
password=$(openssl rand -hex 16)1
mask "$password"
printf '%s\n' "$password" | compose_source run --rm --no-deps -T app admin bootstrap --email "$email" --name 'Ops Acceptance'
compose_source up -d --wait --no-build
compose_source exec -T app /server healthcheck

access=$(curl --fail --silent --show-error -H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' \
    --data "{\"email\":\"$email\",\"password\":\"$password\"}" \
    "$base/api/zerx.v1.AuthService/Login" | jq -er .accessToken)
printf 'persisted blob for %s\n' "$source_project" > "$scratch/object.txt"
upload=$(curl --fail --silent --show-error -H "Authorization: Bearer $access" \
    -F "file=@$scratch/object.txt;type=text/plain" -F 'visibility=public' "$base/api/upload")
url=$(jq -er '.url | select(startswith("/uploads/"))' <<< "$upload")

require_same_upload() {
    curl --fail --silent --show-error "$base$url" --output "$scratch/readback.txt"
    cmp "$scratch/object.txt" "$scratch/readback.txt"
}
require_same_upload
previous=$(compose_source ps -q app)
compose_source up -d --no-deps --force-recreate --wait --no-build app
[[ $(compose_source ps -q app) != "$previous" ]]
require_same_upload

if python3 ops/backup.py backup --project "$source_project" "$scratch/hot"; then
    echo 'live backup should fail' >&2
    exit 1
fi
compose_source stop app
compose_source stop postgres
python3 ops/backup.py backup --project "$source_project" "$scratch/backup"
python3 ops/backup.py verify "$scratch/backup"
python3 ops/backup.py restore --target "$recovery_project" "$scratch/backup" > "$scratch/restore.env"
if python3 ops/backup.py restore --target "$recovery_project" "$scratch/backup"; then
    echo 'second restore to the same target should fail' >&2
    exit 1
fi
cat "$scratch/common.env" "$scratch/restore.env" > "$scratch/recovery.env"
compose_recovery up -d --wait --no-build
compose_recovery exec -T app /server healthcheck
require_same_upload

file_id=$(jq -er '.id | numbers' <<< "$upload")
file_key=$(jq -er '.key' <<< "$upload")
file_size=$(wc -c < "$scratch/object.txt" | tr -d ' ')
row=$(compose_recovery exec -T postgres psql -U zerx -d zerxlab -Atc \
    "SELECT id, key, size, visibility FROM files WHERE id = $file_id")
[[ $row == "$file_id|$file_key|$file_size|public" ]]
