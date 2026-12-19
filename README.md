# DockyBoty

Telegram Bot и Telegram Mini App для мониторинга Linux VPS и управления Docker-контейнерами.

Собирается в один статический Go-бинарник (`CGO_ENABLED=0`) со встроенным фронтендом (`embed.FS`), работает без внешней БД и рассчитан на слабые VPS (ориентир: ~15-25 MB RAM в рантайме, Docker-образ ~8 MB).

## Что внутри

- **Метрики хоста**: CPU, RAM, Swap, Load Average, Disk и сеть RX/TX из `/proc` и `statfs`. Стримятся по WebSocket (`/ws/metrics`), история (live + 24h) хранится в памяти в кольцевом буфере.
- **Docker**: прямой HTTP-клиент к `/var/run/docker.sock` без тяжёлых SDK. Список контейнеров, inspect, stats, start/stop/restart, `df`, очистка неиспользуемых образов (`prune images`) и live-tail логов (`/ws/logs/{id}`).
- **Алерты**: падения и OOM контейнеров через Docker Events, пороги RAM/Disk с гистерезисом, проверка сроков SSL-сертификатов, cooldown от спама.
- **Безопасность**: бот отвечает только пользователю с `ADMIN_ID`; REST API проверяет HMAC-SHA256 подпись `Telegram.WebApp.initData`, WebSocket использует одноразовые тикеты (`POST /api/ws-token`) и проверку `Origin`.
- **Опциональный AI-анализ** (если задан `AI_API_KEY`): разбор логов контейнера (`/analyze <name>` и кнопка в UI) и read-only ассистент (`/ask <вопрос>`).

## Локальный запуск

Для разработки без Docker и Telegram:

```bash
DEV_AUTH_BYPASS=true MOCK_DOCKER=true go run ./cmd/dockyboty
```

Интерфейс откроется на `http://localhost:8080`.

## Основные переменные окружения

Полный список в [.env.example](.env.example).

| Переменная | Обязательна | По умолчанию | Описание |
| --- | --- | --- | --- |
| `TELEGRAM_BOT_TOKEN` | да (в проде) | - | Токен бота от BotFather |
| `ADMIN_ID` | да (в проде) | - | Telegram user ID администратора |
| `WEBAPP_URL` | да (в проде) | - | HTTPS URL, на котором открыт Mini App |
| `LISTEN_ADDR` | нет | `:8080` | Адрес HTTP-сервера |
| `DEV_AUTH_BYPASS` | нет | `false` | Отключает проверку auth (только локально) |
| `MOCK_DOCKER` | нет | `false` | Мок-клиент Docker для локальной разработки |
| `ALERT_RAM_THRESHOLD` | нет | `90` | Порог алерта по RAM (%) |
| `ALERT_DISK_THRESHOLD` | нет | `85` | Порог алерта по диску (%) |
| `ALERT_COOLDOWN` | нет | `15m` | Минимальный интервал повтора алерта |
| `SSL_DOMAINS` | нет | - | Список доменов через запятую для проверки TLS |
| `AI_API_KEY` | нет | - | Ключ OpenAI-совместимого API (пусто = выключено) |

## Деплой

1. Скопировать [docker-compose.yml](docker-compose.yml) на сервер (например, в `/opt/dockyboty`) и создать `.env` по шаблону [.env.example](.env.example).
2. Настроить Nginx с TLS по примеру [deploy/nginx.conf.example](deploy/nginx.conf.example).
3. Запустить:

```bash
docker compose pull && docker compose up -d
```

CI/CD настроен в [.github/workflows/ci-deploy.yml](.github/workflows/ci-deploy.yml): на push в `main` прогоняются `go test -race ./...`, сборка образа в GHCR и (при `DEPLOY_ENABLED=true` и настроенных SSH-секретах) обновление контейнера на сервере.
