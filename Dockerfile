FROM node:24-bookworm-slim AS frontend
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ web/
COPY examples/ examples/
COPY tests/frameworks.ts tests/frameworks.ts
RUN npm run build

FROM golang:1.26.6-bookworm AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY web/assets.go web/assets.go
COPY --from=frontend /src/web/dist/ web/dist/
RUN CGO_ENABLED=0 go build -trimpath -o /out/proofgate ./cmd/proofgate

FROM alpine:3.23
RUN addgroup -g 10001 proofgate && adduser -D -H -u 10001 -G proofgate proofgate +    && mkdir -p /var/lib/proofgate/data +    && chown 10001:10001 /var/lib/proofgate/data +    && chmod 0700 /var/lib/proofgate/data
COPY --from=backend /out/proofgate /usr/local/bin/proofgate
COPY THIRD_PARTY_NOTICES.txt /usr/share/doc/proofgate/
USER 10001:10001
WORKDIR /var/lib/proofgate
ENTRYPOINT ["/usr/local/bin/proofgate"]
CMD ["-addr", "127.0.0.1:8787", "-data", "/var/lib/proofgate/data", "-setup-file"]
