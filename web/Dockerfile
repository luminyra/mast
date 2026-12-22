FROM node:24-alpine AS build
WORKDIR /app
COPY theme /theme
COPY mast/web /app
RUN corepack enable && pnpm install && pnpm build

FROM nginx:1.27-alpine
COPY --from=build /app/dist /usr/share/nginx/html
COPY mast/web/deploy/nginx.conf.template /etc/nginx/templates/default.conf.template
COPY mast/web/deploy/config.sh /docker-entrypoint.d/40-mast-config.sh
RUN chmod +x /docker-entrypoint.d/40-mast-config.sh
EXPOSE 80
