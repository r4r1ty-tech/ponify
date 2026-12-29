# Spotik

**Spotik** — замена Spotify для связки «ноутбук Fedora + Google Pixel»: аудио лежит локально на устройствах, а на VDS хранится только манифест медиатеки и журнал операций. Изменения синхронизируются между устройствами, недостающие треки каждое устройство докачивает из источников по рецептам.

## Состав репозитория

| Путь | Что внутри |
|---|---|
| `server/` | `spotik-syncd` — Go 1.27 + SQLite: op-log, снимки, `include_deleted=1`, протокол v1/v2 (`album_completion`), Bearer-токены, rate limiting, Docker/systemd-деплой и бэкап |
| `fetcher/` | `spotik-fetcher` — Go-исполнитель рецептов (`torrent`, `youtube`, `soundcloud`, `soulseek`, `http`), проверка аудио, state и systemd-юниты |
| `tools/` | Python-инструменты: сборка каталога и манифеста, `m3u`, `album_completion`, проверка аудио; тесты `pytest` |
| `docs/` | протокол и тест-векторы, ADR-0002/0003/0004, планы интеграции Android/Linux, сборник ТЗ `docs/spec/` |
| `scripts/` | bootstrap окружения, герметичный E2E (`e2e.sh`), Android-тесты и Linux-E2E |
| `catalog.jsonl`, `album-completion.jsonl` | каталог из 1745 треков и данные v2 `album_completion` |
| `sources/`, `sources.jsonl` | карта источников (канон — `sources/sources.jsonl` и идентичный корневой `sources.jsonl`), `coverage.json`, скрипты пересборки и сырые входные данные `sources/work/` |
| `ARCHITECTURE.md`, `RESEARCH.md`, `SOURCES.md`, `TORRENTS.md` | архитектура, исследование, карта источников и торрент-пайплайн |

Клиентские приложения ведутся в отдельных репозиториях:

- [r4r1ty-tech/r4r1ty-player](https://github.com/r4r1ty-tech/r4r1ty-player) — Android-форк PixelPlayer (`fun.r4r1ty.player`).
- [r4r1ty-tech/spotik-linux](https://github.com/r4r1ty-tech/spotik-linux) — Linux-форк Rustify (`fun.r4r1ty.spotik`).

Каталоги `app/` и `app-linux/` в этом репозитории не отслеживаются.

## Быстрый старт

Сервер локально:

```bash
cd server
go test ./...
go build -o /tmp/spotik-syncd ./cmd/spotik-syncd
DB=/tmp/spotik-manifest.db
/tmp/spotik-syncd import-catalog ../catalog.jsonl --db "$DB"
/tmp/spotik-syncd import-album-completion ../album-completion.jsonl --db "$DB"
TOKEN=$(/tmp/spotik-syncd token add linux-laptop --db "$DB")
/tmp/spotik-syncd serve --addr 127.0.0.1:8787 --db "$DB"
curl -s http://127.0.0.1:8787/healthz
```

Инструменты, фетчер и E2E:

```bash
tools/.venv/bin/python -m pytest tools/tests -q
(cd fetcher && go test ./... && go build -o ~/bin/spotik-fetcher ./cmd/spotik-fetcher)
scripts/e2e.sh
```

Подробности — в [docs/spec/README.md](docs/spec/README.md) (статусы, быстрый старт, карта репозитория), [ARCHITECTURE.md](ARCHITECTURE.md) и [docs/protocol.md](docs/protocol.md).

## Статус

Активная разработка (2026-12-30). Сервер `spotik-syncd` 0.2.0 и протокол v2 приняты; E2E-контур и форки P0 (Android и Linux) приняты. Android P1–P4 на финальной приёмке, P5–P6 и Linux L2 в работе; деплой сервера и живые интеграции ещё открыты. Актуальные статусы и открытые вопросы — в [docs/spec/09-ROADMAP-AND-TASKS.md](docs/spec/09-ROADMAP-AND-TASKS.md) и [docs/spec/10-OPEN-QUESTIONS.md](docs/spec/10-OPEN-QUESTIONS.md).

## Лицензии и атрибуция

Форки сохраняют лицензии и уведомления апстримов:

- **r4r1ty.player** — форк [PixelPlayer](https://github.com/PixelPlayerHQ/PixelPlayer), лицензия **GPL-3.0-or-later**; `LICENSE` и `NOTICE` сохранены в репозитории форка.
- **Spotik Linux** — форк [Rustify](https://github.com/PabloSoage/Rustify), лицензия **GPL-3.0-only**; `LICENSE`, `NOTICE` и `THIRD-PARTY-NOTICES` сохранены в репозитории форка.
