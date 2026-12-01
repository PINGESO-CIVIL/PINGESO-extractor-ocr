# syntax=docker/dockerfile:1.7
# Etapa 1: Construcción (Build)
FROM --platform=$BUILDPLATFORM node:22.22.0-alpine3.23@sha256:e4bf2a82ad0a4037d28035ae71529873c069b13eb0455466ae0bc13363826e34 AS build-stage
WORKDIR /app
RUN corepack enable
COPY package.json pnpm-workspace.yaml pnpm-lock.yaml ./
COPY apps/web/package.json ./apps/web/
RUN --mount=type=cache,target=/root/.local/share/pnpm/store pnpm install --frozen-lockfile --ignore-scripts
COPY apps/web/ ./apps/web/
RUN pnpm --filter frontend build

# Etapa 2: Producción (Nginx)
FROM nginxinc/nginx-unprivileged:alpine@sha256:b5047b9b76845eac124358373c6852377c52e4b05834a47647e955dd91cb8f1e AS production-stage
USER 0:0
RUN apk upgrade --no-cache
COPY --from=build-stage --chown=101:101 /app/apps/web/dist /usr/share/nginx/html
COPY --chown=101:101 apps/web/nginx.conf /etc/nginx/conf.d/default.conf
USER 101:101
EXPOSE 8080
CMD ["nginx", "-g", "daemon off;"]
