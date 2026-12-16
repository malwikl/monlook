# syntax=docker/dockerfile:1
FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
RUN apk add --no-cache build-base
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY web ./web
ARG MONLOOK_VERSION=dev
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w -X main.version=${MONLOOK_VERSION}" -o /monlook .

FROM ghcr.io/linuxserver/baseimage-alpine:3.24@sha256:9422d2bfe642ec27ee974bf58add50e4b3b9b5d15eeb41af0844e3cbc3e8f3e3
RUN apk upgrade --no-cache \
    && install -d -m 0750 /data
COPY --from=build --chown=0:0 --chmod=0555 /monlook /usr/local/bin/monlook
COPY --chown=0:0 root/ /
ENV PUID=1000 PGID=1000 UMASK=027 TZ=UTC CHOWN_MODE=auto \
    S6_BEHAVIOUR_IF_STAGE2_FAILS=2 S6_SERVICES_GRACETIME=20000
EXPOSE 8080
VOLUME ["/data"]
