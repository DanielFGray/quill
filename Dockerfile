# The Quill playground: a static site built from source, served by Caddy.
#
# Build: Go compiles cmd/quill-wasm (playground/src/compiler/build.ts runs `go build` during
# the Vite build), and `bun run build` in playground/ writes playground/dist, including a copy of
# runtime/js. Go 1.27 comes from the official golang image because go.mod requires it.
FROM docker.io/oven/bun:1.5.0 AS build
COPY --from=docker.io/library/golang:1.27 /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH CGO_ENABLED=0
WORKDIR /src
# Dependencies first, so a source-only change reuses the cached install layers. The prepare
# script patches TypeScript for lint-time Effect diagnostics, which the build does not need.
COPY package.json bun.lock ./
COPY playground/package.json playground/
COPY runner-core/package.json runner-core/
RUN bun install --frozen-lockfile --ignore-scripts
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN cd playground && bun run build

# Caddy serves the files: it sends application/wasm for the compiler binary (the browser
# streams it only with that type), compresses text, and answers GET / with 200 for the
# platform's HTTP health check. Admin API and automatic HTTPS are off; Traefik terminates TLS.
FROM docker.io/library/caddy:2-alpine
RUN printf '%s\n' \
  '{' '	admin off' '	auto_https off' '}' \
  ':8080 {' '	root * /srv' '	encode zstd gzip' \
  '	@hashed path /assets/*' '	header @hashed Cache-Control "public, max-age=31536000, immutable"' \
  '	file_server' '}' > /etc/caddy/Caddyfile
COPY --from=build /src/playground/dist /srv
EXPOSE 8080
