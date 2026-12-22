#!/bin/sh
# Runs every test, those tagged integration included, with the race detector
# against a disposable PostgreSQL and NATS server. Set MAST_TEST_DATABASE_URL
# or MAST_TEST_NATS_URL to use servers of your own instead. Arguments after
# the Go command go to go test.
set -eu

cd "$(dirname "$0")/.."
go_bin=${1:-go}
if [ "$#" -gt 0 ]; then shift; fi

containers=
cleanup() {
    # shellcheck disable=SC2086
    if [ -n "$containers" ]; then docker rm -fv $containers >/dev/null; fi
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
    until_ready "$nats" docker exec "$nats" nc -z 127.0.0.1 4222
fi
if [ -n "$pg" ]; then
    until_ready "$pg" docker exec "$pg" pg_isready -h 127.0.0.1 -U postgres -d mast
fi

"$go_bin" test -race -count=1 -tags=integration "$@" ./...
