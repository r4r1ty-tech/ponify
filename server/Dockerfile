# syntax=docker/dockerfile:1

# Сборка статического бинарника (CGO не нужен: modernc.org/sqlite — pure Go).
FROM golang:1.27.4-alpine AS builder
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=linux
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/spotik-syncd ./cmd/spotik-syncd

# Минимальный runtime: alpine + ca-certificates + busybox (sh/rm/wget/id/touch).
# HTTP-сервер работает за Caddy, TLS терминируется на хосте.
FROM alpine:3.22
RUN apk add --no-cache ca-certificates \
    && addgroup -g 10001 -S spotik \
    && adduser -u 10001 -S -D -H -G spotik -s /sbin/nologin spotik \
    && mkdir -p /var/lib/spotik/backups \
    && chown -R 10001:10001 /var/lib/spotik \
    && chmod 750 /var/lib/spotik \
    && chmod 700 /var/lib/spotik/backups

COPY --from=builder /out/spotik-syncd /opt/spotik/spotik-syncd
RUN chmod 0755 /opt/spotik/spotik-syncd

# В rootless Docker uid 10001 мапится в subuid пользователя deploy;
# запись в /var/lib/spotik обеспечивается named volume, инициализированным
# из образа (владелец 10001:10001). Bind-каталог на хосте так не сработает
# без chown в subuid (см. README).
# ENTRYPOINT намеренно не задан: compose/audit вызывают бинарник явно
# (/opt/spotik/spotik-syncd serve|import-catalog|token|backup ...).
USER 10001:10001
EXPOSE 8787
STOPSIGNAL SIGTERM
CMD ["/opt/spotik/spotik-syncd", "serve", "--addr", "0.0.0.0:8787", "--db", "/var/lib/spotik/manifest.db"]
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8787/healthz || exit 1
