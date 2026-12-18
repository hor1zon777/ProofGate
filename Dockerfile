FROM alpine:3.23 AS updater
ARG ALPINE_MIRROR
RUN set -eu; \
    if [ -n "${ALPINE_MIRROR:-}" ]; then \
        mirror="${ALPINE_MIRROR%/}"; \
        case "$mirror" in \
            *[!a-zA-Z0-9._:/-]*) echo "Invalid Alpine mirror URL" >&2; exit 1 ;; \
            https://?*) ;; \
            *) echo "ALPINE_MIRROR must be an HTTPS repository root" >&2; exit 1 ;; \
        esac; \
        branch="v$(cut -d. -f1,2 /etc/alpine-release)"; \
        printf '%s/%s/main\n%s/%s/community\n' "$mirror" "$branch" "$mirror" "$branch" > /etc/apk/repositories; \
    fi
RUN apk add --no-cache bash ca-certificates coreutils curl docker-cli docker-cli-buildx docker-cli-compose flock git su-exec tar \
    && mkdir -p /run/proofgate && chown 10001:10001 /run/proofgate
COPY scripts/docker-updater.sh /usr/local/bin/docker-updater.sh
WORKDIR /workspace
ENTRYPOINT ["/bin/bash", "/usr/local/bin/docker-updater.sh"]

FROM node:24-bookworm-slim AS frontend
WORKDIR /src
COPY package.json package-lock.json ./
ARG NPM_REGISTRY=https://registry.npmjs.org
RUN npm ci --no-audit --no-fund --registry="$NPM_REGISTRY"
COPY web/ web/
COPY CHANGELOG.md ./
COPY examples/ examples/
COPY tests/frameworks.ts tests/frameworks.ts
RUN npm run build

FROM golang:1.26.6-bookworm AS backend
WORKDIR /src
COPY go.mod go.sum ./
ARG GOPROXY
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY web/assets.go web/assets.go
COPY --from=frontend /src/web/dist/ web/dist/
RUN CGO_ENABLED=0 go build -trimpath -o /out/proofgate ./cmd/proofgate

FROM alpine:3.23
RUN addgroup -g 10001 proofgate \
    && adduser -D -H -u 10001 -G proofgate proofgate \
    && mkdir -p /var/lib/proofgate/data /run/proofgate \
    && chown 10001:10001 /var/lib/proofgate/data /run/proofgate \
    && chmod 0700 /var/lib/proofgate/data
COPY --from=backend /out/proofgate /usr/local/bin/proofgate
COPY THIRD_PARTY_NOTICES.txt /usr/share/doc/proofgate/
USER 10001:10001
WORKDIR /var/lib/proofgate
ENTRYPOINT ["/usr/local/bin/proofgate"]
CMD ["-addr", ":8787", "-data", "/var/lib/proofgate/data"]
