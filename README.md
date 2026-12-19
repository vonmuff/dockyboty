# DockyBoty

Telegram bot and Mini App for monitoring a Linux VPS and managing Docker containers.

Built as a single static Go binary (`CGO_ENABLED=0`) with embedded frontend assets (`embed.FS`) and no external database. Runs in ~15-25 MB RAM with an ~8 MB Docker image.

## Features

- **Host metrics**: CPU, RAM, swap, load average, disk usage, and network RX/TX read from `/proc` and `statfs`. Streamed over `/ws/metrics` with an in-memory ring buffer (live + 24h history).
- **Docker**: talks directly to `/var/run/docker.sock` over HTTP. List containers, inspect, stats, start/stop/restart, disk usage (`df`), prune unused images, and live log streaming (`/ws/logs/{id}`).
- **Alerts**: container crash/OOM notifications via Docker events, RAM/disk thresholds with hysteresis, TLS certificate expiry checks, and cooldown deduplication.
- **Auth**: Telegram chat is one-way (alerts to `ADMIN_ID` + Mini App menu button). REST endpoints verify `Telegram.WebApp.initData` (HMAC-SHA256); WebSockets use single-use tickets (`POST /api/ws-token`) and `Origin` checks.
- **Optional AI helpers** (enabled when `AI_API_KEY` is set): container log triage and a read-only Ops assistant inside the Mini App (plus crash summaries in alerts).

## Local development

Run without Docker or Telegram credentials:

```bash
DEV_AUTH_BYPASS=true MOCK_DOCKER=true go run ./cmd/dockyboty
```

Open `http://localhost:8080`.

## Configuration

See [.env.example](.env.example) for the full list of environment variables.

| Variable | Default | Description |
| --- | --- | --- |
| `TELEGRAM_BOT_TOKEN` | - | Bot token from BotFather (required in prod) |
| `ADMIN_ID` | - | Allowed Telegram user ID (required in prod) |
| `WEBAPP_URL` | - | Public HTTPS URL of the Mini App |
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `DEV_AUTH_BYPASS` | `false` | Disable auth checks (local dev only) |
| `MOCK_DOCKER` | `false` | Use in-memory mock Docker client |
| `ALERT_RAM_THRESHOLD` | `90` | RAM alert threshold (%) |
| `ALERT_DISK_THRESHOLD` | `85` | Disk alert threshold (%) |
| `ALERT_COOLDOWN` | `15m` | Minimum interval between repeated alerts |
| `SSL_DOMAINS` | - | Comma-separated domains for TLS expiry checks |
| `AI_API_KEY` | - | OpenAI-compatible API key (leave empty to disable) |

## Deployment

1. Copy [docker-compose.yml](docker-compose.yml) to your server (e.g. `/opt/dockyboty`) and create `.env` from [.env.example](.env.example).
2. Configure Nginx with TLS and WebSocket proxying using [deploy/nginx.conf.example](deploy/nginx.conf.example).
3. Start the container:

```bash
docker compose pull && docker compose up -d
```

The GitHub Actions workflow in [.github/workflows/ci-deploy.yml](.github/workflows/ci-deploy.yml) runs tests, builds and pushes the image to GHCR on pushes to `main`, and optionally deploys via SSH when `DEPLOY_ENABLED=true`.
