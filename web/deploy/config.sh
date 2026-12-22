#!/bin/sh
set -eu
cat > /usr/share/nginx/html/config.json <<EOF
{"server":"${MAST_SERVER:-}"}
EOF
