# ---- Stage 1: build ---------------------------------------------------------
FROM golang:1.26-alpine AS builder

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -trimpath \
    -o /app ./cmd/api

# ---- Stage 2: run -----------------------------------------------------------
# alpine rather than scratch: the healthcheck in docker-compose.yml uses wget,
# and scratch has no shell or utilities. alpine adds ~5 MB and provides a
# minimal userspace that supports health checks, debugging, and signal handling.
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata wget

COPY --from=builder /app /app

EXPOSE 8080

USER 65534:65534

ENTRYPOINT ["/app"]