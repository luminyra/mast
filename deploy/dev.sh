#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
local_cfg="$root/deploy/mast.local.toml"
if [ ! -f "$local_cfg" ]; then
    op_key=$(cd "$root" && go run ./cmd/mast key -operator)
    app_key=$(cd "$root" && go run ./cmd/mast key)
    read_key=$(cd "$root" && go run ./cmd/mast key -read-only)
    sed -e "s|mo_change_me|$op_key|" \
        -e "s|mk_change_me|$app_key|" \
        -e "s|mr_change_me_to_what_mast_key_read_only_prints|$read_key|" \
        -e "s|@localhost:5432|@postgres:5432|" \
        "$root/deploy/mast.toml" > "$local_cfg"
    echo "wrote $local_cfg"
    echo "  operator key: $op_key"
    echo "  demo app key, which may publish: $app_key"
    echo "  demo read-only key for prod: $read_key"
fi
