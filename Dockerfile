ARG GO_VERSION=1.25

FROM golang:${GO_VERSION}-alpine AS builder

RUN apk update && apk add alpine-sdk git && rm -rf /var/cache/apk/*

ENV CGO_ENABLED=1

RUN mkdir -p /api
WORKDIR /api

COPY go.mod .
COPY go.sum .
RUN go mod download

COPY . .
RUN go build -o ./app ./main.go

FROM alpine:latest

LABEL org.opencontainers.image.source="https://github.com/etorhub/podgrab"

ENV CONFIG=/config
ENV DATA=/assets
# Optional owner for files created under /config and /assets.
# Both must be integers, otherwise they are ignored. The process keeps running
# as root. Override at runtime: docker run -e PUID=1000 -e PGID=1000
ENV PUID=""
ENV PGID=""
ENV GIN_MODE=release
VOLUME ["/config", "/assets"]
RUN apk update && apk add ca-certificates && rm -rf /var/cache/apk/*
RUN mkdir -p /config; \
    mkdir -p /assets; \
    mkdir -p /api

RUN chmod 777 /config; \
    chmod 777 /assets

WORKDIR /api
COPY --from=builder /api/app .
COPY client ./client
COPY webassets ./webassets

EXPOSE 8080

ENTRYPOINT ["./app"]