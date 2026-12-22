#!/bin/sh
# Generates Go, gRPC and trans bindings for every proto package under
# api/proto/mast into api/gen/go.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"
go_bin=${1:-go}
buf_bin=${2:-buf}
case "$go_bin" in
    */*) export PATH="$(dirname -- "$go_bin"):$PATH" ;;
esac
export GOWORK=${GOWORK:-off}

trans_module=github.com/luminyra/trans/proto
trans_version=v0.3.4

stage=$(mktemp -d)
trap 'find "$stage" -depth -delete' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir -p "$stage/proto/trans/v1"
cp api/buf.yaml api/buf.lock api/buf.gen.yaml "$stage/"
(cd api/proto && find mast -name '*.proto' -exec sh -c 'mkdir -p "$1/proto/$(dirname "$2")" && cp "$2" "$1/proto/$2"' _ "$stage" {} \;)
if [ "$GOWORK" = off ]; then
    (cd api && "$go_bin" mod download "$trans_module@$trans_version")
    cache=$("$go_bin" env GOMODCACHE)
    trans_dir="$cache/$trans_module@$trans_version/trans/v1"
else
    trans_dir=$(cd api && "$go_bin" list -f '{{.Dir}}' "$trans_module/trans/v1")
    generator="$stage/protoc-gen-go-trans"
    (cd api && "$go_bin" build -o "$generator" "$trans_module/cmd/protoc-gen-go-trans")
    sed "s|\[go, run, \"$trans_module/cmd/protoc-gen-go-trans@$trans_version\"\]|[\"$generator\"]|" \
        api/buf.gen.yaml > "$stage/buf.gen.yaml"
fi
cp "$trans_dir/access.proto" "$trans_dir/binding.proto" "$stage/proto/trans/v1/"

(
    cd "$stage"
    "$buf_bin" lint --path proto/mast
    "$buf_bin" generate --path proto/mast
)
rm -rf api/gen/go/mast
(cd "$stage/gen/go" && find mast -name '*.pb.go' -exec sh -c 'mkdir -p "$1/$(dirname "$2")" && cp "$2" "$1/$2"' _ "$root/api/gen/go" {} \;)
