# Monlook: opt-in Distroless candidate

Use a separate test environment and a copy of the database or a disposable volume. Copy `config.example.yaml` to `config.yaml` if needed and point it at a test Monit instance. Create or choose the external network documented in `compose.yml`. Then run `docker compose -p monlook-distroless -f compose.distroless.yml up --build` with an unused `MONLOOK_PORT`. Verify the dashboard and history, then restart and verify existing data is still available.

The image runs the same Go/CGO SQLite application with a Debian 13 glibc runtime. The application starts directly, with no s6, BusyBox, or shell. Compose translates `PUID`/`PGID` to the process identity; defaults are 1000:1000. The host must provide readable configuration and writable storage for that identity. There is no automatic chown. The candidate honors octal `UMASK` (default `027`) before any application file writes. A clean named volume uses the default identity; provision access first for custom IDs. Keep the existing paths `/data` and `/etc/monlook/config.yaml`. Do not launch both variants against one writable database.

Production Compose, image tags, and the release workflow remain unchanged. Candidate CI builds and scans on amd64 and ARM64 without publishing. For release, verify existing-volume upgrades and rescan the exact candidate before promotion.
