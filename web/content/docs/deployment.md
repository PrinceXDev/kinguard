---
title: Deployment
description: Run the whole stack with Docker Compose, and what each container does to stay locked down.
group: Operate
order: 7
---

Kinguard ships a `Dockerfile` for the agent, `web/Dockerfile` for the dashboard and a `docker-compose.yml` that runs both with Mailpit. It is built for a sandbox or a single trusted machine: every port is bound to `127.0.0.1`.

## One command

```powershell tab="PowerShell"
docker compose up --build
```
```bash tab="bash"
docker compose up --build
```

| Service | Image | URL on your machine |
|---|---|---|
| `mailpit` | `axllent/mailpit:latest` | http://localhost:8025 (inbox and API), SMTP on `127.0.0.1:1025` |
| `kinguard` | built from `Dockerfile` | http://localhost:8080 (API) |
| `web` | built from `web/Dockerfile` | http://localhost:3000 (dashboard) |

**What you will see:** Mailpit starts, then the agent logs `kinguard running`, then the dashboard serves on port 3000.

### Configuration in Compose

- The `kinguard` service loads `.env` if it exists (`required: false`), so the same file you use locally works.
- Compose then **overrides** three values: `KG_ADDR=0.0.0.0:8080` (listen inside the container), `KG_WEB_ORIGIN=http://localhost:3000`, and `MAILPIT_URL=http://mailpit:8025`.
- The dashboard's API URL is a **build argument**: `NEXT_PUBLIC_KG_API=http://localhost:8080`. It is baked in at build time, including into the dashboard's CSP. Change it and rebuild if the API moves.

### Guardian token

Set `KG_GUARDIAN_TOKEN` in `.env`. If you do not, the agent generates one at each start and prints it once. Find it with:

```powershell tab="PowerShell"
docker compose logs kinguard
```
```bash tab="bash"
docker compose logs kinguard
```

### Using kgctl with the stack

From your machine, `kgctl` works as usual against `http://127.0.0.1:8080` (set `KG_GUARDIAN_TOKEN` in your shell or `.env`). `kgctl mail` reaches Mailpit's SMTP on `127.0.0.1:1025`.

The image also contains `kgctl`. Because the image is distroless there is no shell, but you can run the binary directly:

```bash
docker compose exec kinguard /app/kgctl status
```

### Where data lives

| Volume | Mounted at | Holds |
|---|---|---|
| `kg-data` | `/app/data` | database, keys, inbox, outbox, reports, `KILL` file |
| `kg-traces` | `/app/traces` | `audit.jsonl` |

These are named Docker volumes, not your local `data/` and `traces/` folders. Dropping a file into your local `data/inbox/` does nothing for the container. Use `kgctl send`, `kgctl mail` or the webhook instead. Running `kgctl verify-audit` on your host checks your local log, not the container's; use `docker compose exec kinguard /app/kgctl verify-audit` for that.

The file trigger for the kill switch also lives inside the volume. From outside, use the dashboard, `kgctl kill`, or `POST /api/kill`. The daemon polls for the file every second because file-change events are unreliable on Docker volumes.

## How the containers are hardened

### Agent image (`Dockerfile`)

| Measure | Detail |
|---|---|
| Static binaries | Built with `CGO_ENABLED=0`, `-trimpath`, `-ldflags="-s -w"`. SQLite is the pure-Go `modernc.org/sqlite`, so no C toolchain is needed. |
| Distroless base | `gcr.io/distroless/static-debian12:nonroot`: no shell, no package manager. |
| Non-root | Runs as `nonroot:nonroot` (uid 65532). `data/` and `traces/` are created owned by 65532 so named volumes inherit the owner. |
| Minimal contents | Only `kinguardd`, `kgctl`, `config/` and `traps/` are copied in. |

### Dashboard image (`web/Dockerfile`)

Multi-stage `node:22-alpine` build with Next's `standalone` output. Runs as the `node` user with `NODE_ENV=production` and telemetry disabled.

### Compose settings

| Setting | `kinguard` | `web` | Effect |
|---|---|---|---|
| `read_only: true` | yes | yes | Root filesystem cannot be written; only volumes (and `tmpfs` for web) can. |
| `tmpfs` | | `/tmp`, `/app/.next/cache` | Scratch space for Next in memory. |
| `cap_drop: [ALL]` | yes | yes | No Linux capabilities. |
| `security_opt: no-new-privileges:true` | yes | yes | No privilege gain through setuid binaries. |
| Ports on `127.0.0.1` | yes | yes | Not reachable from other machines. Mailpit too. |
| `restart: unless-stopped` | yes | yes | Comes back after a crash or reboot. |

### API hardening (all deployments)

The API sends `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cross-Origin-Resource-Policy: same-site` and `Cache-Control: no-store`, plus HSTS when served over TLS. HTTP server timeouts: 5 s to read headers, 120 s idle. On SIGINT or SIGTERM it shuts down with a 5 s grace period.

## CI checks

`.github/workflows/ci.yml` runs on every push and pull request with read-only permissions:

| Job | Steps |
|---|---|
| `go` | `go vet`, `go test -race`, the trap pack in gullible mock mode, `govulncheck`, `gosec` |
| `web` | `npm ci`, `npm audit --audit-level=high`, `eslint`, `next build` |
| `secrets` | gitleaks over the full history |

## Before exposing it beyond localhost

The stack is not ready to face the internet as is. At least:

- Put it behind a TLS reverse proxy you control, and keep the API itself on `127.0.0.1`. The router trusts `X-Forwarded-For` / `X-Real-IP` for rate limiting.
- Set `KG_VIEW_TOKEN` so reads are not open to anything that reaches the port, and give it to family members who should watch but not act.
- Set `KG_DATA_KEY` from a secret store instead of the local key file, and keep the audit signing key safe.
- Pin the Mailpit image to a version tag (the compose file uses `latest` and says to pin before release).

See [Threat model](/docs/threat-model) for the full list of gaps.
