FROM golang:1.24-trixie AS build
WORKDIR /src
COPY go.mod go.sum *.go ./
COPY web ./web
RUN go build -trimpath -ldflags="-s -w" -o /monlook .

FROM debian:trixie-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /data \
    && chown 65532:65532 /data
COPY --from=build /monlook /usr/local/bin/monlook
USER 65532:65532
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["monlook", "-config", "/etc/monlook/config.yaml"]
