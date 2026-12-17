# syntax=docker/dockerfile:1

# ==============================================================================
# Stage 1: Go 1.24 Alpine builder & dev base
# ==============================================================================
FROM golang:1.24-alpine AS dev

RUN apk add --no-cache git ca-certificates tzdata \
    && go install github.com/air-verse/air@latest

WORKDIR /app

COPY go.mod go.sum* ./
RUN go mod download

EXPOSE 8083

CMD ["air", "-c", ".air.toml"]

# ==============================================================================
# Stage 2: Static binary builder
# ==============================================================================
FROM golang:1.24-alpine AS builder

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app

COPY go.mod go.sum* ./
RUN go mod download

COPY . .

ARG APP_VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X github.com/azurlanebob/go-chat/internal/domain.AppVersion=${APP_VERSION}" -o /out/go-chat ./cmd/server

# ==============================================================================
# Stage 3: Ultra-slim Alpine production runtime (non-root)
# ==============================================================================
FROM alpine:3.21 AS production

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 1000 -S app && adduser -u 1000 -S app -G app

WORKDIR /app

COPY --from=builder --chown=app:app /out/go-chat /app/go-chat

USER app

EXPOSE 8083

HEALTHCHECK --interval=15s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8083/healthz || exit 1

ENTRYPOINT ["/app/go-chat"]
