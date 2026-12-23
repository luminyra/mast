#!/bin/sh
# Writes config.json from MAST_SERVER and LOOK_DOMAIN before nginx starts.
set -eu
printf '{"server":"%s","look_domain":"%s"}\n' "${MAST_SERVER:-}" "${LOOK_DOMAIN:-}" > /usr/share/nginx/html/config.json
