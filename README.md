<p align="center">
  <a href="https://r4r1ty-tech.github.io/ponify-server/">
    <img src="docs/assets/banner.png" alt="Ponify — self-hosted сервер синхронизации манифеста и единый кроссплатформенный клиент; на сервере только метаданные, аудио локально" width="100%">
  </a>
</p>

<h1 align="center">Ponify Server</h1>

<p align="center">
  <b>Self-hosted музыкальная экосистема для Linux Desktop и Android · сервер синхронизации <code>ponify-syncd 0.4.0</code>, Ponify Connect и инструменты</b>
</p>

<p align="center">
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-1DB954?style=for-the-badge&labelColor=07140d"></a>
  <img alt="ponify-syncd" src="https://img.shields.io/badge/ponify--syncd-0.4.0-1DB954?style=for-the-badge&labelColor=07140d">
  <img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-1DB954?style=for-the-badge&labelColor=07140d&logo=go&logoColor=white">
  <img alt="Protocol v2" src="https://img.shields.io/badge/protocol-v2%20%C2%B7%20Connect%20%C2%B7%20Stats-1DB954?style=for-the-badge&labelColor=07140d">
  <img alt="SQLite" src="https://img.shields.io/badge/SQLite-pure%20Go-1DB954?style=for-the-badge&labelColor=07140d&logo=sqlite&logoColor=white">
</p>

<p align="center">
  <a href="https://r4r1ty-tech.github.io/ponify-server/"><b>Сайт проекта</b></a> ·
  <a href="#repos">Репозитории</a> ·
  <a href="#deploy">Развёртывание на VDS</a> ·
  <a href="#env">Переменные окружения</a> ·
  <a href="#connect-clients">Подключение клиентов</a> ·
  <a href="#api">API</a> ·
  <a href="docs/API.md">Документация API</a>
</p>

> **Ponify — self-hosted музыкальная платформа, в которой аудиофайлы остаются только на ваших устройствах.**
>
> Этот репозиторий (**`r4r1ty-tech/ponify-server`**) содержит сервер синхронизации **`ponify-syncd 0.4.0`** (Go 1.27 + pure-Go SQLite), исполнитель рецептов **`ponify-fetcher`** для Linux, Python-инструменты каталога, спецификацию протокола v2 и HTTP API, тест-векторы, E2E-скрипты и сайт GitHub Pages.
> Единый кроссплатформенный клиент для Linux Desktop и Android развивается в **[r4r1ty-tech/ponify-client](https://github.com/r4r1ty-tech/ponify-client)**.

---

## Что делает сервер `ponify-syncd 0.4.0`

Один статический бинарник без PostgreSQL, Redis и cgo:

- **Манифест и op-log v2 без аудио на VDS.** Сервер хранит только метаданные, append-only журнал операций (`add` / `update` / `delete` / `restore`) и материализованный снимок треков. Музыка и обложки никогда не загружаются на сервер.
- **Богатые метаданные v2.** Поддержка `album_completion` (контроль комплектности альбомов), `artwork_url`, `lyrics`, **`synced_lyrics` (LRC с таймкодами)** и `genres` для фильтрации и статистики.
- **Разрешение конфликтов HLC / LWW.** Победитель вычисляется отдельно по каждому полю по тройке `(ts, device_id, op_id)` с защитой от ухода часов в будущее (`MaxFutureSkew = 5m`).
- **Авторизация без ручной копии токенов.** Вход через **Telegram-бота**, **QR-пейринг** с уже подключённого устройства, управление и мгновенный отзыв устройств, а также классический Bearer-токен через CLI. В БД хранится только `sha256` токенов с constant-time проверкой.
- **Ponify Connect и пробуждение Android.** Управление и перенос воспроизведения между ПК и телефоном в реальном времени (SSE + REST с fallback на polling). Спящий Android пробуждается через **self-hosted `ntfy` + UnifiedPush** — без Google FCM и без передачи токенов в push-сообщении.
- **Offline-first статистика прослушиваний.** Опциональный, полностью отключаемый сбор событий (батчевый приём, сводка минут по трекам, артистам, альбомам и жанрам, полная очистка через `DELETE /v1/stats/events`).
- **Надёжная эксплуатация.** Rate limiting (`429 Retry-After`) по IP и устройству, лимит тела запроса (`1 MiB / 500 ops`, `413`), структурные JSON-логи без секретов, горячий `backup` через `VACUUM INTO` с `fsync` и атомарной публикацией (`0600`).
- **Исполнитель рецептов `ponify-fetcher`.** Companion-бинарник для Linux (`CGO_ENABLED=0`), который докачивает недостающие треки напрямую из источников (`http`, `youtube`, `soundcloud`, `torrent`, политика `soulseek`/manual), проверяет `sha256`/длительность/целостность (`ffprobe` / `flac -t`) и записывает теги, обложку и LRC.

<p align="center">
  <img src="docs/assets/architecture.png" alt="Схема Ponify: единый клиент для Linux и Android синхронизируется с ponify-syncd по HTTPS, а аудио получает напрямую из источников" width="100%">
</p>

---

<a id="repos"></a>

## Репозитории экосистемы

| Репозиторий | Роль | Стек · лицензия |
|---|---|---|
| **[r4r1ty-tech/ponify-server](https://github.com/r4r1ty-tech/ponify-server)** (этот) | Сервер **`ponify-syncd` 0.4.0**, фетчер **`ponify-fetcher`**, инструменты каталога, протокол v2, HTTP API, сайт и документация | Go 1.27 + SQLite · **MIT** |
| **[r4r1ty-tech/ponify-client](https://github.com/r4r1ty-tech/ponify-client)** | **Единый кроссплатформенный клиент Ponify (Linux Desktop + Android)** (`fun.r4r1ty.ponify`): общий адаптивный Compose Multiplatform Material 3 Expressive UI, KMP-ядро синка, 6 тем + `#000000` AMOLED + динамическая тема из обложки, Gem-Note, синхронные тексты, Ponify Connect, статистика, встроенный загрузчик на Android | Kotlin / Compose Multiplatform + Rust · **GPL-3.0-only** |

- **Сайт проекта:** https://r4r1ty-tech.github.io/ponify-server/
- **Релизы сервера:** https://github.com/r4r1ty-tech/ponify-server/releases
- **Релизы клиента (Linux RPM + Android APK):** https://github.com/r4r1ty-tech/ponify-client/releases

---

## Состав репозитория

| Путь | Назначение |
|---|---|
| [`server/`](server/README.md) | **`ponify-syncd` 0.4.0** — HTTP API, op-log v2, HLC/LWW-редьюсер, Telegram/QR/Bearer auth, Ponify Connect (SSE + `ntfy`/UnifiedPush), статистика, rate limiter, импорт каталога, `backup`, Docker / systemd / Caddy |
| [`fetcher/`](fetcher/README.md) | **`ponify-fetcher`** — исполнитель рецептов источников для Linux (`CGO_ENABLED=0`): qBittorrent, `yt-dlp`, HTTP (`Range`/416), `tagwriter`, проверка аудио |
| [`tools/`](tools/README.md) | Python-инструменты (stdlib): сборка каталога, манифеста, карты источников, `album_completion`, `artwork_url`, `lyrics`/`synced_lyrics`, `genres`, M3U |
| [`docs/`](docs/spec/README.md) | [docs/API.md](docs/API.md), [протокол v2](docs/protocol.md), тест-векторы [v1](docs/protocol-test-vectors.json) / [v2](docs/protocol-test-vectors-v2.json), [docs/CLIENTS.md](docs/CLIENTS.md), [M3E-DESIGN-PLAYBOOK.md](docs/M3E-DESIGN-PLAYBOOK.md), сайт GitHub Pages |
| [`scripts/`](scripts/e2e.sh) | Герметичный E2E `e2e.sh`, `linux-e2e.sh`, `android-test.sh` |
| [`catalog.jsonl`](catalog.jsonl), [`album-completion.jsonl`](album-completion.jsonl) | Пример каталога **1745 треков** и v2-данных комплектности **42 альбомов** (416 записей) |

---

<a id="deploy"></a>

## Развёртывание на VDS

Рекомендуемая схема: **rootless Docker Compose** с двумя сервисами (`ponify-syncd` + `ntfy`), публикацией портов только на `127.0.0.1` и **Caddy** в качестве reverse proxy с автоматическим TLS. Готовые файлы лежат в [`server/Dockerfile`](server/Dockerfile), [`server/docker-compose.yml`](server/docker-compose.yml) и [`server/deploy/`](server/deploy/).

### 1. Подготовка каталогов и запуск Docker Compose

```bash
# На VDS под непривилегированным пользователем deploy
install -d -m 750 ~/apps/ponify ~/apps/ponify/src
install -d -m 700 ~/backups/ponify

# Скопируйте server/ в ~/apps/ponify/src/ и server/docker-compose.yml в ~/apps/ponify/
cd ~/apps/ponify
cp src/deploy/syncd.env.example ./syncd.env
chmod 600 ./syncd.env
# Заполните нужные переменные (см. таблицу ниже) и подключите env_file: ./syncd.env
# либо пропишите переменные в секции environment файла docker-compose.yml

# При использовании ACL на ntfy скопируйте src/deploy/ntfy-server.yml.example -> ./ntfy-server.yml
# и раскомментируйте volume в docker-compose.yml

docker compose config --quiet
docker compose build
docker compose up -d
docker compose ps
```

Проверка локально на VDS:

```bash
curl -fsS http://127.0.0.1:18080/healthz
```

### 2. Reverse proxy (Caddy)

Готовый фрагмент — [`server/deploy/Caddyfile.player.snippet`](server/deploy/Caddyfile.player.snippet). Для SSE-потока Ponify Connect и `ntfy` обязательно отключите буферизацию (`flush_interval -1`):

```caddyfile
player.example.com {
    request_body {
        max_size 2MB
    }

    handle /v1/connect/stream {
        reverse_proxy 127.0.0.1:18080 {
            flush_interval -1
        }
    }

    handle {
        reverse_proxy 127.0.0.1:18080
    }

    header {
        -Server
        -Via
        -X-Powered-By
        defer
        Strict-Transport-Security "max-age=31536000; includeSubDomains"
        X-Content-Type-Options "nosniff"
        Referrer-Policy "no-referrer"
    }
}

ntfy.example.com {
    request_body {
        max_size 256KB
    }

    reverse_proxy 127.0.0.1:18081 {
        flush_interval -1
    }

    header {
        -Server
        -Via
        -X-Powered-By
        defer
        Strict-Transport-Security "max-age=31536000; includeSubDomains"
        X-Content-Type-Options "nosniff"
        Referrer-Policy "no-referrer"
    }
}
```

После проверки конфига:

```bash
caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
systemctl kill -s USR1 caddy   # graceful reload при admin off (или systemctl reload caddy)
```

> В rootless Docker соединение от Caddy приходит через gateway, а не с `127.0.0.1`. Проверьте фактический `client_ip` в `docker logs ponify-syncd --tail=20 | grep http_request` и при необходимости укажите точный адрес/подсеть в `PONIFY_TRUSTED_PROXIES`.

### 3. Импорт каталога и выдача токенов

```bash
cd ~/apps/ponify

# Импорт каталога (опционально, идемпотентно)
chmod 644 catalog.jsonl
docker compose run --rm --no-deps \
  -v "$PWD/catalog.jsonl:/import/catalog.jsonl:ro" \
  --entrypoint /opt/ponify/ponify-syncd \
  ponify-syncd import-catalog /import/catalog.jsonl --db /var/lib/ponify/manifest.db
rm -f catalog.jsonl

# Выдача токена первого устройства (-T обязателен, чтобы stderr не попал в файл)
umask 077
docker compose run --rm --no-deps -T \
  ponify-syncd /opt/ponify/ponify-syncd token add linux-laptop --db /var/lib/ponify/manifest.db \
  > token-linux-laptop.txt
chmod 600 token-linux-laptop.txt

# Просмотр и отзыв устройств при работающем сервере
docker exec ponify-syncd /opt/ponify/ponify-syncd token list --db /var/lib/ponify/manifest.db
docker exec ponify-syncd /opt/ponify/ponify-syncd token revoke <device_id> --db /var/lib/ponify/manifest.db
```

После переноса токена в клиент удалите временный файл `token-linux-laptop.txt`. Для последующих устройств удобнее пользоваться QR-пейрингом или Telegram-ботом.

### 4. Автоматические бэкапы и восстановление

Сервер создаёт консистентный снимок SQLite прямо во время работы через `VACUUM INTO` + `fsync` + атомарный `os.Link` с правами `0600`. В репозитории есть готовый скрипт [`server/deploy/ponify-backup.sh`](server/deploy/ponify-backup.sh) (ротация 14 дней, блокировка `flock`, сохранение вне каталога проекта в `~/backups/ponify/`) и user-systemd юниты:

```bash
# Разовый бэкап
/bin/bash ~/apps/ponify/src/deploy/ponify-backup.sh
ls -la ~/backups/ponify/

# Ежедневный systemd user-таймер (03:30 UTC + jitter)
mkdir -p ~/.config/systemd/user
cp ~/apps/ponify/src/deploy/ponify-backup.service ~/.config/systemd/user/
cp ~/apps/ponify/src/deploy/ponify-backup.timer ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now ponify-backup.timer
systemctl --user list-timers --all | grep ponify
```

Восстановление из бэкапа (на остановленном сервисе):

```bash
cd ~/apps/ponify
docker compose down
docker run --rm --user 0:0 --entrypoint sh \
  -v ponify-data:/var/lib/ponify \
  -v "$HOME/backups/ponify:/restore:ro" \
  ponify-syncd:local -c '
    set -eu
    src=/restore/ponify-manifest-YYYYMMDD-HHMMSS.db
    test -f "$src"
    rm -f /var/lib/ponify/manifest.db-wal /var/lib/ponify/manifest.db-shm
    cp "$src" /var/lib/ponify/manifest.db.restore
    chown 10001:10001 /var/lib/ponify/manifest.db.restore
    chmod 600 /var/lib/ponify/manifest.db.restore
    mv /var/lib/ponify/manifest.db.restore /var/lib/ponify/manifest.db
  '
docker compose up -d
```

---

<a id="env"></a>

## Переменные окружения

Флаги CLI всегда имеют приоритет над переменными окружения. Реальные секреты храните только в `syncd.env` с правами `0600` (не в Git).

| Переменная | Обязательность | По умолчанию | Назначение |
|---|---|---|---|
| `PONIFY_DB` | Опционально | `/var/lib/ponify/manifest.db` | Путь к SQLite-базе манифеста (создаётся с правами `0600`). В `docker-compose.yml` задана явно в `environment`. |
| `PONIFY_ADDR` | Опционально | `127.0.0.1:8787` | Адрес и порт прослушивания HTTP-сервера. В контейнере задаётся `0.0.0.0:8787`. |
| `PONIFY_AUTH_SECRET` | Рекомендуется для Auth | — | Секрет для защиты/подписи challenge'ей авторизации (Telegram и QR-пейринг). |
| `PONIFY_ALLOWED_TG_IDS` | Опционально | пусто (все) | Allowlist числовых Telegram `user_id` через запятую (например, `123456789,987654321`). При пустом значении вход разрешён всем, кто подтвердил в боте. |
| `PONIFY_TG_BOT_TOKEN` | Обязательна для Telegram auth | — | Токен Telegram-бота от `@BotFather`. Включает `auth_telegram` в `/healthz`. |
| `PONIFY_TG_BOT_USERNAME` | Обязательна для Telegram auth | — | Username Telegram-бота без символа `@` (используется для формирования deep-link `t.me/...`). |
| `PONIFY_TG_WEBHOOK_SECRET` | Рекомендуется для Telegram auth | — | Секрет для проверки заголовка `X-Telegram-Bot-Api-Secret-Token` на `POST /v1/auth/telegram/webhook`. |
| `PONIFY_TG_API_BASE_URL` | Опционально | Telegram API | Переопределение базового URL Telegram Bot API (для прокси или локального тестирования). |
| `PONIFY_NTFY_PUBLIC_URL` | Обязательна для UnifiedPush | — | Публичный URL сервера `ntfy`, который регистрирует Android-клиент в `PUT /v1/connect/push` (например, `https://ntfy.example.com`). |
| `PONIFY_NTFY_INTERNAL_URL` | Опционально | — | Внутренний URL `ntfy` внутри Docker-сети (например, `http://ntfy:80`). При совпадении префикса с публичным URL сервер переписывает запрос во внутреннюю сеть. |
| `PONIFY_NTFY_TOKEN` | Опционально | — | Bearer-токен для переписанных внутренних запросов от `ponify-syncd` к `ntfy`. |
| `PONIFY_TRUSTED_PROXIES` | Опционально | `127.0.0.1/32,::1/128` | Список доверенных IP/CIDR для чтения `X-Forwarded-For` (`none` — не доверять никому). Указывайте только адреса вашего reverse proxy. |
| `PONIFY_RATE_LIMIT_UNAUTH_PER_MIN` | Опционально | `60` | Лимит неавторизованных запросов в минуту на IP (`0` отключает). |
| `PONIFY_RATE_LIMIT_DEVICE_PER_MIN` | Опционально | `300` | Лимит авторизованных запросов в минуту на `device_id` (`0` отключает). |
| `PONIFY_RATE_LIMIT_BURST` | Опционально | — | Общий размер burst для обоих rate limiter'ов (перекрывает дефолты, если задан). |
| `PONIFY_RATE_LIMIT_UNAUTH_BURST` | Опционально | `20` | Размер burst для неавторизованных запросов. |
| `PONIFY_RATE_LIMIT_DEVICE_BURST` | Опционально | `60` | Размер burst для авторизованных запросов. |
| `NTFY_BEHIND_PROXY` | Для `ntfy` за прокси | `"true"` | Сообщает контейнеру `ntfy`, что он работает за Caddy/nginx и должен учитывать заголовки прокси. |
| `NTFY_BASE_URL` | Для `ntfy` | — | Публичный базовый URL `ntfy` (например, `https://ntfy.example.com`). При публикации под subpath в `ntfy v2.11.0` оставляйте пустой строкой `""`. |
| `NTFY_CACHE_FILE` | Для `ntfy` | `/var/cache/ntfy/cache.db` | Путь к SQLite-кэшу сообщений внутри контейнера `ntfy`. |

> Для bootstrap-токенов без интерактивного `token add` также доступна переменная `PONIFY_TOKENS` (путь к файлу `device_id=token` или строка через запятую).

---

<a id="connect-clients"></a>

## Как подключить клиентов

Скачайте единый клиент **[r4r1ty-tech/ponify-client](https://github.com/r4r1ty-tech/ponify-client)** (пакет RPM для Linux Desktop или APK для Android со страницы [релизов](https://github.com/r4r1ty-tech/ponify-client/releases)), укажите адрес вашего сервера (например, `https://player.example.com`) и выберите любой из трёх способов входа:

1. **Telegram-бот** (если заданы `PONIFY_TG_BOT_TOKEN` и `PONIFY_TG_BOT_USERNAME`): клиент вызывает `POST /v1/auth/telegram/start`, открывает deep-link в Telegram, после подтверждения в боте автоматически получает и сохраняет Bearer-токен в защищённое хранилище.
2. **QR-пейринг** (работает всегда): новое устройство вызывает `POST /v1/auth/pair/start` и показывает QR-код; уже подключённый телефон или ПК сканирует/подтверждает его через `POST /v1/auth/pair/approve`.
3. **Bearer-токен** (ручной режим): выпустите токен командой `ponify-syncd token add <device_id> --db ...` и вставьте его на экране подключения.

**Настройка UnifiedPush / `ntfy` для пробуждения Android:**

- Разверните сервис `ntfy` рядом с `ponify-syncd` (входит в `server/docker-compose.yml`).
- Установите на Android дистрибьютор UnifiedPush (например, приложение `ntfy`), указав ваш домен `ntfy`.
- В настройках Ponify включите пробуждение Connect — клиент сам зарегистрирует подписку через `PUT /v1/connect/push`. Токены и метаданные воспроизведения в push не передаются: телефон просыпается и забирает ожидающие команды с `GET /v1/connect/pending`.

---

<a id="api"></a>

## HTTP API (кратко)

Все ответы — `application/json; charset=utf-8` (кроме SSE-потока `text/event-stream`). Для защищённых `/v1/*` обязателен заголовок `Authorization: Bearer <token>`.

| Группа | Метод и путь | Назначение |
|---|---|---|
| Служебные | `GET /healthz`, `GET /v1/time` | Версия, `protocol: 2`, список `features`, `max_seq` и UTC-время для HLC |
| Синхронизация | `POST /v1/ops`, `GET /v1/ops?since=&limit=` | Атомарная отправка батча (≤500 оп / ≤1 MiB) и инкрементальная выгрузка op-log |
| Снимок | `GET /v1/snapshot?include_deleted=0\|1`, `GET /v1/tracks` | Материализованный снимок `{seq, tracks}` |
| Auth | `POST /v1/auth/telegram/start`, `POST /v1/auth/telegram/webhook` | Вход через Telegram-бота |
| Auth | `POST /v1/auth/pair/start`, `POST /v1/auth/pair/approve`, `POST /v1/auth/poll` | QR-пейринг нового устройства |
| Устройства | `GET /v1/auth/devices`, `POST /v1/auth/devices/{id}/revoke` | Список подключённых устройств и отзыв доступа |
| Ponify Connect | `GET /v1/connect/stream`, `GET /v1/connect/devices`, `POST /v1/connect/state`, `POST /v1/connect/command`, `POST /v1/connect/transfer`, `POST /v1/connect/event`, `GET /v1/connect/pending` | SSE-поток, устройства онлайн, состояние, команды, перенос воспроизведения и события (вкл. отсутствующий трек) |
| UnifiedPush | `PUT /v1/connect/push`, `DELETE /v1/connect/push` | Регистрация и удаление `ntfy` + UnifiedPush endpoint для Android |
| Статистика | `POST /v1/stats/events`, `GET /v1/stats/summary`, `DELETE /v1/stats/events` | Offline-first приём событий, сводка минут (треки/артисты/альбомы/жанры) и полная очистка |

Подробные схемы JSON, события SSE, коды ошибок и примеры запросов — в **[docs/API.md](docs/API.md)** и **[docs/protocol.md](docs/protocol.md)**.

---

## Локальный запуск для разработки

Требуются **Go 1.27+** и **Python 3.11+** (для инструментов каталога). Системный SQLite не нужен.

```bash
git clone https://github.com/r4r1ty-tech/ponify-server.git
cd ponify-server/server

go test -race ./...
go build -o /tmp/ponify-syncd ./cmd/ponify-syncd

DB=/tmp/ponify-manifest.db
/tmp/ponify-syncd import-catalog ../catalog.jsonl --db "$DB"
/tmp/ponify-syncd import-album-completion ../album-completion.jsonl --db "$DB"
TOKEN=$(/tmp/ponify-syncd token add linux-laptop --db "$DB")

/tmp/ponify-syncd serve --addr 127.0.0.1:8787 --db "$DB"
```

Сборка `ponify-fetcher` и запуск E2E:

```bash
cd ../fetcher && go test ./... && CGO_ENABLED=0 go build -o ~/bin/ponify-fetcher ./cmd/ponify-fetcher
cd .. && scripts/e2e.sh
```

---

## Документация

- **[docs/API.md](docs/API.md)** — полный контракт HTTP API `ponify-syncd 0.4.0`.
- **[docs/protocol.md](docs/protocol.md)** — спецификация протокола v2 и тест-векторы [v1](docs/protocol-test-vectors.json) / [v2](docs/protocol-test-vectors-v2.json).
- **[docs/CLIENTS.md](docs/CLIENTS.md)** — взаимодействие единого клиента [ponify-client](https://github.com/r4r1ty-tech/ponify-client) с сервером.
- **[ARCHITECTURE.md](ARCHITECTURE.md)** — общая архитектура экосистемы и потоки данных.
- **[docs/M3E-DESIGN-PLAYBOOK.md](docs/M3E-DESIGN-PLAYBOOK.md)** — дизайн-система Material 3 Expressive, темы, AMOLED и Gem-Note.
- **[server/README.md](server/README.md)**, **[fetcher/README.md](fetcher/README.md)**, **[tools/README.md](tools/README.md)** — руководства по компонентам.

---

## Лицензия и атрибуция

- **Этот репозиторий** (`ponify-server`: `ponify-syncd`, `ponify-fetcher`, инструменты, скрипты, документация и сайт) распространяется под лицензией **[MIT](LICENSE)**.
- **Клиентский репозиторий** **[r4r1ty-tech/ponify-client](https://github.com/r4r1ty-tech/ponify-client)** (Linux Desktop + Android) распространяется под лицензией **GPL-3.0-only** с сохранением файлов `LICENSE`, `NOTICE` и `THIRD-PARTY-NOTICES`.

<p align="center">
  <sub><a href="https://r4r1ty-tech.github.io/ponify-server/">Сайт проекта</a> · <a href="https://github.com/r4r1ty-tech/ponify-client">ponify-client</a> · <a href="docs/API.md">API</a> · <a href="docs/protocol.md">Протокол</a> · <a href="LICENSE">MIT</a></sub>
</p>
