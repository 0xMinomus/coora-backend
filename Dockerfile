# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS builder

WORKDIR /src
RUN apk add --no-cache ca-certificates tzdata

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/coora-api ./cmd/api

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 coora
WORKDIR /app

COPY --from=builder /out/coora-api /app/coora-api

ENV PORT=8080 \
    GIN_MODE=release

USER coora
EXPOSE 8080
CMD ["/app/coora-api"]
