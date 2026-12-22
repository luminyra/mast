#!/bin/sh
# Runs every test, those tagged integration included, with the race detector
# against a disposable PostgreSQL, NATS and S3-compatible server, SeaweedFS.
# Set MAST_TEST_DATABASE_URL or MAST_TEST_NATS_URL to use servers of your own
# instead, or MAST_TEST_S3_ENDPOINT for one with the bucket and the keys
# below. Arguments after the Go command go to go test.
set -eu

cd "$(dirname "$0")/.."
go_bin=${1:-go}
if [ "$#" -gt 0 ]; then shift; fi

containers=
scratch=$(mktemp -d)
cleanup() {
    # shellcheck disable=SC2086
    if [ -n "$containers" ]; then docker rm -fv $containers >/dev/null; fi
    rm -r "$scratch"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# until_ready CONTAINER COMMAND... waits until the command succeeds.
until_ready() {
    container=$1
    shift
    attempts=90
    until "$@" >/dev/null 2>&1; do
        attempts=$((attempts - 1))
        if [ "$attempts" -eq 0 ]; then docker logs "$container"; exit 1; fi
        sleep 1
    done
}

pg=
if [ -z "${MAST_TEST_DATABASE_URL:-}" ]; then
    password=$(openssl rand -hex 16)
    pg=$(docker run -d --rm -e POSTGRES_PASSWORD="$password" -e POSTGRES_DB=mast -p 127.0.0.1::5432 postgres:18.7@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328)
    containers="$containers $pg"
    MAST_TEST_DATABASE_URL="postgres://postgres:$password@$(docker port "$pg" 5432/tcp | head -n 1)/mast?sslmode=disable"
    export MAST_TEST_DATABASE_URL
fi
if [ -z "${MAST_TEST_NATS_URL:-}" ]; then
    nats=$(docker run -d --rm -p 127.0.0.1::4222 nats:2.12.15-alpine@sha256:b270f5e2428354c0335612694d7dd2fb588148e567a5757fdff325ef9c9332e6 -js)
    containers="$containers $nats"
    MAST_TEST_NATS_URL="nats://$(docker port "$nats" 4222/tcp | head -n 1)"
    export MAST_TEST_NATS_URL
fi
s3=
if [ -z "${MAST_TEST_S3_ENDPOINT:-}" ]; then
    chmod 755 "$scratch"
    cat > "$scratch/s3.json" <<'JSON'
{"identities": [{"name": "mast", "credentials": [{"accessKey": "mast-test", "secretKey": "mast-test-secret"}], "actions": ["Admin", "Read", "Write", "List", "Tagging"]}]}
JSON
    s3=$(docker run -d --rm -v "$scratch:/etc/s3:ro" -p 127.0.0.1::8333 \
        chrislusf/seaweedfs:4.57@sha256:ac75168c58bd25cb9a01ae7e41647373c53a20894ed5696f3aa2d17f12a29e6f server -s3 -s3.config=/etc/s3/s3.json -dir=/data)
    containers="$containers $s3"
    MAST_TEST_S3_ENDPOINT="http://$(docker port "$s3" 8333/tcp | head -n 1)"
    export MAST_TEST_S3_ENDPOINT
fi
if [ -n "${nats:-}" ]; then
    until_ready "$nats" docker exec "$nats" nc -z 127.0.0.1 4222
fi
if [ -n "$pg" ]; then
    until_ready "$pg" docker exec "$pg" pg_isready -h 127.0.0.1 -U postgres -d mast
fi
# create_bucket makes the bucket mast, or fails while SeaweedFS starts. weed
# shell itself succeeds either way.
create_bucket() {
    echo 's3.bucket.create -name mast' | docker exec -i "$s3" timeout 10 weed shell
    echo s3.bucket.list | docker exec -i "$s3" timeout 10 weed shell | grep -q '^  mast'
}
# The gateway answers 403 to an unsigned request once it is up.
s3_up() { [ "$(curl -s -o /dev/null -w '%{http_code}' "$MAST_TEST_S3_ENDPOINT/")" = 403 ]; }
if [ -n "$s3" ]; then
    until_ready "$s3" s3_up
    until_ready "$s3" create_bucket
fi

"$go_bin" test -race -count=1 -tags=integration "$@" ./...
