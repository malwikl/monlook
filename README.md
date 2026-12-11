# Monlook

Monlook is a read-only dashboard for one or more Monit instances. It polls
`GET /_status?format=xml&level=full` on startup and every 60 seconds. Go renders
the dashboard as HTML. The reverse proxy handles browser authentication.

## Run with Docker

Copy [config.example.yaml](config.example.yaml) to `config.yaml` and set each
instance URL to the base address reachable from the container. The example uses
a bridge address for a host-local Monit instance. Replace it with the address
for your deployment.
Use a stable instance ID to retain its history across name or address changes.

```sh
cp config.example.yaml config.yaml
docker pull ghcr.io/malwikl/monlook:0.1.0
docker run -d --name monlook --network home_internal \
  --publish 127.0.0.1:8080:8080 \
  --mount "type=bind,source=$PWD/config.yaml,target=/etc/monlook/config.yaml,readonly" \
  --mount type=volume,source=monlook-data,target=/data \
  ghcr.io/malwikl/monlook:0.1.0
```

Open <http://127.0.0.1:8080/> locally. For this host's containerized reverse proxy on
`home_internal`, use `monlook:8080` as the authenticated upstream. Serve Monlook at the root
of its own hostname. The image runs as UID 65532 and needs read access to the
mounted config and write access to its data directory.

For Monit HTTP Basic authentication, set `username` and `password_env`. Pass
the named variable to Docker with `--env VARIABLE_NAME`, or supply it through
the equivalent environment configuration in your deployment.

The YAML configuration uses the keys shown in the example. `listen` defaults to
`127.0.0.1:8080` and `database` defaults to `monlook.db`.

GitHub Actions builds and publishes the image for Linux AMD64 and ARM64 when a
GitHub release is published. Release `v0.1.0` produces image tag `0.1.0`. The
latest stable GitHub release also receives the `latest` image tag. Authenticate
with GHCR before pulling if the package is private.

To build from source, run `docker build -t monlook:local .` and use
`monlook:local` in the run command above.

## Run locally

Go 1.24 with CGO and a C compiler are required. Set the example config's listen address
to `127.0.0.1:8080`, database to `monlook.db` and Monit URL to
`http://127.0.0.1:2812` for direct access to Monit on this host.

```sh
go run -buildvcs=false . -config config.yaml
go test -buildvcs=false ./...
```

## Dashboard behavior

- **Overview** shows a summary and recent status history for each server.
  Categories appear when they have checks. Select a category to open its checks,
  metrics, and program output. The theme
  switch follows the browser preference by default and stores your choice in
  the browser.
- **Category ratings** use Monit's check states. An error is Critical and a
  change is Warning. Unmonitored, waiting, and initializing checks are excluded
  from ratings and alert counts. A category with only excluded checks has no
  rating. Healthy means
  all rated checks report OK. Resource ratings also require CPU, RAM,
  and swap readings. During an outage, ratings show Unavailable and the detail
  view retains the last successful report. Program output is displayed as
  plain text.
- **Events** lists the latest 100 observed state transitions per selection.
  SQLite records the initial observation as a baseline for status history.
  Subsequent events include transitions between native check states, changes to
  the native error mask, removed checks, and Monit connection changes.
- **Status history** reconstructs the latest 100 intervals from those records.
  Select an instance or follow a check's link from the overview. Times are UTC
  and reflect when Monlook observed a state. Check states carry forward during
  polling gaps. The Monit connection has its own history for observed outages.
  Events that happen and clear between polls may be missed.

The project is split into XML intake and categorization in `monit.go`, SQLite
history in `history.go`, polling and routing in `main.go`, and the embedded
templates and styles in `web/`.

Monit references
[check configuration](https://mmonit.com/monit/documentation/monit.html) and
[native service and monitoring state enums](https://sources.debian.org/src/monit/1%3A5.27.2-1/src/monit.h).
