# DockyBoty

Ультралёгкий карманный Telegram Ops-пульт (Telegram Bot + Telegram Mini App) для мониторинга и управления VPS и Docker-контейнерами.

Спроектирован для работы на слабых серверах вроде **Azure B1s (1 GB RAM, 2 vCPU)** с потреблением памяти **~15–25 MB RAM**.

## Возможности
- **Telegram-бот** с жёстким whitelist по `ADMIN_ID` для быстрых команд и открытия Mini App.
- **Telegram Mini App** с 4 вкладками: `Сервер` · `Контейнеры` · `Логи` · `Алерты`.
- **Live-метрики хоста**: CPU, RAM, Load Average, Disk, сеть и графики в реальном времени по WebSocket.
- **Управление Docker**: просмотр статуса, `start` / `stop` / `restart`, live-tail логов контейнеров.
- **Проактивные алерты**: уведомления в Telegram при падении контейнеров, заполнении диска/RAM и скором истечении SSL-сертификатов.

## Стек
- **Backend**: Go (один статический бинарник, чтение `/proc`, прямой HTTP-клиент к `/var/run/docker.sock`, встроенный фронтенд через `embed.FS`).
- **Frontend**: Vanilla HTML / CSS / ES Modules, Canvas-графики, адаптация под Telegram WebApp (темы, haptic, bottom-sheets, свайпы).
- **Deploy**: Docker Compose за Nginx TLS.

## Статус
Проект в начальной стадии разработки (`v0.1.0` — MVP).
