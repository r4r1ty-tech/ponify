# Ponify — итоговое ТЗ (сборник документов)

> **Ponify — ранее Spotik.** Android-приложение ранее называлось `r4r1ty.player`; внутренние legacy-имена (`spotik-core`, `Spotik*`, `spotik_*`, `data/spotik`) оставлены осознанно.

> **Статус:** сборник актуален на **2026-12-30** (синхронизация после ACCEPT **T2 v2/413/O21-код/`--sources`/E2E/T11R/Linux P0/Android P0** и обновлений того же дня: **Android P0–P7 + ребрендинг — ACCEPT**; **Linux L2, L3, HiDPI и ребрендинг — ACCEPT**; **UI Linux 1:1 PixelPlayer (L4) — ACCEPT** (ревьюер; фиксы rail 232 dp `f7bdd29f` и Shuffle/Repeat `c245f09a`; 43 теста PASS; скриншоты 1472×868); **ребрендинг сервера — ACCEPT WITH FIXES** (единственное low — пути в README — исправлено); **E2E-тестеры 6/6 — PASS** (логин/авторизация, сервер/протокол, масштаб, добавление треков, прослушивание/плеер, стиль/UI; отчёты в `artifacts/e2e-tester-*/`); T13R2 ACCEPT WITH FIXES — правки внесены); часть разделов — `open decision` — см. [статусы](#статусы-и-как-их-читать).
> **Назначение:** единая точка входа в требования, архитектуру, контракты и процесс разработки Ponify, чтобы у разработчика или агента не оставалось вопросов «что делать, где менять, как проверить».
> **Источники:** только факты из репозитория `/home/alex/dev/spotik` на 2026-12-30 (последняя сверка — после Android P0–P7, Linux L2/L3/UI, `docs/API.md`, `docs/CLIENTS.md`, `PLAN.md`), см. [карту источников](#карта-источников-и-приоритет).

## Оглавление

1. [Зачем этот сборник](#зачем-этот-сборник)
2. [Карта документов](#карта-документов)
3. [Статусы и как их читать](#статусы-и-как-их-читать)
4. [Что уже работает / принято, что в работе, что открыто](#что-уже-работает--принято-что-в-работе-что-открыто)
5. [Быстрый старт](#быстрый-старт)
6. [Глоссарий](#глоссарий)
7. [Карта репозитория](#карта-репозитория)
8. [Карта источников и приоритет](#карта-источников-и-приоритет)
9. [Правила работы для разработчика и агента](#правила-работы-для-разработчика-и-агента)

## Зачем этот сборник

Ponify — замена Spotify для связки «ноутбук Fedora + Google Pixel»: **аудио лежит локально на устройствах**, на VDS хранится только **манифест и журнал операций** (`ponify-syncd`, Go + SQLite), изменения синхронизируются между устройствами, недостающие треки каждое устройство докачивает из источников по «рецептам».

В репозитории накоплены архитектурные заметки, ADR, протокол (v1 + принятый v2 `album_completion`), планы интеграции двух форков, отчёты по источникам/пилоту/bootstrap и тестовые артефакты. Этот сборник сводит их в самостоятельные документы с явными статусами:

- что **уже работает и принято** ревьюером;
- что **сделано, но ждёт финальной приёмки/ревью**;
- что **в работе**;
- какие **решения ещё открыты** и кто/когда их принимает.

## Карта документов

| № | Документ | О чём | Кому | Статус |
|---|---|---|---|---|
| — | `README.md` (этот файл) | карта, статусы, глоссарий, быстрый старт | всем | Accepted (T13R2 ACCEPT WITH FIXES; ревизия 2026-12-30) |
| 01 | [`01-PRODUCT.md`](01-PRODUCT.md) | продукт, границы, цели/не-цели, бренд Ponify, разделы UI, дизайн, локализация, v2 `album_completion` | всем | Accepted (границы); Android P0–P7 + ребрендинг ACCEPT, P8/P9 не начаты; Linux T11R/P0/L2/L3/HiDPI + ребрендинг + UI 1:1 PixelPlayer (L4) ACCEPT; E2E-тестеры 6/6 PASS; деплой O9 open |
| 02 | [`02-DECISIONS.md`](02-DECISIONS.md) | решения Алексея Q1–Q23, ADR-0002/0003/0004, открытые вопросы, решения PM 2026-12-30 | архитектору, оркестратору | Accepted + Open |
| 03 | [`03-DATA-AND-SYNC.md`](03-DATA-AND-SYNC.md) | каталог 1745, модель Track/Op/Recipe/Alias, HLC, редьюсер, API (413), лимиты, `include_deleted=1`, replay `since=0`, Room v1, M3U, тест-векторы v1/v2, **v2 `album_completion`** | серверу, Android, Linux | Accepted (v1 + v2/413 ACCEPT; Android P0–P7 ACCEPT; Linux L3 ACCEPT) |
| 04 | [`04-SERVER-AND-DEPLOY.md`](04-SERVER-AND-DEPLOY.md) | `ponify-syncd` 0.2.0, CLI, rate limiter, 413 drain, Docker на `glebprod` (T12R3 ACCEPT), Caddy `player.r4r1ty.fun`, бэкап/restore, runbook, инциденты | DevOps, серверу | Accepted (код/T12/v2/413; ребрендинг — ACCEPT WITH FIXES, пути в README исправлены); деплой — O9 (не выполнялся) |
| 05 | [`05-ANDROID-APP.md`](05-ANDROID-APP.md) | форк PixelPlayer: бренд Ponify (`fun.r4r1ty.ponify`), модуль `data/spotik/`, UI, докачка в APK (T10 ACCEPT), права, тесты, сборка, чек-лист | Android-разработчику | Accepted (T1/T9/T10 + **P0–P7 ACCEPT**, включая HTTP-докачку/верификатор/MediaStore writer/worker; **ребрендинг ACCEPT**); P8/P9 не начаты |
| 06 | [`06-LINUX-APP.md`](06-LINUX-APP.md) | форк Rustify: бренд Ponify, M3E-тема, `spotik-core`, синк, M3U, докачка, RPM/Flatpak, fallback Looper | Linux-разработчику | Accepted (T11R2); **spike T11R ACCEPT (технический Go), Linux P0/L2/L3/HiDPI + ребрендинг ACCEPT**; **UI 1:1 PixelPlayer (L4) — ACCEPT**; gates до прода/MVP |
| 07 | [`07-DOWNLOAD-AND-SOURCES.md`](07-DOWNLOAD-AND-SOURCES.md) | источники, доверие, строгая проверка YouTube, покрытие T7, торренты, аккаунты, пилот-10 (ACCEPT), O21, правовые риски | загрузчику, оркестратору | Accepted (T7R2, T8, T10, **O21-код, `--sources`**, E2E; Android P0–P7 ACCEPT) |
| 08 | [`08-DEV-WORKFLOW.md`](08-DEV-WORKFLOW.md) | bootstrap, тулчейн, Tinydroid (AVD не стартует), тесты, логи, ревью-гейт, git-правила, E2E | всем исполнителям | Accepted (**E2E ACCEPT**; E2E-тестеры 6/6 — PASS; скрипты `e2e.sh` PASS=51, `linux-e2e.sh` PASS=36) |
| 09 | [`09-ROADMAP-AND-TASKS.md`](09-ROADMAP-AND-TASKS.md) | фазы 0–7, зависимости, DoD, оценки, статусы T1–T13 + v2/P0–P7/Linux L2–L3/UI/E2E, риски | оркестратору, Алексею | Living (обновляется) |
| 10 | [`10-OPEN-QUESTIONS.md`](10-OPEN-QUESTIONS.md) | открытые вопросы O1–O21, кто/когда решает, решения PM 2026-12-30, шаблон решения | Алексею, оркестратору | Open (O20 resolved, O21 код ACCEPT, O6 resolved, O19 resolved по коду) |
| — | [`CHANGELOG.md`](CHANGELOG.md) | что вошло, дата, источники, статусы, sha256 архива | всем | Accepted; новые записи 2026-12-30 — ребрендинг Ponify, API/CLIENTS/PLAN; финализация: UI Linux 1:1 (L4) ACCEPT, E2E-тестеры 6/6 PASS, Android P0–P7 + ребрендинг ACCEPT |

## Статусы и как их читать

| Статус | Значение | Пример |
|---|---|---|
| **Accepted** | Подтверждено источником (ADR/протокол/README/код) и/или принято ревьюером; можно реализовывать. | Протокол v1/v2, T2 (0.2.0), T2-rate (T2R6), T2 v2/O20, фикс 413, T3 (`--sources`), T4 (O21-код), T5, T6-аудит, T7 (T7R2), T8, T9 (T9R3), T10 (T10R5), T11 (T11R2) + spike T11R, T12 (T12R3), T1 (T1R2), E2E, Linux P0/L2/L3/HiDPI + ребрендинг + UI 1:1 (L4), Android P0–P7 + ребрендинг, E2E-тестеры 6/6. |
| **Accepted + gates до MVP** | Решение/ADR и spike приняты (**ADR-0003 — Accepted, T9R3; ADR-0004 — Accepted, T11R2 + spike T11R ACCEPT — технический Go**), но остаются gates до MVP (Opus conformance/libopus-fallback/WebM, формальный §13-чеклист Go, HCT-палитра/Secret Service/subset шрифтов Linux). | Linux Rustify основной, Looper не нужен; Linux P0/L2/L3/HiDPI + UI 1:1 PixelPlayer (L4) ACCEPT; остаточные gate до прода — HCT-палитра, Secret Service, 7 локалей EN-fallback, 5 legacy-подэкранов настроек, golden, subset шрифтов, §13 Go. |
| **Pending / Open** | Задача/решение не завершены или не приняты; менять по ним прод-код рано. | T13 — T13R2 ACCEPT WITH FIXES (правки внесены); Android P8/P9 не начаты; деплой на `glebprod` (O9) — pending; живые E2E/O2/O3 open; прод-гейты Linux UI (HCT, Secret Service, 7 локалей EN-fallback, 5 legacy-подэкранов настроек, golden, subset шрифтов, §13 Go) — open. |
| **Open decision** | Решение не принято; варианты и ответственный — в `10-OPEN-QUESTIONS.md`. | Место на телефоне (O1), seeding (O2), аккаунты трекеров (O3), AAAA (O5 — проверено пусто, перепроверить перед Caddy), Flatpak (O11), формат интеграции фетчера (O16), `/healthz` (O17). |
| **Superseded** | Исторический документ, не действует. | `docs/ADR-0002-app-base.md` (Linthra), `docs/linthra-integration.md` (исторический контекст). |

Правило: **pending не считается accepted**. Если в документе написано «статус pending», в плане и в коде это нужно помечать так же.

## Что уже работает / принято, что в работе, что открыто

### Подтверждено (Accepted)

- **T1 / T1R2 — bootstrap:** `artifacts/bootstrap-report.md` — JDK 21 Temurin `21.0.13.1+2`, Android SDK `platforms;android-37.1`, `ndk;27.2.12479018`, `cmake;3.22.1`, Gradle 9.9.4, Tinydroid v0.11.5, `BOOTSTRAP_RC=0`; сборка апстрима PixelPlayer из исходников `BUILD SUCCESSFUL in 7m 57s`, debug universal APK `artifacts/apk/PixelPlayer-debug-1.0.0-universal.apk` (164 425 747 Б, `d8748788…`, 4 ABI). Flutter не ставился (для PixelPlayer не нужен).
- **T2 — сервер `ponify-syncd` 0.2.0** — Go 1.27 + `modernc.org/sqlite v1.60.1`, CLI `serve/token/import-catalog/import-album-completion/backup`, HTTP API, тесты; протокол v1 + v2. **Ребрендинг сервера — ACCEPT WITH FIXES** (low: пути `/home/alex/dev/spotik` в `server/README.md`/`tools/README.md` исправлены; `spotik-album-missing` — намеренная соль).
- **T2-rate / T2R6 — rate limiting:** 60/min per-IP (burst 20) + 300/min per-device (burst 60), `429` + `Retry-After`, XFF только от trusted proxies (по умолчанию loopback), bounded LRU/cleanup.
- **T2 v2 / O20 — ACCEPT:** `album_completion` в модели/валидаторе/редьюсере/снимке, `protocol: 2`, `features: ["album_completion"]` в `/healthz`, JSONL-импорт `import-album-completion`, детерминированный `op_id="album-completion:<track_id>:<sha16>"`, ULID 26 Crockford для без-ISRC, `docs/protocol-test-vectors-v2.json` (11 кейсов), `tools/build_album_completion.py` + реальный `album-completion.jsonl` (42 альбома: 292 update + 124 add = 416; 8 аномалий Deezer по `--include-anomalies`; 444 сингла исключены; 2 warning MUSIC 35/30, Title Tk 4/3; `--strict`/`--dry-run`/`--stats-json`/`--missing-file`/`--album-artist-overrides`/`--with-search-recipes`), `go test`/`-race` зелёные; откат на v1 только без v2-операций, схема БД не менялась, старые треки `album_completion:null`; деплой O9 — open.
- **Фикс 413 — ACCEPT:** oversize (>1 MiB) — ограниченный drain до `4*MaxBodyBytes` (read deadline 1s) и/или `Connection: close`, chunked drain, `413 payload_too_large` стабильно без RST, тесты на реальном сервере.
- **T3 / tools `--sources` — ACCEPT:** `tools/build_catalog.py`, `build_manifest.py` (`--sources sources.jsonl`: `source` youtube 1484 = 1411 best + 73 fallback rutracker→verified youtube, torrent 113, без source 148 = 142 unresolved + 6 rutracker без verified; `alt_sources` 1919 = soulseek 1745/torrent 62/youtube 112; allowlist, секрет-фильтр, лимиты 64/64 KiB, canonical sort, дедуп, quality-маппинг), `m3u.py`, `verify_audio.py`, `build_album_completion.py`; **96 pytest**, Go-overlay compat; v1 `import-catalog` по-прежнему отвергает `source`/`alt_sources`.
- **T4 / O21 — `ponify-fetcher`:** Go-исполнитель рецептов `torrent/youtube/soulseek/http`, верификация, state, systemd; **код O21 ACCEPT** — qBittorrent add-running → filelist (`qbt.metadata_timeout` 2m) → stop → filePrio → start, существующие торренты, очистка через state (`torrent_hash`/`cleanup_hash`), seeding off по умолчанию (stop/delete после импорта), `.torrent`-URL через `ListHashes`/неоднозначность, `youtube.proxy`/`PONIFY_YOUTUBE_PROXY` (socks5/socks5h/http/https, маскировка), рецепт `soundcloud` через yt-dlp (`url`/`scsearch1`, lossy-only), единый `IsLosslessFormat` (+wave/wavpack); живой E2E/O3/O2 open.
- **T5 — документация:** `docs/protocol.md` (включая §6.5 `include_deleted=1`, §6.6 429/Retry-After, **§10 v2 `album_completion` — ACCEPT**), `docs/protocol-test-vectors.json` (8 кейсов v1), `docs/protocol-test-vectors-v2.json` (11 кейсов v2), ADR-0002 (superseded)/0003/0004, планы интеграции; новые `docs/API.md`, `docs/CLIENTS.md`, `PLAN.md`, `app/PLAN.md`, `app-linux/PLAN.md`; ребрендинг документов на Ponify.
- **T6 — аудит VDS** (read-only): `artifacts/vds-audit.md` — выбран `glebprod`, rootless Docker, `127.0.0.1:18080`, домен `player.r4r1ty.fun`; деплой не выполнялся (O9).
- **T7 / T7-fix / T7R2 — карта источников:** `sources/sources.jsonl` (10 126 573 Б), `sources/coverage.json` (`generated_at 2026-12-29T19:03:18Z`), `SOURCES.md` (~27 КБ, правовой раздел/доступы), `sources/scripts/`, `sources/work/`; корневой `sources.jsonl` = `sources/sources.jsonl` (sha256 `795a25a8…`).
- **T8 — пилот-10:** 10/10 треков в `artifacts/pilot-10/music/` (6 Opus, 3 FLAC, 1 MP3; **203 630 700 Б**), `verify/` 10 JSON (10/10 ok), `artifacts/pilot-10/report.md`; `torrents/` удалён; seeding off; аккаунты трекеров/премиум не использовались.
- **T9 / T9R3 — spike PixelPlayer:** ADR-0003 accepted; release/debug APK апстрима установлены/запущены на Tinydroid (`artifacts/android-20261229-224537/`, `...230039/`, `...230549/`); AVD `Joty_API34` на хосте не стартует (SIGSEGV 139) — рабочий раннер Tinydroid.
- **T10 / T10-fix4 / T10R5 — загрузчик в APK:** `docs/downloader-in-apk.md` — NewPipeExtractor 0.27.2 + libtorrent4j 2.1.0-39 + строгий OkHttp + `androidx.media3:muxer:1.10.1` (`OggMuxer`) + TagLib/Media3 + Soulseek `needs_manual`; `format_mismatch`/`size_mismatch`, `cancel(jobId)`, strict-sha для `format==""`; оценка 11–20 дней (P8 5–7); **P7 (HTTP/верификатор/MediaStore writer/worker) — ACCEPT; P8 (YouTube/торрент/Soulseek-исполнители) не начат**.
- **T11 / T11-fix / T11R2 — Linux-база:** ADR-0004 + `docs/linux-player-integration.md` (Rustify основной, Looper запасной).
- **T11R spike — ACCEPT (технический Go):** desktop через `-Prustify.loginHelper=false`, niri/XWayland, MPRIS, FLAC+Opus (pure-Rust `opus-pure 0.2.7`, 164 unsafe SIMD — нужен conformance/libopus-fallback до прода), `SpotikTheme`-прототип (внутреннее имя; M3E API CMP 1.13, light/dark/AMOLED, WCAG), `spotik-core` JVM (HLC, 8 векторов v1, живой контракт, 429/Retry-After, token-file 0600), CLI `--ponify-sync`, RPM; ограничения: Seek O(n), только Ogg Opus (не WebM), `duration_ms` None для Opus → crossfade/BPM, `spotik-core` прототип (seed-штампы, `trk_local_hash`, нет SQLite/outbox/KMP); формальный §13-чеклист Go не закрыт до MVP.
- **Linux P0 / L2 / L3 / HiDPI / ребрендинг — ACCEPT:** имя **Ponify**, app-id/desktop/MPRIS/keyring SERVICE `fun.r4r1ty.ponify`, desktop `fun.r4r1ty.ponify.desktop`, MPRIS `org.mpris.MediaPlayer2.fun.r4r1ty.ponify`, RPM/package `ponify-linux`, бинарь `/opt/ponify-linux/bin/Ponify` и `/usr/bin/ponify-linux`, CLI `--ponify-sync`, systemd `ponify-sync.service/.timer`, env `PONIFY_UI_SCALE`/`PONIFY_TEST_*`; данные `~/.local/share/ponify` (`ponify/ponify.sqlite`), конфиг/секреты `~/.config/ponify`, состояние `~/.local/state/ponify`, кэш `~/.cache/ponify`; namespace `com.varuna.rustify.*` и классы `Spotik*`/модуль `spotik-core` сохранены как внутренние (WM_CLASS — остаточный риск); отключены апстрим-обновления/ProblemReport/voice MODEL_URLS/MCP (порт 39517)/ServerLink/`rustify://`/sponsors; `SpotikMode`/`SpotikUiPolicy` скрывает чужие разделы (O12 default); NOTICE BSD-3 `opus-pure`; иконка 512; RPM пересобран. **L2** (M3E-тема/токены/Roboto Flex/Material Symbols/OKLCH/миграция цветов), **L3** (prod `spotik-core`: SQLite schema 2, outbox, сканер, trash/restore, M3U, CLI, systemd, live E2E PASS=36) и **HiDPI-фикс на niri** — ACCEPT. **UI 1:1 PixelPlayer (L4) — ACCEPT** (ревьюер; после фиксов desktop-only PonifyShell, рабочая CommandPalette, оживлённые контролы, 9 локалей/195 ключей строк, скриншоты 1472×868; тесты 43 PASS; приняты фиксы rail 232 dp `f7bdd29f` и Shuffle/Repeat `c245f09a`); остаточные gate до прода — HCT-палитра, Secret Service keyring, 7 локалей EN-fallback, 5 legacy-подэкранов настроек, golden, subset шрифтов, §13 Go.
- **Android P0–P7 + ребрендинг — ACCEPT:** форк `app/` (PixelPlayer `v1.0.0-alpha.40`, ветка `spotik`, коммиты `2dd6743a6`, `11b25aa0b`): приложение **Ponify**, `applicationId=fun.r4r1ty.ponify`, `app_name=Ponify`, actions `fun.r4r1ty.ponify.*`, библиотека `Music/Ponify`, fastlane Ponify; namespace `com.pixel.player`, внутренние имена `data/spotik`, `Spotik*`, таблицы `spotik_*`, `spotik_database.db`, `spotik_credentials`/`spotik_prefs` — legacy internal. Апдейтер полностью удалён (`data/update`, manifest permission/receiver/service, UI/настройки/тесты), `network_security_config` domain `player.r4r1ty.fun` (main+debug, system CA, no cleartext), backup/data_extraction исключения; unit 617 suites / 4663–4664 теста (0 failures/errors/skipped) зелёные, lint 0 errors, release unsigned, smoke Tinydroid OK. **P1–P7 покрывают:** `data/spotik/` (Room v1 сразу с `album_completion_json`, 8 таблиц + `spotik_downloads` в v2), HLC/редьюсер v1/v2, API/аккаунт/репозиторий, replay `since=0`, сканер/ISRC/sha256/ULID/trash/M3U, воркер/координатор, UI «Любимые»/«Альбомы»/«Синк»/онбординг, докачка HTTP/верификатор/MediaStore writer/worker. **P8** (YouTube/torrent/Soulseek-исполнители) и **P9** (полный namespace) — не начаты.
- **E2E — ACCEPT:** `scripts/e2e.sh` + `e2e_client.py`/`e2e_probe.py`/`e2e_fixtures.py` — герметичный E2E (сервер + 2 клиента, 25 треков 20 FLAC + 5 Opus, `include_deleted=1`, докачка реальным `ponify-fetcher` по локальному HTTP-рецепту, tombstone/trash/restore/свежий C, M3U/`wanted`, 401/403/400/413/429, офлайн outbox, security-scan, сигналы rc 130/143, `GOCACHE` в tmp, ~39–44 с, PASS=51/FAIL=0, 5+2 прогонов без флейков). `scripts/linux-e2e.sh` — live L3 E2E (ACCEPT, PASS=36/FAIL=0). **E2E-тестеры 6/6 PASS:** логин/авторизация (`artifacts/e2e-tester-auth-20261230-043126/REPORT.md`), сервер/протокол (`artifacts/e2e-tester-server-20261230-043127/report.md`), масштаб (`artifacts/e2e-tester-scale-20261230-043230/report.md`: импорт 1745+416, 20 000 ops push 0.65 с ~30.9k ops/s, snapshot 6869 треков 0.25 с, pull 22 161 ops 0.12 с, 4 параллельных клиента без `database is locked`, RSS 75–90 МБ, M3U 0.17 с), добавление треков (`artifacts/e2e-tester-tracks-20261230-051211/`), прослушивание/плеер (`artifacts/e2e-tester-playback-recheck-20261230-060507/REPORT.md` — PASS после фикса Shuffle/Repeat), стиль/UI (`artifacts/e2e-tester-style-20261230-052212/REPORT.md`). Живой VDS-прогон после O9 и аккаунты O3/seeding O2 ещё открыты.
- **T12 / T12-fix / T12R3 — Docker/HTTPS:** `Dockerfile` (`golang:1.27.4-alpine` → `alpine:3.22`, `/opt/ponify/ponify-syncd`, ENTRYPOINT не задан), `docker-compose.yml` (`name: ponify`, `context: ./src`, `ponify-syncd:local`, `127.0.0.1:18080:8787`, volume `ponify-data`, tmpfs 16m, `cap_drop: ALL`), `Caddyfile.player.snippet` (`defer`, precondition AAAA, `curl -sI`), бэкапы `/home/deploy/backups/ponify/` (`ponify-manifest-YYYYMMDD-HHMMSS.db`, `-mtime +13`, 03:30 UTC, `docker exec`+`docker cp`, flock/stale cleanup), юниты `ponify-syncd.service`/`ponify-backup.service/.timer`. O4 закрыт: **18080** боевой, **18087** только restore-test. Деплой не выполнялся (O9).
- **T13:** T13R2 ACCEPT WITH FIXES, правки внесены (ревизия 2026-12-30 синхронизирует статусы).
- **Каталог:** `catalog.jsonl` — 1745 уникальных треков, 168 алиасов у 151 трека, 1814 + 99 = 1913 строк CSV, 70 CSV-групп дублей.

### Остаточные gate / не начато / открыто

- **Linux UI 1:1 PixelPlayer (L4) — ACCEPT** (ревьюер): тема/токены/формы/типографика PixelPlayer (`#6C4FF5`, fallback-схемы, AMOLED, MaterialShapes, Roboto Flex), PonifyShell (rail/bar 232 dp, desktop-only, Главная/Поиск/Медиатека/Now Playing/MiniPlayer/Настройки/Вид и язык), рабочая CommandPalette, оживлённые контролы, 9 локалей/195 ключей строк, экраны «Любимые»/«Альбомы»/«Синхронизация», DesktopPonifyBridge → `spotik-core`; полные скриншоты 1472×868; тесты 43 PASS (SpotikThemeTest 12, SpotikP0ContractTest 9, SpotikUiLogicTest 7, SpotikBridgeTest 7, LanguagesTest 2, StringsTest 7); фиксы rail 232 dp (`f7bdd29f`) и Now Playing Shuffle/Repeat (`c245f09a`) — ACCEPT, живой E2E повторно PASS; RPM sha256 `7cf9a95358ce385fbc576c402bdb7447038dda21e641224ce31b9f12ae7e2ff3`. Остаточные gate до прода (не блокируют ACCEPT): HCT-палитра для не-`#6C4FF5` seed, Secret Service keyring (сейчас token-file 0600), 7 локалей — english fallback, 5 подэкранов настроек открывают legacy SettingsScreen, golden-тесты, subset шрифтов, формальный §13-чеклист Go.
- **Не начаты:** Android P8 (YouTube/torrent/Soulseek-исполнители в APK) и P9 (опциональный полный namespace `com.pixel.player`).
- **Фактический деплой на `glebprod`** — код/файлы приняты (T12R3, T2 v2, 413, ребрендинг сервера ACCEPT WITH FIXES), но никто не деплоил; нужно окно/согласие Алексея (O9), перепроверка AAAA (O5 — проверено пусто), затем runbook `04-SERVER-AND-DEPLOY.md` и импорт `catalog.jsonl` + `album-completion.jsonl`.
- **Открытые хвосты:** живой E2E фетчера/O21 (реальные аккаунты/торрент-API), O3, O2, O1; Opus conformance/libopus-fallback/WebM, формальный §13-чеклист Go, HCT/keyring/subset шрифтов (Linux).

### Открыто (Open decision)

См. [`10-OPEN-QUESTIONS.md`](10-OPEN-QUESTIONS.md). Ключевое: O1 — место на Pixel и что хранить (FLAC vs Opus-зеркало), O2 — seeding (по умолчанию off), O3 — доступы RuTracker/LosslessClub/NNM через `~/.config/ponify/accounts.env` (0600) + `~/.config/ponify/cookies/<tracker>.cookies.txt` (0600), O5 — AAAA `player.r4r1ty.fun` (проверено пусто, перепроверить перед Caddy), O9 — окно деплоя (pending), O10 — AVD не стартует (Tinydroid рабочий; API 37 образ), O11 — Flatpak, O16 — формат интеграции фетчера на Linux, O17 — `/healthz`. O20 resolved (ACCEPT 0.2.0, деплой O9); O21 код ACCEPT (живой E2E/O2/O3 open); O6/O12/O19 resolved; UI Linux 1:1 (L4) — ACCEPT; E2E-тестеры 6/6 PASS.

## Быстрый старт

### Сервер (локально)

```bash
cd /home/alex/dev/spotik/server
go test ./...
go build -o /tmp/ponify-syncd ./cmd/ponify-syncd
DB=/tmp/ponify-manifest.db
/tmp/ponify-syncd import-catalog ../catalog.jsonl --db "$DB"
/tmp/ponify-syncd import-album-completion ../album-completion.jsonl --db "$DB"   # v2, 42 альбома / 416 записей
TOKEN=$(/tmp/ponify-syncd token add linux-laptop --db "$DB")   # не печатать в логи
/tmp/ponify-syncd serve --addr 127.0.0.1:8787 --db "$DB"
curl -s http://127.0.0.1:8787/healthz   # 0.2.0, protocol: 2, features: ["album_completion"]
# первый синк клиента: GET /v1/snapshot?include_deleted=1 (tombstone!) + replay /v1/ops?since=0 (точные клоки), затем /v1/ops?since=<seq>
```

Подробнее — [`04-SERVER-AND-DEPLOY.md`](04-SERVER-AND-DEPLOY.md).

### Инструменты и фетчер

```bash
cd /home/alex/dev/spotik
tools/.venv/bin/python -m pytest tools/tests -q   # 96 passed (включая --sources и protocol_compat)
cd fetcher && go test ./... && go build -o ~/bin/ponify-fetcher ./cmd/ponify-fetcher
cd .. && scripts/e2e.sh                          # герметичный E2E (ACCEPT): ~39–44 с, PASS=51/FAIL=0
```

### Android

```bash
cd /home/alex/dev/spotik
scripts/bootstrap-dev.sh                      # уже выполнен (T1R2 ACCEPT); повторный запуск безопасен (BOOTSTRAP_RC=0)
scripts/android-test.sh --apk app/build/outputs/apk/release/app-release-unsigned.apk --package fun.r4r1ty.ponify --activity com.pixel.player.MainActivity
# компонент запуска форка: fun.r4r1ty.ponify/com.pixel.player.MainActivity (не $PKG/.MainActivity!)
# AVD Joty_API34 на этом хосте падает SIGSEGV 139 — использовать Tinydroid (localhost:5555)
```

Текущее состояние: bootstrap и запуск апстрима проверены; **форк `app/` (PixelPlayer `v1.0.0-alpha.40`, ветка `spotik`, коммиты `2dd6743a6`, `11b25aa0b`) — P0–P7 ACCEPT + ребрендинг ACCEPT** (`fun.r4r1ty.ponify`, приложение «Ponify», `Music/Ponify`, namespace `com.pixel.player`, апдейтер удалён, unit 617 suites / 4663–4664 теста зелёные, lint 0 errors, release unsigned, smoke Tinydroid OK); **P8/P9 не начаты** — см. `05-ANDROID-APP.md`.

### Linux (Rustify)

```bash
export ANDROID_HOME="$HOME/Android/Sdk"; export ANDROID_SDK_ROOT="$ANDROID_HOME"   # :shared требует compileSdk 37.1
cd /home/alex/dev/spotik/app-linux   # форк Rustify (spike T11R, Linux P0/L2/L3/HiDPI + UI 1:1 (L4) ACCEPT)
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable
./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :sharedUi:desktopTest :shared:desktopTest
cargo test --locked --manifest-path core_engine/Cargo.toml --features desktop-audio,media-controls,secure-store
```

Linux: имя **Ponify**, app-id/desktop/MPRIS/keyring SERVICE `fun.r4r1ty.ponify`, package `ponify-linux`, бинарь `/opt/ponify-linux/bin/Ponify` + `/usr/bin/ponify-linux`, CLI `--ponify-sync`, systemd `ponify-sync.service/.timer`; данные `~/.local/share/ponify` (`ponify/ponify.sqlite`), конфиг/секреты `~/.config/ponify` (token fallback 0600), состояние `~/.local/state/ponify`, кэш `~/.cache/ponify`; `SpotikMode`/`SpotikUiPolicy` (внутреннее имя) скрывает чужие разделы; **L2/L3/HiDPI + ребрендинг + UI 1:1 PixelPlayer (L4) — ACCEPT**; gates до прода/MVP — см. `06-LINUX-APP.md`.

Подробнее — [`06-LINUX-APP.md`](06-LINUX-APP.md) и [`08-DEV-WORKFLOW.md`](08-DEV-WORKFLOW.md).

## Глоссарий

| Термин | Значение |
|---|---|
| **Ponify** | Проект и бренд (ранее Spotik): единая медиатека Linux + Android без аудио на VDS. Android-приложение и Linux-приложение обе называются **Ponify**. |
| **`fun.r4r1ty.ponify`** | `applicationId` Android-приложения Ponify (namespace `com.pixel.player`), app-id/desktop/MPRIS/keyring-service Linux-приложения Ponify. |
| **`ponify-syncd`** | Сервер синхронизации манифеста (Go 1.27 + SQLite, `modernc.org/sqlite`), в контейнере слушает `0.0.0.0:8787`, на хосте — `127.0.0.1:18080`. |
| **`ponify-fetcher`** | Go-бинарник-исполнитель рецептов источников (`torrent`, `youtube`, `soulseek`, `http`), ведёт state и проверяет аудио. |
| **Манифест** | Каноническое состояние медиатеки: журнал операций `ops` + материализованный снимок `tracks`. Аудио на сервере нет. |
| **op-log / операция (op)** | Запись `{op_id, device_id, track_id, ts, set}`; `set` — одна из форм `add`, `update`, `delete` (`{"deleted":true}`), `restore`. |
| **HLC** | Гибридные логические часы: `ts` = 24-символьная UTC-метка `YYYY-MM-DDTHH:MM:SS.mmmZ`; `next = max(now, last + 1 ms)`; сервер режет будущее >5 мин (`MaxFutureSkew`). |
| **Редьюсер** | Детерминированная функция применения операций к снимку; победитель по каждому полю — max `(ts, device_id, op_id)`. |
| **Tombstone** | Пометка удаления (`deleted=true`, `deleted_at`); файл на устройствах → `trash/` на 30 дней, не мгновенный `rm`. Первый синк — строго `GET /v1/snapshot?include_deleted=1`; известный tombstone не воскрешается авто-`add` (только явный `restore`). |
| **`trash/`** | Приватная папка приложения **вне** корня библиотеки (`filesDir/spotik/trash/` — внутреннее имя Android; `~/.local/share/ponify/ponify/trash/` на Linux), чтобы сканер не возвращал удалённые файлы как новые `add`. |
| **Алиас** | Дублирующая запись Spotify (тот же ISRC, другой `spotify_uri`) в `aliases[]`; 168 алиасов у 151 трека. |
| **`album_completion`** | Признак «полный альбом»: правило >50% (T7-fix: 494 flagged = 50 многотрековых [42 + 8 аномалий Deezer] + 444 сингла 1/1 с `album_completion=false`). Протокол v2 (`docs/protocol.md` §10; **ACCEPT, сервер 0.2.0**): nullable-объект Track `{album, album_artist, complete, expected_total, expected_track_ids}`, `protocol: 2`, `features: ["album_completion"]` в `/healthz`; клиент Android — Room v1 сразу с `album_completion_json`; v1-fallback для старых серверов; деплой O9 open. |
| **`source` / `alt_sources`** | Рецепты скачивания трека (`type`: `torrent`/`youtube`/`soulseek`/`http`/`manual`); секреты в них запрещены; контракт Android — `RecipeDto` 1:1 с `fetcher/internal/model/model.go`, `PinnedRecipe` — runtime-only. |
| **`wanted`** | Очередь недостающих треков (активный трек без локального файла) для докачки. |
| **`needs_manual`** | Статус/пометка трека, который нельзя скачать автоматически (Soulseek без клиента, lossless-ожидание против lossy-рецепта, нет рецепта). В T7-fix — 142 трека (`unresolved`). |
| **M3U8** | Плейлисты `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8` с абсолютными файловыми путями (не `content://`); Android — `SpotikM3uWriter`/`DocumentTreeM3uFolder`; Linux — `~/Music/Ponify/.ponify/playlists/` или `AppDirs.data/ponify/playlists/`. |
| **KMP** | Kotlin Multiplatform; внутренний модуль синка `spotik-core` (Kotlin/JVM, legacy internal имя). |
| **M3E** | Material 3 Expressive: `MotionScheme.expressive()`, expressive-формы/компоненты, `MaterialExpressiveTheme`. |
| **Monet / dynamic color** | Системная палитра Android 12+ (`dynamicLightColorScheme`/`dynamicDarkColorScheme`); на Linux — палитра из обложки, `~/.config/ponify/matugen.properties` или фиксированный seed. |
| **`album_artist`** | Исполнитель альбома; в `catalog.jsonl` не задан, при импорте сервера `null`; на клиенте для группировки `album_artist ?: artists[0]`; в `album_completion` (v2) — канонический артист альбома (может быть `null`). |
| **`include_deleted=1`** | Параметр `GET /v1/snapshot` для первичного синка/пересборки БД: вернуть и tombstone; не только для отладки. |

## Карта репозитория

```
/home/alex/dev/spotik/
  ARCHITECTURE.md                  # архитектура (синхронизирована на Ponify; 216 — loginHelper=false/опциональные webkit/gtk3)
  PLAN.md                          # план/статус main-репо (Ponify)
  README.md                        # корневой README (оформляет дизайн-агент)
  RESEARCH.md                      # исследование вариантов (исторический контекст)
  TORRENTS.md                      # торрент-пайплайн; сверху баннер T7-fix (113/64), «84» — историческая оценка
  SOURCES.md                       # карта источников T7-fix (покрытие, trust, >50%, аккаунты, правовой раздел/доступы)
  catalog.jsonl                    # 1745 треков (источник истины по метаданным)
  sources.jsonl                    # корень = sources/sources.jsonl байт-в-байт (10 126 573 Б, sha256 795a25a8…)
  sources/
    coverage.json                  # сводка T7-fix, generated_at 2026-12-29T19:03:18Z
    sources.jsonl                  # 1745 строк, канонический вывод T7-fix
    scripts/                       # скрипты пересборки (build_sources.py и др.)
    work/                          # сырые входные данные (apibay/deezer/youtube/matches)
    legacy_other_agent_sources.jsonl  # старая карта другого агента (84 трека apibay) — история
  docs/
    API.md                         # справочник API ponify-syncd 0.2.0 (эндпоинты, лимиты, ошибки, деплой)
    CLIENTS.md                     # как ходят клиенты Android/Linux (синк, сканер, докачка, UI)
    protocol.md                    # протокол v1 + §10 v2 album_completion (ACCEPT, сервер 0.2.0; деплой O9 open)
    protocol-test-vectors.json     # 8 машиночитаемых кейсов редьюсера v1
    protocol-test-vectors-v2.json  # 11 кейсов v2 (album_completion, album_artist: null, сборники, trk_<ULID>)
    ADR-0002-app-base.md           # SUPERSEDED (Linthra)
    ADR-0003-pixelplayer.md        # Android = форк PixelPlayer (accepted)
    ADR-0004-linux-player.md       # Linux = форк Rustify, запасной Looper (T11/T11R2 accepted; spike T11R ACCEPT)
    pixelplayer-integration.md     # аудит и план патчей PixelPlayer (T9-fix)
    linux-player-integration.md    # аудит и план интеграции Rustify/Looper (T11-fix)
    downloader-in-apk.md           # встроенный загрузчик Android (T10 ACCEPT / T10R5)
    linthra-integration.md         # исторический план Linthra (superseded)
    spec/                          # ЭТОТ СБОРНИК
 UI-спека Linux 1:1 PixelPlayer (внешний вид/токены/экраны)# UI-спека Linux 1:1 PixelPlayer (внешний вид/токены/экраны)
  server/                          # ponify-syncd 0.2.0 (Go + SQLite), Dockerfile, docker-compose.yml, deploy/*
  tools/                           # build_catalog.py, build_manifest.py (--sources), build_album_completion.py, m3u.py, verify_audio.py
  fetcher/                         # ponify-fetcher (Go), O21 код ACCEPT, deploy/*
  scripts/                         # bootstrap-dev.sh, android-test.sh, e2e.sh (PASS=51), e2e_client.py, e2e_probe.py, e2e_fixtures.py, linux-e2e.sh (PASS=36)
  app/                             # Android: форк PixelPlayer (P0–P7 ACCEPT + ребрендинг ACCEPT; P8/P9 не начаты); PLAN.md
  app-linux/                       # Linux: форк Rustify (spike T11R, P0/L2/L3/HiDPI + ребрендинг + UI 1:1 (L4) ACCEPT); PLAN.md
  dist/
    spotik-spec-2026-12-29.tar.gz  # архив docs/spec
    spotik-spec-2026-12-29.tar.gz.sha256
  artifacts/                       # gitignored
    bootstrap-report.md            # T1/T1R2 ACCEPT: bootstrap + сборка апстрима PixelPlayer
    android-20261229-221700/       # smoke Linthra APK (Tinydroid)
    android-20261229-224537/       # PixelPlayer release APK на Tinydroid
    android-20261229-230039/       # PixelPlayer debug universal апстрима на Tinydroid
    android-20261229-230549/       # PixelPlayer release APK (повторный smoke, resolved alias)
    apk/                           # Linthra APK, PixelPlayer release arm64, debug universal (164 МБ)
    pilot-10/                      # T8 ACCEPT: music/ (10 файлов), verify/ (10 JSON), report.md, sources.jsonl
    e2e-*/                         # E2E ACCEPT: report.md, checks.tsv, server.log, rate-server.log, client-*.log, fetcher-B.log, http-summary.json, security-scan.json
    avd-segfault.log               # падение AVD Joty_API34 (SIGSEGV 139)
    pixelplayer-mirror-init.gradle # init-script для сборки PixelPlayer (сеть)
    vds-audit.md                   # T6 аудит glebprod/Caddy/бэкап
```

## Карта источников и приоритет

При противоречии источников действует приоритет сверху вниз:

1. `docs/protocol.md` + `docs/protocol-test-vectors.json` (v1) и `docs/protocol-test-vectors-v2.json` (v2) — контракт синхронизации (v1 — истина; v2 `album_completion` — ACCEPT, сервер 0.2.0, деплой O9 open).
2. `docs/ADR-0003-pixelplayer.md`, `docs/ADR-0004-linux-player.md` — принятые решения по базам приложений.
3. `server/README.md`, `fetcher/README.md`, `tools/README.md` — фактическое поведение принятых компонентов.
4. `docs/pixelplayer-integration.md`, `docs/linux-player-integration.md`, `docs/downloader-in-apk.md` — планы интеграции и исследования (T9-fix/T11-fix/T10 ACCEPT).
5. `artifacts/vds-audit.md` — факты и план деплоя на `glebprod` (read-only аудит).
6. `SOURCES.md`, `sources/coverage.json` (19:03:18Z), `sources/sources.jsonl` — источники/покрытие T7-fix; `TORRENTS.md` — баннер актуален, старые 84 — история; `ARCHITECTURE.md`, `RESEARCH.md` — контекст.

## Правила работы для разработчика и агента

- **Секреты никогда не логировать и не коммитить:** bearer-токены, `Authorization`, cookies, пароли qBittorrent/slskd/трекеров, ARL. В примерах — только имена переменных/пустые значения. Доступы трекеров — только `~/.config/ponify/accounts.env` (0600) и `~/.config/ponify/cookies/<tracker>.cookies.txt` (0600), не в `sources/`, манифест, логи, чат.
- **Прод — только чтение** без явной просьбы; `moyavds` — перегруженный прод, там ничего не разворачиваем; тестовый хост — `glebprod` (rootless Docker, `deploy`, порт 18080, restore-test 18087).
- **Не трогать хост-iptables/маршруты/VPN** на `glebprod`; перед/после изменений — контрольные точки (`ip route`, нормализованный `iptables-save` без счётчиков, `iptables -S`, статусы сервисов, старые сайты Caddy).
- **Git:** коммиты только по просьбе Алексея, сообщения по-русски, без AI-трейлеров, не пушить без просьбы. Репозиторий Ponify — git-репозиторий (`r4r1ty-tech/ponify`, ветка `main`); форки `app/` (`r4r1ty-tech/ponify-player`) и `app-linux/` (`r4r1ty-tech/ponify-linux`) — отдельные репозитории.
- **Ревьюер-гейт:** каждый исполнитель сдаёт результат ревьюеру; только после ACCEPT оркестратор/приёмка. Pending не выдавать за accepted.
- **Логи:** подробные, структурные, без секретов; Android — тег `Ponify` через Timber, Linux — тег `Ponify`/лог в `~/.local/state/ponify/app.log`, сервер — JSON в stderr/journald/docker logs.
- **AVD на этом хосте не стартует (SIGSEGV 139)** — Android-проверки через Tinydroid (`localhost:5555`); AVD-файлы не трогать.
