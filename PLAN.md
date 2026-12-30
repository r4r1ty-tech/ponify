# Ponify (main) — план и текущее состояние

> Дата среза: **2026-12-30** (после ребрендинга Ponify, Android P0–P7 ACCEPT, Linux L2/L3/HiDPI + ребрендинг ACCEPT, UI Linux 1:1 PixelPlayer (L4) ACCEPT, E2E-тестеры 6/6 PASS). Репозиторий: `r4r1ty-tech/ponify` (локально `/home/alex/dev/spotik`).
> Бренд продукта — **Ponify** (ранее Spotik; ребрендинг выполнен; документация синхронизирована; сайт `README.md`/`docs/index.html`/`docs/assets/*` оформляет дизайн-агент).
> Связанные планы: `app/PLAN.md` (Android), `app-linux/PLAN.md` (Linux).

## 1. Что это за проект и его место

**Ponify** — self-hosted замена Spotify для связки «ноутбук Fedora/niri + Google Pixel» с единой медиатекой:

- на VDS (`glebprod`) — только **манифест и журнал операций** (`ponify-syncd`, Go + SQLite), **без аудио**;
- аудио (FLAC/Opus/MP3) лежит локально на устройствах: `~/Music/Ponify` (Linux), `Music/Ponify` (Android);
- изменение на одном устройстве (add/update/delete/restore) уезжает в манифест, второе устройство подтягивает изменения и **само докачивает недостающие треки** из источников по рецептам `source`/`alt_sources`;
- клиенты: Android-плеер **Ponify** (форк PixelPlayer, `r4r1ty-tech/ponify-player`) и Linux-плеер **Ponify** (форк Rustify, `r4r1ty-tech/ponify-linux`), сайт `https://r4r1ty-tech.github.io/ponify/`.

В этом репозитории лежат: сервер, фетчер, Python-инструменты, протокол, сборник ТЗ, каталог/источники, E2E-скрипты, бустрып-скрипты, а также рабочие каталоги форков `app/` и `app-linux/` (отдельные git-репозитории).

**Внутренние имена — не бренд.** `spotik-core`, классы `Spotik*` в коде, таблицы `spotik_*`, `data/spotik`, префиксы Kotlin-пакетов `com.varuna.rustify.*`, `com.pixel.player`, флаг `--ponify-sync` (ранее `--spotik-sync`) — внутренняя реализация; в UI/документах пользователя — только **Ponify**.

## 2. Архитектура и расположение

```
ponify/ (корень репо)
├── server/                 # ponify-syncd 0.2.0 (Go 1.27 + modernc.org/sqlite)
│   ├── cmd/ponify-syncd/   # CLI: serve, token add|list|revoke, import-catalog, import-album-completion, backup, --version
│   ├── internal/api/       # HTTP API, Bearer-auth, rate limiter, 413 bounded drain
│   ├── internal/protocol/  # типы, валидатор, HLC/LWW-редьюсер, album_completion (v2), импорт каталога
│   ├── internal/store/     # SQLite: ops, devices, meta; снимок кэшируется по max_seq
│   ├── deploy/             # ponify-syncd.service, Caddyfile.player.snippet, ponify-backup.{sh,service,timer}, syncd.env.example
│   └── Dockerfile, docker-compose.yml
├── fetcher/                # ponify-fetcher (Go 1.27, только stdlib, CGO_ENABLED=0)
│   ├── cmd/ponify-fetcher/
│   ├── internal/{engine,executors,verify,importer,state,qbit,sanitize,manifest,model}/
│   └── deploy/             # config.example.json, ponify-fetcher.{service,timer}
├── tools/                  # Python 3.11+ stdlib: build_catalog.py, build_manifest.py (--sources), build_album_completion.py, m3u.py, verify_audio.py, tests/
├── scripts/                # bootstrap-dev.sh, android-test.sh, e2e.sh, e2e_client.py, e2e_probe.py, e2e_fixtures.py, linux-e2e.sh
├── docs/                   # API.md, CLIENTS.md, protocol.md, protocol-test-vectors(-v2).json, ADR-0002/0003/0004, планы интеграции, spec/ (01–10 + CHANGELOG); app-linux/docs/PIXELPLAYER-UI-SPEC.md, index.html, assets/
├── sources/                # sources.jsonl, coverage.json, scripts/, work/
├── catalog.jsonl           # 1745 треков; album-completion.jsonl — v2 (42 альбома / 416 записей)
├── ARCHITECTURE.md, RESEARCH.md, SOURCES.md, TORRENTS.md, README.md, LICENSE (MIT)
├── app/                    # Android-форк PixelPlayer (см. app/PLAN.md)
└── app-linux/              # Linux-форк Rustify (см. app-linux/PLAN.md)
```

**Сервисы, порты, данные сервера:**
- контейнер `ponify-syncd` (`ponify-syncd:local`, `name: ponify`, образ `/opt/ponify/ponify-syncd`, user `10001:10001`, `read_only`, `cap_drop: ALL`, лимиты 0.5 CPU / 160M / 64 pids);
- публикация только `127.0.0.1:18080:8787`; `18087` — только restore-test, `18088` — резерв (O4 resolved);
- volume `ponify-data` → `/var/lib/ponify`; БД `/var/lib/ponify/manifest.db` (env `PONIFY_DB`, `PONIFY_ADDR`, `PONIFY_TOKENS`, `PONIFY_RATE_LIMIT_*`, `PONIFY_TRUSTED_PROXIES`);
- Caddy на хосте: `player.r4r1ty.fun` → `127.0.0.1:18080`, `request_body max_size 2MB`, HSTS, скрытие `Server/Via/X-Powered-By`, access-лог без credentials;
- бэкапы: `/home/deploy/backups/ponify/ponify-manifest-YYYYMMDD-HHMMSS.db`, ежедневно 03:30 UTC, ротация 14 дней (`-mtime +13`), юниты `ponify-backup.service`/`ponify-backup.timer`; альтернатива — `ponify-syncd.service` на `moyavds`.

**API и протокол** (`docs/protocol.md` — источник истины, тест-векторы `docs/protocol-test-vectors.json` v1 8 кейсов и `docs/protocol-test-vectors-v2.json` v2 11 кейсов):
- `GET /healthz` (`{status, version, max_seq, protocol: 2, features: ["album_completion"]}`), `GET /v1/time` — без авторизации;
- `POST /v1/ops` (Bearer; ≤500 оп / ≤1 MiB; `accepted/duplicates/max_seq`), `GET /v1/ops?since=<seq>&limit=500`, `GET /v1/snapshot?include_deleted=0|1`, `GET /v1/tracks`;
- HLC `ts` 24 символа UTC-мс, `MaxFutureSkew = 5m`, победитель по полю — max `(ts, device_id, op_id)`, `op_id` идемпотентен;
- лимиты: неавторизованный bucket 60 req/min burst 20 на IP, авторизованный 300 req/min burst 60 на `device_id`, `429 rate_limited` + `Retry-After` (429 раньше 401/403); XFF только от trusted proxies;
- ошибки: `400 invalid_json|bad_request|empty_batch|too_many_ops|invalid_op|invalid_query`, `401 unauthorized`, `403 token_revoked|device_mismatch`, `404`, `405`, `413 payload_too_large`, `429`, `500`;
- импорт: `import-catalog` (строго v1) и `import-album-completion` (v2: `album_completion`, расширенные поля, `trk_<ulid>` 26 Crockford, детерминированный `op_id="album-completion:<track_id>:<sha16>"`).

**Фетчер** (`fetcher/README.md`): `ponify-fetcher sync --snapshot|--server --token --library ~/Music/Ponify --incoming ~/Downloads/ponify/incoming --state ~/.local/state/ponify-fetcher/state.json`, `status`, `--dry-run`, `--only`, `--watch`, `--retry-manual`; конфиг `~/.config/ponify/fetcher.json`; env `PONIFY_*`; рецепты `torrent` (qBittorrent Web API), `youtube`/`soundcloud` (yt-dlp, `youtube.proxy`/`PONIFY_YOUTUBE_PROXY`), `soulseek` (slskd/manual), `http` (Range/416); verify `ffprobe`/`flac -t`/полный декод/длительность ±3000 мс/`sha256`; `flock` на state.

**Данные:** `catalog.jsonl` — 1745 треков (168 алиасов у 151 трека, 1913 строк CSV, 70 групп дублей ISRC); `album-completion.jsonl` — 42 альбома (292 update + 124 add = 416, 8 аномалий Deezer, 444 сингла исключены); `sources/` — `source` youtube 1484 / torrent 113 / без source 148, `alt_sources` 1919.

**Связь компонентов:** сервер — истина по метаданным; клиенты (Android `app/`, Linux `app-linux/`) ходят по HTTPS+Bearer к `ponify-syncd`; Linux-клиент дополнительно вызывает внешний `ponify-fetcher`; Android качает сам внутри APK. Детали — `ARCHITECTURE.md`, `docs/API.md`, `docs/CLIENTS.md`, `docs/protocol.md`, `docs/spec/README.md`, `server/README.md`, `fetcher/README.md`, `tools/README.md`, `docs/spec/03-DATA-AND-SYNC.md`, `docs/spec/04-SERVER-AND-DEPLOY.md`.

## 3. Что уже сделано (статусы)

| Работа | Статус | Дата / артефакты |
|---|---|---|
| T2 — `ponify-syncd` 0.2.0 (Go+SQLite, API, CLI, токены) | **ACCEPT**; ребрендинг Ponify — **ACCEPT WITH FIXES** (low: пути README исправлены) | `server/`, `server/README.md`, `docs/API.md` |
| T2-rate (T2R6) — rate limiting, 429/`Retry-After`, XFF | **ACCEPT** | `server/internal/api/ratelimit.go` |
| T12 / T12-fix / T12R3 — Docker, compose, Caddy-snippet, бэкапы | **ACCEPT** | `server/Dockerfile`, `server/docker-compose.yml`, `server/deploy/*` |
| T2 v2 / O20 — `album_completion`, `protocol: 2`, `import-album-completion` | **ACCEPT** | `docs/protocol.md` §10, `docs/protocol-test-vectors-v2.json` |
| Фикс 413 — bounded drain (`4*MaxBodyBytes`, deadline 1s, `Connection: close`) | **ACCEPT** | `artifacts/server-413-20261230-002927/` |
| T4 / O21 — `ponify-fetcher`: qBittorrent-очередь, yt-dlp/`youtube.proxy`, `soundcloud`, lossless, state | **код ACCEPT**; живой E2E/O2/O3 — open | `fetcher/`, `fetcher/README.md`, `artifacts/fetcher-o21-20261229-233341/`, `...-fix-20261229-234704/` |
| T3 / tools `--sources` (`build_manifest.py`, allowlist, секрет-фильтр, 96 pytest) | **ACCEPT** | `tools/`, `artifacts/tools-sources-20261230-000219/`, `...-fix-20261230-001158/` |
| E2E сервер + 2 клиента (`scripts/e2e.sh`, PASS=51/FAIL=0, ~40 с); Linux L3 E2E (`scripts/linux-e2e.sh`, PASS=36/FAIL=0); **E2E-тестеры 6/6 PASS** (логин/авторизация, сервер/протокол, масштаб, добавление треков, прослушивание/плеер, стиль/UI) | **ACCEPT** | `artifacts/e2e-20261230-003347-437418/`, после ребрендинга — `artifacts/e2e-20261230-040200-842999/`, `artifacts/linux-l3-e2e-20261230-034330/report.md`, `artifacts/e2e-tester-*/` |
| T1/T1R2 bootstrap, T5 docs, T6 аудит VDS, T7/T7R2 источники, T8 пилот-10 | **ACCEPT** | `artifacts/bootstrap-report.md`, `artifacts/vds-audit.md`, `artifacts/pilot-10/` |
| T9/T10/T11/T13 доки и решения | **ACCEPT** (T13R2 ACCEPT WITH FIXES, правки внесены) | `docs/ADR-0003-pixelplayer.md`, `docs/ADR-0004-linux-player.md`, `docs/spec/CHANGELOG.md` |
| Spike T11R (Rustify, технический Go) | **ACCEPT** | `artifacts/linux-spike-20261229-232441/report.md` |
| Linux P0 (ребрендинг/отключение апстрима) | **ACCEPT** | `artifacts/linux-p0-20261230-002642/report.md` |
| Linux L2 (M3E-тема, Roboto Flex, Material Symbols, OKLCH-палитра, миграция цветов) | **ACCEPT** | `artifacts/linux-l2-theme-20261230-011405/report.md` |
| Linux L3 (prod `spotik-core`, SQLite, сканер, trash/restore, M3U, CLI, systemd, live E2E PASS=36/0) | **ACCEPT** | `artifacts/linux-l3-core-20261230-014942/report.md`, `artifacts/linux-l3-final-20261230-034214/report.md`, `artifacts/linux-l3-e2e-20261230-034330/report.md` |
| Linux HiDPI niri (`PONIFY_UI_SCALE` → niri IPC → AWT → `GDK_SCALE`, пересчёт окна/FloatingPlayer) | **ACCEPT** | `artifacts/linux-hidpi-l3fix-20261230-024342/report.md` |
| Linux UI 1:1 PixelPlayer (L4: тема/токены/формы, PonifyShell, CommandPalette, «Любимые»/«Альбомы»/«Синхронизация», DesktopPonifyBridge) | **ACCEPT** (ревьюер; после фиксов 9 локалей/195 ключей, скриншоты 1472×868, 43 теста PASS: SpotikThemeTest 12, SpotikP0ContractTest 9, SpotikUiLogicTest 7, SpotikBridgeTest 7, LanguagesTest 2, StringsTest 7; фиксы rail 232 dp `f7bdd29f` и Shuffle/Repeat `c245f09a`; остаточные gate до прода — HCT, Secret Service, 7 локалей EN-fallback, 5 legacy-подэкранов настроек, golden, subset шрифтов, §13 Go) | `artifacts/linux-pixel-ui-20261230-042448/`, `artifacts/linux-ui-fix-20261230-044456/`, `artifacts/linux-ui-fix2-20261230-051852/`, `artifacts/linux-ui-fix3-20261230-053006/`, `artifacts/linux-playback-fix-20261230-055409/`, `artifacts/e2e-tester-playback-recheck-20261230-060507/`, `app-linux/docs/PIXELPLAYER-UI-SPEC.md` |
| Android P0–P7 (бренд/пакет, синк, сканер, UI, HTTP-докачка) | **ACCEPT**; Android-ребрендинг Ponify — **ACCEPT**; P8/P9 не начаты | `artifacts/android-p0-20261229-232846/summary.txt`, `artifacts/android-p7-rfix-20261230-034307/summary.txt`, `app/PLAN.md` §3 |
| Ребрендинг сервера/фетчера/tools/scripts/docs Spotik→Ponify | **выполнен и проверен**; сервер — **ACCEPT WITH FIXES** (пути README исправлены), фетчер/tools/scripts — приняты в составе O21/`--sources`/E2E | `artifacts/rebrand-server-20261230-040032/{server-tests,fetcher-tests,tools-pytest,e2e}.log`; `docs/API.md`, `docs/CLIENTS.md` |
| Ребрендинг app и app-linux | **ACCEPT** (Android-ребрендинг — ACCEPT; ребрендинг Linux — ACCEPT WITH FIXES, low-фиксы внесены) | `artifacts/linux-rebrand-20261230-040200/`, `artifacts/linux-ui-fix-20261230-044456/` |

## 4. Что делаем сейчас / в работе

- **Android P8 — следующий этап** (YouTube/torrent/Soulseek-исполнители; P0–P7 + ребрендинг уже ACCEPT; P9 — опционально).
- **Linux UI 1:1 PixelPlayer (L4) — ACCEPT** ревьюером (после фиксов: desktop-only PonifyShell, рабочая CommandPalette, оживлённые контролы, 9 локалей/195 ключей строк, полные скриншоты 1472×868, тесты 43 PASS; дополнительно приняты фиксы rail 232 dp `f7bdd29f` и Shuffle/Repeat `c245f09a`, живой E2E повторно PASS). Остаточные gate до прода (не блокируют ACCEPT) — HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей — english fallback, 5 подэкранов настроек открывают legacy SettingsScreen, golden-тесты, subset шрифтов, формальный §13-чеклист Go.
- **Сайт и маскот**: `docs/index.html`/`docs/assets/*` и корневой `README.md` оформляет дизайн-агент (нам не трогать); маскот в файлах репозитория не подтверждён.
- **Техдолг Linux:** fetcher bridge (O16), Opus conformance/libopus-fallback/WebM, `duration_ms` для Opus → crossfade/BPM, Seek O(n), установка RPM/systemd и smoke из пакета, формальный §13-чеклист Go.
- **Документация:** `docs/protocol.md`, `docs/spec/*`, `ARCHITECTURE.md`, ADR/integration-доки синхронизированы с Ponify; `docs/API.md`, `docs/CLIENTS.md`, `PLAN.md` (root/`app/`/`app-linux/`) актуальны. Правило: статусы не завышать — `pending` ≠ `accepted`, ACCEPT фиксируется ревьюером.

## 5. Что осталось / следующая цель

**До MVP (main):**
1. **O9 — деплой на `glebprod`**: окно/согласие Алексея, перепроверка AAAA (O5), runbook `docs/spec/04-SERVER-AND-DEPLOY.md`, импорт `catalog.jsonl` (1745) и `album-completion.jsonl` (42/416), Caddy `player.r4r1ty.fun`, бэкап-таймер. Код/файлы/ребрендинг сервера приняты, деплой не выполнялся.
2. **O1–O3**: место на Pixel (O1), seeding-политика (O2, дефолт off), доступы RuTracker/LosslessClub/NNM (O3; `~/.config/<...>/accounts.env` 0600 + cookies 0600).
3. **O5** — AAAA `player.r4r1ty.fun` пусто, перепроверить перед Caddy; **O11** — Flatpak (опционально); **O17** — публичный `/healthz`; **O16** — формат интеграции Linux-ядра с фетчером; **O19 resolved** (`~/.config/ponify/fetcher.json`).
4. **Живые загрузки**: живой E2E фетчера с реальными аккаунтами/торрент-API, массовое сидирование (только по команде Алексея).
5. **Android P8**: YouTube (NewPipeExtractor/InnerTubeX + `OggMuxer`), торренты (libtorrent4j), Soulseek (`needs_manual`); P9 — опционально; device-smoke MediaStore/SAF/populated и реальные androidTest.
6. **Linux UI 1:1 PixelPlayer (L4) — ACCEPT; дальше прод-гейты**: HCT-палитра, Secret Service keyring, перевод 7 локалей, перенос 5 legacy-подэкранов настроек, golden-тесты, subset шрифтов, затем fetcher bridge (O16), Opus/WebM/`duration_ms`, установка RPM/systemd, формальный §13-чеклист Go. **Сайт/README** (`README.md`, `docs/index.html`, `docs/assets/*`) — зона дизайн-агента.

## 6. Как запускать / тестировать

```bash
# сервер: тесты и локальный запуск (env/пути — уже Ponify)
cd server && gofmt -l . && go vet ./... && go build ./... && go test ./... && go test -race ./...
go build -o /tmp/ponify-syncd ./cmd/ponify-syncd
DB=/tmp/ponify-manifest.db
/tmp/ponify-syncd import-catalog ../catalog.jsonl --db "$DB"
/tmp/ponify-syncd import-album-completion ../album-completion.jsonl --db "$DB"
TOKEN=$(/tmp/ponify-syncd token add linux-laptop --db "$DB")   # токен не логировать
/tmp/ponify-syncd serve --addr 127.0.0.1:8787 --db "$DB"
curl -s http://127.0.0.1:8787/healthz   # version 0.2.0, protocol 2, features ["album_completion"]

# фетчер
cd fetcher && go test ./... && go vet ./... && go build -o ~/bin/ponify-fetcher ./cmd/ponify-fetcher

# инструменты (96 pytest)
tools/.venv/bin/python -m pytest tools/tests -q

# герметичный E2E (сервер + 2 клиента, ~40 с, PASS=51/FAIL=0)
scripts/e2e.sh            # KEEP_TMP=1 — оставить tmp; артефакты в artifacts/e2e-<ts>-<pid>/
```

- **Логи/артефакты:** `artifacts/<компонент>-<YYYYMMDD-HHMMSS>/` (gitignored): `report.md`, `checks.tsv`, `server.log`, `rate-server.log`, `client-*.log`, `fetcher-B.log`, `http-summary.json`, `security-scan.json`.
- **Чек-лист приёмки (DoD):** код соответствует `docs/spec/*` и `docs/protocol.md`; при изменении контракта обновлены векторы v1/v2 и тесты всех сторон; зелёные `go test -race`, `pytest`, E2E; логи структурные и **без секретов** (тест на синтетический маркер); артефакты приложены; статус честный (`pending` ≠ `accepted`); секреты/ключи вне репо.
- **Ревью-гейт:** 1 кодер + 1 ревьюер; задача сдаётся ревьюеру → только после **ACCEPT** статус меняется в `docs/spec/09-ROADMAP-AND-TASKS.md`/`CHANGELOG.md`; при замечаниях — цикл фиксов. Коммиты — только по просьбе Алексея, сообщения по-русски, без AI-трейлеров, не пушить.

## 7. Решения PM / архитектурные (даты)

| Дата | Решение | Где зафиксировано |
|---|---|---|
| 2026-12-30 | Android Room `SpotikDatabase` стартует с **v1 сразу с `album_completion_json`**, миграция 1→2 под это не нужна (позже в P7 добавлена таблица `spotik_downloads` → схема v2 + `MIGRATION_1_2`) | PM (а), `docs/spec/03-DATA-AND-SYNC.md` §12/§16 |
| 2026-12-30 | Точные per-field клоки: после первого `snapshot?include_deleted=1` — **replay `GET /v1/ops?since=0`** до `has_more=false`, протокол не меняется; fallback seeded с `warn` | PM (б), `docs/spec/03-DATA-AND-SYNC.md` §11 |
| 2026-12-30 | **413 bounded drain** (до `4*MaxBodyBytes`, read deadline 1s, `Connection: close`, chunked drain) | PM (в), ACCEPT |
| 2026-12-30 | Имена/ID Linux (после ребрендинга): приложение **Ponify**, app-id/desktop/MPRIS/keyring `fun.r4r1ty.ponify`, desktop `fun.r4r1ty.ponify.desktop`, MPRIS `org.mpris.MediaPlayer2.fun.r4r1ty.ponify`, пакет `ponify-linux`, бинарь `/opt/ponify-linux/bin/Ponify` + `/usr/bin/ponify-linux`, CLI `--ponify-sync`, systemd `ponify-sync.service/.timer`, XDG-пути `~/.local/share/ponify`, `~/.config/ponify`, `~/.local/state/ponify`, `~/.cache/ponify`; ранее было `fun.r4r1ty.spotik` | PM (г) + ребрендинг |
| 2026-12-30 | Android P0: **апдейтер апстрима удалён полностью**; namespace `com.pixel.player` сохранён (legacy internal); приложение **Ponify**, applicationId `fun.r4r1ty.ponify`, библиотека `Music/Ponify`, actions `fun.r4r1ty.ponify.*` (ранее `fun.r4r1ty.player`); ребрендинг ACCEPT | PM (д) + ребрендинг |
| 2026-12-30 | O5: AAAA `player.r4r1ty.fun` проверено — пусто; перепроверить перед Caddy/O9 | PM (е) |
| 2026-12-30 | **External identity**: форки сохраняют GPL-атрибуцию апстримов — PixelPlayer (GPL-3.0-or-later) в `app/LICENSE`/`app/NOTICE`, Rustify (GPL-3.0-only) в `app-linux/LICENSE`/`NOTICE`/`THIRD-PARTY-NOTICES`; оригинальный код репо — MIT | `README.md`, `LICENSE`, ADR-0003/0004 |
| 2026-12-30 | Переименование продукта Spotik → **Ponify** (сервер `ponify-syncd`, фетчер `ponify-fetcher`, env `PONIFY_*`, репо `ponify`/`ponify-player`/`ponify-linux`, сайт `/ponify/`); сервер — ACCEPT WITH FIXES (пути README исправлены), Android/Linux-ребрендинг — ACCEPT | решение заказчика; выполнено, документация синхронизирована (сайт/README — дизайн-агент) |
| 2026-12-29 | Android = форк PixelPlayer `v1.0.0-alpha.40`; Linux = форк Rustify `v6.1.2-beta` (Looper не нужен) | ADR-0003, ADR-0004 |

## 8. Открытые вопросы и блокеры

| ID | Вопрос | Дефолт / статус | Кто решает |
|---|---|---|---|
| O1 | Что хранить на Pixel и сколько места (FLAC/Opus-зеркало/выборочно) | аудио локально в формате источника; ждёт замера места | Алексей |
| O2 | Seeding торрентов | **off** по умолчанию | Алексей |
| O3 | Доступы RuTracker/LosslessClub/NNM (аккаунты, cookies) | не переданы; 79 `needs_account` (6 без fallback) | Алексей |
| O5 | AAAA `player.r4r1ty.fun` | проверено пусто; перепроверить перед Caddy | Алексей |
| O9 | Деплой на `glebprod` (Docker, Caddy, бэкап, импорт) | **код и файлы приняты, деплой не выполнялся** | Алексей (окно) + root (Caddy) |
| O10 | Android-раннер: AVD `Joty_API34` падает SIGSEGV 139 | рабочий — Tinydroid `localhost:5555`; API 37 образа нет | Android-исполнитель/оркестратор |
| O11 | Flatpak для Linux в MVP | опционален; цель — RPM/AppImage | Алексей + Linux-исполнитель |
| O12 | Чужие разделы Rustify | resolved: скрыты флагом режима; глубоко не удалять | — |
| O16 | Формат интеграции `spotik-core` ↔ `ponify-fetcher` (`--snapshot`/`--server`/SQLite/wanted) | внешний фетчер по `--snapshot`/`--server`; bridge не реализован | Linux-исполнитель + ревьюер |
| O17 | Публичный `/healthz` раскрывает `version/max_seq/protocol` | оставить на тесте | Алексей/T12 |
| O19 | Путь конфига фетчера | **Resolved:** `~/.config/ponify/fetcher.json` (env-файл юнита `~/.config/ponify/env`) | Linux-исполнитель + доки |
| O21 | Живой E2E фетчера и аккаунты | код ACCEPT; live E2E open | Алексей (команда/аккаунты) |

Блокеры MVP: O9 (без деплоя нет живого контура), O3/O2 (массовые загрузки), O1 (объём на телефоне), O16 (Linux-докачка из UI). Риски и меры — `docs/spec/09-ROADMAP-AND-TASKS.md` (§Риски), `docs/spec/10-OPEN-QUESTIONS.md`.
