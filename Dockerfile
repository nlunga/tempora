# syntax=docker/dockerfile:1.7
#
# Tempora multi-target build. One file, three deployable images:
#   docker build --target api    -t tempora/api .     # Component B
#   docker build --target mailer -t tempora/mailer .  # Component C (Go engine)
#   docker build --target web    -t tempora/web .     # Component A (+ reverse proxy)
# Postfix (Component C SMTP edge) is built from deploy/postfix/Dockerfile.

ARG GO_VERSION=1.26
ARG NODE_VERSION=24
ARG CADDY_VERSION=2.11.9

# ---------- Go build (cross-compiles natively for the target platform) ----------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS go-build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags="-s -w -X github.com/nlunga/tempora/internal/api.Version=${VERSION} -X github.com/nlunga/tempora/internal/mailer.Version=${VERSION}" \
      -o /out/bin/ ./cmd/... \
 && mkdir -p /out/data /out/backups

# ---------- Caddy, rebuilt with the current Go toolchain ----------
# The official binary is built with the Go release and dependencies of its
# release day; rebuilding the same Caddy version with today's Go and patched
# x/net and compress picks up their security fixes (Trivy scans the result).
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS caddy-build
ARG CADDY_VERSION
ARG TARGETOS
ARG TARGETARCH
WORKDIR /caddy
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    printf '%s\n' 'package main' \
      'import (' '	caddycmd "github.com/caddyserver/caddy/v2/cmd"' '	_ "github.com/caddyserver/caddy/v2/modules/standard"' ')' \
      'func main() { caddycmd.Main() }' > main.go \
 && go mod init tempora/caddy \
 && go get github.com/caddyserver/caddy/v2@v${CADDY_VERSION} \
      golang.org/x/net@v0.64.0 github.com/klauspost/compress@v1.20.2 \
 && go mod tidy \
 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/caddy . \
 && /out/caddy version >/dev/null 2>&1 || [ "$TARGETARCH" != "$(go env GOARCH)" ]

# ---------- Core backend ----------
FROM gcr.io/distroless/static-debian12:nonroot AS api
COPY --from=go-build /out/bin/tempora-api /usr/local/bin/tempora-api
COPY --from=go-build --chown=65532:65532 /out/data /data
COPY --from=go-build --chown=65532:65532 /out/backups /backups
ENV TEMPORA_API_DATA_DIR=/data
USER 65532:65532
EXPOSE 8080 8081
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 CMD ["/usr/local/bin/tempora-api", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/tempora-api"]
CMD ["serve"]

# ---------- Email processing engine ----------
FROM gcr.io/distroless/static-debian12:nonroot AS mailer
COPY --from=go-build /out/bin/tempora-mailer /usr/local/bin/tempora-mailer
COPY --from=go-build --chown=65532:65532 /out/data /data
ENV TEMPORA_MAILER_DATA_DIR=/data
USER 65532:65532
EXPOSE 8082
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 CMD ["/usr/local/bin/tempora-mailer", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/tempora-mailer"]
CMD ["serve"]

# ---------- Frontend build ----------
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-alpine AS web-build
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
# The documentation is rendered into the /docs pages at build time. Links
# to source files outside docs/ are checked by CI, not here, because the
# rest of the repository is not in this stage.
COPY docs /docs
COPY CHANGELOG.md /CHANGELOG.md
# Public contact address shown on the privacy, terms and abuse pages.
ARG TEMPORA_ABUSE_EMAIL=""
RUN VITE_TEMPORA_ABUSE_EMAIL="$TEMPORA_ABUSE_EMAIL" TEMPORA_DOCS_CHECK_SOURCE_LINKS=false npm run build

# ---------- Frontend + reverse proxy (Caddy, non-root, high ports) ----------
FROM caddy:${CADDY_VERSION}-alpine AS web
RUN apk upgrade --no-cache && apk del --no-cache curl \
 && mkdir -p /data /config && chown -R 65532:65532 /data /config
# Our rebuilt binary replaces the upstream one. It carries no file
# capability (the upstream cap_net_bind_service xattr cannot be exec'd under
# no-new-privileges + cap_drop ALL); Caddy binds unprivileged ports here.
COPY --from=caddy-build /out/caddy /usr/bin/caddy
COPY deploy/caddy/Caddyfile /etc/caddy/Caddyfile
COPY --from=web-build /web/dist /srv
USER 65532:65532
EXPOSE 8080 8443
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8079/healthz"]
CMD ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]
