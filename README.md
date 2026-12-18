# DockyBoty

Ультралёгкий карманный Telegram Ops-пульт (Telegram Bot + Telegram Mini App) для мониторинга и управления VPS и Docker-контейнерами.

Спроектирован для слабых серверов вроде **Azure B1s (1 GB RAM, 2 vCPU)** с потреблением памяти **~15–25 MB RAM** и итоговым Docker-образом **~8 MB**.

## Возможности
- **Telegram-бот** с жёстким whitelist по `ADMIN_ID` (`/start` с кнопкой Mini App, `/status` с краткой сводкой, `/analyze <container>` и `/ask <вопрос>` при включённом AI).
- **Telegram Mini App** (4 вкладки: `Сервер` · `Контейнеры` · `Логи` · `Алерты`): 2-фазные свайпы, bottom-sheets, haptic, светлая/тёмная тема, Canvas-графики.
- **Интерактивная топология Docker**: переключатель `Список | Схема` во вкладке `Контейнеры` — SVG-карта `Порты хоста → Контейнеры → Docker-сети` с живыми статусами, RAM/CPU, подсветкой связей по тапу и переходом в детали контейнера.
- **Live-метрики хоста**: CPU, RAM, Swap, Load Average, Disk, сеть RX/TX по WebSocket (`/ws/metrics`) с кольцевым буфером истории (live + 24h).
- **Управление Docker**: прямой HTTP-клиент к `/var/run/docker.sock` (`list`, `inspect`, `stats`, `start/stop/restart`, `df`, `prune images`, live-tail логов по `/ws/logs/{id}`).
- **Проактивные алерты и AI Ops-агент**: падение/OOM контейнеров (Docker Events), пороги RAM/Disk, срок действия SSL-сертификатов, cooldown от спама, опциональный AI-разбор логов и read-only Ops-ассистент.

## Локальный запуск (без Docker и Telegram)
```bash
DEV_AUTH_BYPASS=true MOCK_DOCKER=true go run ./cmd/dockyboty
```
Открой `http://localhost:8080` в браузере.

## Деплой на VPS (Azure B1s)
1. На сервере создай директорию (например `/opt/dockyboty`), скопируй туда `docker-compose.yml` и создай `.env` на основе `.env.example` (обязательно укажи `TELEGRAM_BOT_TOKEN`, `ADMIN_ID`, `WEBAPP_URL`, `DEV_AUTH_BYPASS=false`).
2. Настрой Nginx TLS по примеру [deploy/nginx.conf.example](deploy/nginx.conf.example) (важно: проксирование `/ws/` с `Upgrade`/`Connection` и `proxy_read_timeout 3600s`).
3. Запусти контейнер:
   ```bash
   docker compose pull && docker compose up -d
   ```

## Автодеплой (GitHub Actions → GHCR → SSH)
Workflow [.github/workflows/ci-deploy.yml](.github/workflows/ci-deploy.yml) на каждый push в `main`:
1. Прогоняет `go test -race ./...` и проверяет статическую сборку.
2. Собирает образ в GitHub Actions (не нагружая B1s!) и пушит в `ghcr.io/<owner>/dockyboty:latest`.
3. Если в репозитории добавлена переменная `DEPLOY_ENABLED=true` и секреты `SSH_HOST`, `SSH_USER`, `SSH_KEY` (опционально `SSH_PORT`, `DEPLOY_PATH`), автоматически обновляет контейнер на сервере.
