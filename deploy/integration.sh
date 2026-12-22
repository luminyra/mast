#!/bin/sh
set -eu
go_bin=${1:-go}
shift || true
"$go_bin" test -race -count=1 "$@" ./...
