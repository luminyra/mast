#!/bin/sh
# Writes config.json from MAST_SERVER before nginx starts.
set -eu
printf '{"server":"%s"}\n' "${MAST_SERVER:-}" > /usr/share/nginx/html/config.json
