#!/bin/sh
# Writes the local configuration that compose.yaml runs mast with, once:
# mast.local.toml, a copy of mast.toml with fresh secrets, and postgres-password,
# the password in its database.url for PostgreSQL. Existing files are kept.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
local_cfg="$root/deploy/mast.local.toml"
password_file="$root/deploy/postgres-password"
if [ ! -f "$local_cfg" ]; then
    op_key=$(cd "$root" && go run ./cmd/mast key -operator)
    seal_key=$(cd "$root" && go run ./cmd/mast keygen)
    password=$(openssl rand -hex 24)
    sed -e "s|mo_change_me|$op_key|" \
        -e "s|^# key = \"\".*|key = \"$seal_key\"|" \
        -e "s|mast:mast@localhost:5432|mast:$password@postgres:5432|" \
        "$root/deploy/mast.toml" > "$local_cfg"
    rm -f "$password_file"
    echo "wrote $local_cfg"
    echo "  operator key: $op_key"
    echo "  add an app and make its keys with it: see Quick start in README.md"
    echo "  a database from before keeps its password: remove it with"
    echo "  docker compose --file deploy/compose.yaml down --volumes"
fi
if [ ! -f "$password_file" ]; then
    # What the configuration says, also one from before this file was written. A
    # database elsewhere is no concern of the one here, which gets any password.
    password=$(sed -n 's|^url = "postgres://mast:\([^@]*\)@postgres:5432/.*|\1|p' "$local_cfg")
    printf '%s\n' "${password:-$(openssl rand -hex 24)}" > "$password_file"
    # The container reads it as a user of its own.
    chmod 644 "$password_file"
    echo "wrote $password_file"
    if [ "$password" = mast ]; then
        echo "  the password is still the one that everybody knows: to change it, remove $local_cfg"
        echo "  and the database, with docker compose --file deploy/compose.yaml down --volumes, and run this again"
    fi
fi
