# The console as an nginx image. MAST_SERVER names the mast it
# calls; unset, it calls its own origin. MAST_WARD is the origin of the
# ward that signs users in, for the CSP. Build from this directory:
#
#	docker build -t mast-console .
#	docker run -p 8081:80 -e MAST_SERVER=https://mast.example.com -e MAST_WARD=https://auth.example.com mast-console
FROM node:24-alpine AS build
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY patches ./patches
RUN pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

FROM nginx:1.29-alpine
COPY deploy/nginx.conf.template /etc/nginx/templates/default.conf.template
COPY deploy/config.sh /docker-entrypoint.d/40-mast-config.sh
COPY --from=build /src/dist /usr/share/nginx/html
ENV MAST_SERVER="" MAST_WARD=""
