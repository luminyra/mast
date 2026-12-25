#!/bin/sh
# Writes config.json from MAST_SERVER, LOOK_DOMAIN and CONSOLES before nginx starts.
set -eu
printf '{"server":"%s","look_domain":"%s","consoles":%s}\n' "${MAST_SERVER:-}" "${LOOK_DOMAIN:-}" "${CONSOLES:-null}" > /usr/share/nginx/html/config.json
