# Monlook

Monlook is a read-only dashboard for one or more Monit instances. It polls
`GET /_status2?format=xml&level=full` on startup and every 60 seconds. Go renders
the dashboard as HTML. The reverse proxy handles browser authentication.

![Monlook dashboard overview with sample Monit data](docs/dashboard.png)

## Run with Docker Compose

Copy the example files from the repository root.

```sh
cp config.example.yaml config.yaml
cp .env.example .env
```

In `config.yaml`, give each Monit instance exactly one of `url` (an HTTP(S)
base URL reachable from the container) or `unix_socket` (an absolute socket
path inside the container). You can mix the two connection types. Keep the
example's `0.0.0.0:8080` listen address and
`/data/monlook.db` database path. Use a stable instance ID to retain history
across name or address changes.

If Monit requires HTTP Basic authentication, set `username` and
`password_env: MONLOOK_MONIT_PASSWORD` in `config.yaml`, then set
`MONLOOK_MONIT_PASSWORD` in `.env`. Restrict access with `chmod 600 .env`.

Set `MONLOOK_NETWORK` in `.env` to an existing Docker network. For a containerized
reverse proxy, use the same network as the proxy. The default is
`home_internal`. If you need to create that network, run
`docker network create home_internal`.

### Connect through a Unix socket

Configure a dedicated read-only Monit user. Set the socket's Monit `GID` to
the dedicated socket group and set `PERMISSION 0660`. Set Monlook's `PGID` to
that group's numeric ID and give the group search access to the socket
directory. The configured `PUID` also needs write access to Monlook's history.

Add a read-only bind mount of the socket directory in `compose.override.yml`.
Mounting the directory lets Monlook see the replacement socket after Monit
recreates it.

```yaml
services:
  monlook:
    volumes:
      - type: bind
        source: /srv/monit/socket
        target: /run/monit
        read_only: true
        bind:
          create_host_path: false
```

For `/srv/monit/socket/monit.sock` on the host, set
`unix_socket: /run/monit/monit.sock` on the instance.

### Choose where to store history

Leave `MONLOOK_DATA_DIR` empty to use the `monlook-data` named volume. To
bind-mount a host directory, use an absolute path or a path starting with
`./`, such as `MONLOOK_DATA_DIR=./monlook-data`.

`PUID` and `PGID` default to `1000`. A new Docker-managed volume uses those
IDs. The distroless container starts directly as the configured user and needs
read access to `config.yaml` and write access to `/data`. For an existing
volume, set the IDs to match its owner. For a bind mount or a new volume with
custom IDs, provision the directory and any existing SQLite files with the
appropriate ownership before startup. Remove legacy `CHOWN_MODE` and `UMASK`
settings from `.env`. `TZ` sets the container time zone.

### Start or update Monlook

Compose pulls `ghcr.io/malwikl/monlook:latest` by default. Set
`MONLOOK_VERSION=0.3.1` in `.env` to pin that release. Images are available for
Linux AMD64 and ARM64.

```sh
docker compose pull
docker compose up -d
```

Open <http://127.0.0.1:8080/> locally. Change `MONLOOK_PORT` in `.env` if
port 8080 is in use. For a reverse proxy on the shared Docker network, use
`monlook:8080` as the authenticated upstream and serve Monlook at the root of
its own hostname. View startup logs with `docker compose logs monlook`.

To build the image from source and run it with Compose, use the local tag.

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
  Monit service groups appear when they have checks. Checks with multiple
  memberships appear in each group and count once in the server totals. Checks
  without a group are hidden by default. Select **Show ungrouped checks**
  beside a server’s alert totals to see them. Reports that omit group data use the
  built-in categories. Select a group to open its checks, metrics, and program
  output. The theme switch follows the browser preference by default and
  stores your choice in the browser.
- **Group ratings** use the last check result reported in Monit's status
  field. An error is Critical, a change is Warning, and a group is Healthy
  when all its checks report OK. Resource ratings also require CPU, RAM,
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
- **History retention** is optional. Set `history_max_entries: 10000` in
  `config.yaml` to keep the newest 10,000 observations across all instances.
  Monlook also keeps each check's and connection's latest state if it falls
  outside that window. The default of 0 keeps all history. Pruning runs on
  each poll and SQLite reuses freed space as history grows.

The project is split into XML intake and categorization in `monit.go`, SQLite
history in `history.go`, polling and routing in `main.go`, and the embedded
templates and styles in `web/`.

Monit references
[check configuration](https://mmonit.com/monit/documentation/monit.html) and
[native service and monitoring state enums](https://sources.debian.org/src/monit/1%3A5.27.2-1/src/monit.h).
