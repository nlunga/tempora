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
# Public contact address shown on the privacy, terms and abuse pages.
ARG TEMPORA_ABUSE_EMAIL=""
RUN VITE_TEMPORA_ABUSE_EMAIL="$TEMPORA_ABUSE_EMAIL" npm run build

# ---------- Frontend + reverse proxy (Caddy, non-root, high ports) ----------
FROM caddy:${CADDY_VERSION}-alpine AS web
# The upstream binary carries a cap_net_bind_service file capability, which
# the kernel refuses to exec under no-new-privileges + cap_drop ALL. Caddy
# binds unprivileged ports here, so copy the binary to drop the xattr.
RUN apk upgrade --no-cache && apk del --no-cache curl \
 && cp /usr/bin/caddy /usr/bin/caddy.nocap && mv -f /usr/bin/caddy.nocap /usr/bin/caddy \
 && mkdir -p /data /config && chown -R 65532:65532 /data /config
COPY deploy/caddy/Caddyfile /etc/caddy/Caddyfile
COPY --from=web-build /web/dist /srv
USER 65532:65532
EXPOSE 8080 8443
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8079/healthz"]
CMD ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]
