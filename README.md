# Monlook

Monlook is a read-only dashboard for one or more Monit instances. It polls
`GET /_status?format=xml&level=full` on startup and every 60 seconds. Go renders
the dashboard as HTML. The reverse proxy handles browser authentication.

## Run with Docker Compose

Copy the example files and set each Monit URL in `config.yaml` to an address
reachable from the container. Use a stable instance ID to retain its history
across name or address changes.

```sh
cp config.example.yaml config.yaml
cp .env.example .env
```

Set `MONLOOK_NETWORK` in `.env` to the Docker network shared with your reverse
proxy. It defaults to `home_internal`. If you are setting up a new network,
create it first with `docker network create home_internal` or use the name you
set in `.env`.

```sh
docker compose pull
docker compose up -d
```

Open <http://127.0.0.1:8080/> locally. Use `monlook:8080` as the authenticated
upstream for a reverse proxy on the shared Docker network. Serve Monlook at the
root of its own hostname. Compose mounts the config read-only and stores SQLite
history in a named volume. The image runs as UID 65532 and needs read access to
the mounted config and write access to its data directory.

For Monit HTTP Basic authentication, set `username` and
`password_env: MONLOOK_MONIT_PASSWORD` in `config.yaml`, then set
`MONLOOK_MONIT_PASSWORD` in `.env`. To use another password variable, add it
to the Compose service's `environment` mapping.

The YAML configuration uses the keys shown in the example. `listen` defaults to
`127.0.0.1:8080` and `database` defaults to `monlook.db`. Keep the example's
`0.0.0.0:8080` and `/data/monlook.db` settings when running Compose.

The Compose file pulls `ghcr.io/malwikl/monlook:latest` by default. Set
`MONLOOK_VERSION=0.1.0` in `.env` to pin a release. GitHub Actions publishes
Linux AMD64 and ARM64 images when a GitHub release is published.

To build and run from source, use:

```sh
docker build -t ghcr.io/malwikl/monlook:local .
MONLOOK_VERSION=local docker compose up -d --pull never
```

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
