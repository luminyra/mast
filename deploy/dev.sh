#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
local_cfg="$root/deploy/mast.local.toml"
if [ ! -f "$local_cfg" ]; then
    op_key=$(cd "$root" && go run ./cmd/mast key -operator)
    seal_key=$(cd "$root" && go run ./cmd/mast keygen)
    sed -e "s|mo_change_me|$op_key|" \
        -e "s|^# key = \"\".*|key = \"$seal_key\"|" \
        -e "s|@localhost:5432|@postgres:5432|" \
        "$root/deploy/mast.toml" > "$local_cfg"
    echo "wrote $local_cfg"
    echo "  operator key: $op_key"
    echo "  add an app and make its keys with it: see Quick start in README.md"
fi
