# syntax=docker/dockerfile:1
FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
RUN apk add --no-cache build-base
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY web ./web
ARG MONLOOK_VERSION=dev
RUN CGO_ENABLED=1 go build -trimpath -tags netgo,osusergo \
    -ldflags="-s -w -linkmode external -extldflags -static -X main.version=${MONLOOK_VERSION}" \
    -o /monlook . \
    && install -d -m 0750 /runtime/data

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build --chown=1000:1000 /runtime/ /
COPY --from=build --chown=0:0 --chmod=0555 /monlook /usr/local/bin/monlook
ENV TZ=UTC
USER 1000:1000
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/usr/local/bin/monlook"]
CMD ["-config", "/etc/monlook/config.yaml"]
