# 10. Открытые вопросы и как их решать

> **Статус:** Open (живой реестр; обновляется по мере решений; ревизия 2026-12-30 — учтены ACCEPT T2 v2, 413, O21-код, tools `--sources`, E2E, T11R spike, Linux P0, Android P0; T13R2 ACCEPT WITH FIXES)
> **Дата:** 2026-12-30
> **Основано на:** `docs/ADR-0003-pixelplayer.md`, `docs/ADR-0004-linux-player.md`, `docs/protocol.md` (§10 v2), `docs/pixelplayer-integration.md`, `docs/linux-player-integration.md`, `docs/downloader-in-apk.md` (ред. 2), `artifacts/vds-audit.md`, `artifacts/bootstrap-report.md`, `artifacts/pilot-10/report.md`, `sources/coverage.json`, `SOURCES.md`, `server/README.md` (T12-fix; 0.2.0, `import-album-completion`, фикс 413), `tools/README.md`, `docs/spec/08-DEV-WORKFLOW.md` §9.

## Оглавление

1. [Зачем этот документ](#зачем-этот-документ)
2. [Реестр открытых вопросов](#реестр-открытых-вопросов)
3. [Решения PM 2026-12-30](#решения-pm-2026-12-30)
4. [Шаблон принятия решения](#шаблон-принятия-решения)
5. [Правила: что считается решённым](#правила-что-считается-решённым)

## Зачем этот документ

Каждый открытый вопрос имеет владельца, варианты и срок/триггер решения. Это не «список пожеланий»: пока вопрос открыт, в коде/документах используется **дефолт** из таблицы, и он явно помечен. Решённые вопросы помечаются `resolved` и остаются в истории (со ссылкой на решение).

## Реестр открытых вопросов

| ID | Вопрос | Варианты | Текущий дефолт | Кто решает | Когда / триггер | Статус |
|---|---|---|---|---|---|---|
| **O1** | Что хранить на Pixel и сколько места: FLAC (25–35 ГБ), Opus-зеркало (4.4–6.5 ГБ), выборочно; где `trash/`/кэш | FLAC на всё / Opus-зеркало / FLAC для избранного + Opus для остального / только нужное | Аудио локально; докачка в `Music/Spotik` в формате источника; `trash/`/staging в `filesDir/spotik/` | Алексей | До массовой загрузки (фаза 7), после замера свободного места на Pixel | Open |
| **O2** | Seeding торрентов: полностью off или частично (ratio на RuTracker) | Строго off / ограниченная отдача / ratio только для RuTracker | **Off** (в T8 торрент остановлен и удалён вместе с файлами после копирования; qBittorrent pause after download; Android `pause()+remove(handle)`; отдачу во время загрузки можно только ограничить upload-limit) | Алексей | До первой массовой торрент-загрузки / при получении RuTracker-доступа | Open |
| **O3** | Доступы RuTracker / LosslessClub / NNM-Club: передать аккаунты и cookies | `~/.config/spotik/accounts.env` (0600) + cookies-файлы 0600; имена переменных/формат согласовать в `SOURCES.md`/README фетчера | Нет доступов; 79 треков `needs_account` (все Kunteynir: 41 lossless-тема, 38 unknown; **6** без публичного fallback, 73 с YouTube-fallback) | Алексей (передача), T7 (интеграция) | До массовой загрузки; после закрытия O2 | Open |
| **O4** | ~~Порт публикации контейнера: 18080 или 18087~~ | — | **Resolved:** боевой порт `127.0.0.1:18080:8787`; `18087` — только restore-test; `18088` — резерв. `docker-compose.yml`, `Caddyfile.player.snippet`, README приведены к 18080 (T12-fix) | T12/оркестратор | Закрыт в T12-fix / T13R | **Resolved** |
| **O5** | DNS AAAA `player.r4r1ty.fun`: запись `2a03:6f00:1::5c35:60df` не принадлежит `glebprod` (нет глобального IPv6) | Удалить AAAA у регистратора, дождаться TTL 600, проверить `dig @1.1.1.1/@8.8.8.8` | A уже `13.143.234.228`; **AAAA проверено — пусто**; precondition зафиксирован в `Caddyfile.player.snippet`; **перепроверить непосредственно перед включением Caddy/O9** | Алексей | Непосредственно перед включением Caddy-блока | **Проверено (пусто); перепроверить перед Caddy** |
| **O6** | ~~Подтверждение Linux-базы: Rustify после T11R или переключение на Looper~~ | **Resolved (T11R2):** ADR-0004 и план приняты — Rustify основной, Looper не нужен. **Практический spike T11R выполнен и ACCEPT (технический Go по ADR-0004):** desktop-сборка `-Prustify.loginHelper=false`, niri/XWayland, MPRIS, FLAC+Opus (pure-Rust `opus-pure 0.2.7`, 164 unsafe SIMD — нужен conformance/libopus-fallback до прода), `SpotikTheme`-прототип (M3E API CMP 1.13, light/dark/AMOLED, WCAG), `spotik-core` JVM (HLC, 8 векторов v1, контракт, 429/Retry-After, token-file 0600), CLI `--spotik-sync`, RPM; ограничения: Seek O(n), только Ogg Opus (не WebM), `duration_ms` None для Opus → crossfade/BPM, `spotik-core` прототип (seed-штампы, `trk_local_hash`, нет SQLite/outbox/KMP). **Linux P0 — ACCEPT, L2 — в работе**; формальный §13-чеклист Go не закрыт до MVP | Rustify основной | Ревьюер/Алексей — T11R ACCEPT | Фаза 4 | **Resolved (spike ACCEPT — технический Go; gates до MVP)** |
| **O7** | ~~Выбор библиотек встроенного загрузчика Android (T10)~~ | **Resolved: T10 ACCEPT (T10R5)** — NewPipeExtractor 0.27.2 + libtorrent4j 2.1.0-39 + строгий OkHttp + `media3-muxer` `OggMuxer` + TagLib/Media3 + Soulseek `needs_manual`; финальные правки `format_mismatch`/`size_mismatch`, `cancel(jobId)`, strict-sha для `format==""` | Реализация P8 — после P0–P7 | T10 закрыт | Закрыт | **Resolved** |
| **O8** | `album_completion` и ручные лайки в протоколе | **Resolved по контракту и серверу:** v2-поле Track `album_completion {album, album_artist, complete, expected_total, expected_track_ids}`, `protocol: 2` в `/healthz`, v1-fallback (`docs/protocol.md` §10, `03-DATA-AND-SYNC.md` §16); **сервер v2 ACCEPT в 0.2.0** (O20), клиентская БД Android — Room v1 сразу с `album_completion_json` (PM решение). Остаток: UI лайков/`update{contexts}` — в v1 LWW всего массива, UI делает read-modify-write (без union на сервере; конфликт-свободные per-context ops — только отдельным решением v2+) | v1-fallback для старых серверов: только импортированные 1745 треков, локальная таблица, не-лайкнутые — «нет в манифесте»/`needs_manual`; синглы 1/1 `album_completion=false`; сервер 0.2.0 ACCEPT (O20), деплой O9 | Алексей + архитектор | Серверная реализация — O20 (ACCEPT, 0.2.0); лайки — до P6/Linux UI | **Resolved (контракт + сервер)**; лайки — open |
| **O9** | Финальный деплой на `glebprod` (Docker, Caddy, бэкап, user timer) | Выполнить по runbook `04-SERVER-AND-DEPLOY.md` после согласования окна / отложить | **T12R3, T2 v2 (0.2.0) и фикс 413 — ACCEPT; деплой всё ещё не выполнялся** (только read-only аудит и файлы T12-fix); перед Caddy перепроверить AAAA (O5 — проверено пусто); импорт `catalog.jsonl` + `album-completion.jsonl` (42 альбома / 416 записей) | Алексей (согласование/окно) + root для Caddy | После решения O5 и окна низкой нагрузки | **Open (код/файлы приняты; деплой pending)** |
| **O10** | Выбор Android-раннера и наличие образа API 37 для `ACCESS_LOCAL_NETWORK` | **Факт:** AVD `Joty_API34` на этом хосте **не стартует** (SIGSEGV 139, emulator 36.6.11, и `swiftshader_indirect`, и `-gpu off`); рабочий раннер — **Tinydroid v0.11.5** (`localhost:5555`, arm64-v8a). Варианты: Tinydroid + unit-тест `LocalNetworkAccess` / починить/обновить emulator на другом хосте / найти образ API 37 | Tinydroid; AVD-файлы не трогать; API 37 образа нет | T9/Android-исполнитель, оркестратор | До релиза; `ACCESS_LOCAL_NETWORK` — unit-тест/API 37 позже | Open (AVD заблокирован хостом) |
| **O11** | Flatpak для Linux в MVP обязателен? | Достаточно RPM + AppImage, Flatpak отдельной задачей / сразу манифест | RPM/AppImage — цель; Flatpak опционален (внешний `spotik-fetcher` в песочнице — отдельное решение) | Алексей + T11R | До упаковки Linux (фаза 4) | Open |
| **O12** | Судьба чужих разделов Rustify (Spotify/YouTube/Drive/AI/радио/подкасты/Wear/веб) | **Реализовано по дефолту:** `spotikMode`/`SpotikUiPolicy` скрывает чужие разделы (O12 default); `CommandPalette`/`Visualizer` сохранены; глубоко не удалять до MVP (вырезание — отдельным форк-коммитом после MVP, если понадобится) | Скрыть флагом, глубоко не удалять (Linux P0 ACCEPT) | Алексей + T11R | При старте форка Rustify | **Resolved (default `spotikMode`; реализовано в P0)** |
| **O13** | Статусы ревью задач | **Все ключевые ревью приняты:** T1/T1R2, T7/T7R2, T9/T9R3, T10/T10R5, T11/T11R2, T11R spike (технический Go), T12/T12R3, T2-rate/T2R6, **T2 v2/O20, фикс 413, O21-код, tools `--sources`, E2E, Linux P0, Android P0** — ACCEPT; T13 — T13R2 ACCEPT WITH FIXES, правки внесены. Android P1–P4 — на финальной приёмке (ACCEPT WITH FIXES); Android P5–P6 и Linux L2 — в работе; P7–P8/P9 не начаты | Открыты только содержательные хвосты (O1–O3, O5, O9, O10, O11, O16, O17, O19, живые E2E, prod `spotik-core`, Linux UI/M3U/fetcher bridge/systemd/E2E, Android P5–P8/P9) | Оркестратор + ревьюеры | После T13R2 ACCEPT | **Resolved (статусы)** |
| **O14** | Расхождение покрытия apibay: 84 (`match_only.py`/legacy) vs 113 (`sources/coverage.json`, `sources/sources.jsonl`, `SOURCES.md`) | **Resolved:** `TORRENTS.md` обновлён (23:04): сверху баннер с актуальными 113/64 (511 файл-листов из 1372 раздач; 2 FLAC, 107 MP3 320, 2 MP3 192, 2 MP3 VBR0), «84 трека» оставлено как историческая оценка GLM; `SOURCES.md` называет каноническим 113/64 | Канонический источник — `sources/coverage.json`/`sources/sources.jsonl` (113/64) | T7/TORRENTS | Закрыт | **Resolved (задокументировано)** |
| **O15** | `SOURCES.md` и корневой `sources.jsonl` | **Resolved (T7-fix/T7R2 ACCEPT):** `SOURCES.md` есть (~27 КБ, правовой раздел/доступы L5, строгая проверка YouTube M1, аномалии/синглы M2); `sources/sources.jsonl` — 10 126 573 Б (канон, `generated_at 19:03:18Z`), `sources/coverage.json` — 441 917 Б; корневой `sources.jsonl` — 10 126 573 Б, **байт-в-байт равен** `sources/sources.jsonl` (sha256 `795a25a8…`); `sources/scripts/` и `sources/work/` в репозитории; `sources/legacy_other_agent_sources.jsonl` (1 657 111 Б) сохранён | Канонический вывод — `sources/sources.jsonl` + `sources/coverage.json` (корневой идентичен) | T7 | Закрыт (T7-fix ACCEPT) | **Resolved** |
| **O16** | Формат интеграции Linux `spotik-core` с `spotik-fetcher`: фетчер читает `manifest-snapshot.jsonl`/`/v1/snapshot` (не SQLite) | Генерировать `snapshot.jsonl`/`wanted.json` из `spotik-core` и передавать `--snapshot` / запускать `spotik-fetcher --server ... --token-file ...` (для tombstone-клиентов — `include_deleted=1`) / научить фетчер читать `spotik.sqlite` | Внешний `spotik-fetcher` по `--snapshot`/`--server`; формат согласовать в T11R; формат `--wanted`/интеграция с `spotik.sqlite` — не реализованы (Linux P0 ACCEPT, L2 в работе; bridge впереди) | T11R/исполнитель Linux + ревьюер | До интеграции докачки на Linux | **Open (актуально)** |
| **O17** | Публичный `/healthz` раскрывает `version`, `max_seq` (в v2 — ещё `protocol`/`features`) | Оставить (осознанный риск теста) / ограничить Caddy-матчером/авторизацией / оставить только `status` | Оставить как есть на тесте | Алексей/T12 | После первого деплоя, при желании | Open (низкий приоритет) |
| **O18** | ~~Статус T2-rate~~ | — | **Resolved:** rate limiting принят — **T2-rate / T2R6 ACCEPT** (код `ratelimit.go`/тесты, README/`protocol.md` §6.6, 60/min IP + 300/min device, XFF только trusted proxies); подтверждено ревью T13R | Ревьюер | Закрыт | **Resolved (Accepted)** |
| **O19** | Путь конфига `spotik-fetcher`: `~/.config/spotik-fetcher/config.json` (README фетчера) vs `~/.config/spotik/fetcher.json` (план Linux) | Оставить путь фетчера `~/.config/spotik-fetcher/` и сослаться в Linux-доке | `~/.config/spotik-fetcher/config.json` | T11R + документация | При интеграции Linux | Open (низкий) |
| **O20** | **Сервер v2 / `import-album-completion`** (`album_completion`, расширенные поля, `trk_<ulid>`, `protocol: 2`) | **Resolved — ACCEPT (сервер `spotik-syncd` 0.2.0):** (1) команда `import-album-completion` (`album_artist/track_no/disc_no/path/format/size_bytes/sha256/source/alt_sources`, `contexts:["album_complete"]`, `trk_<ulid>`, ISRC-нормализация; `import-catalog` остаётся строго v1); (2) валидатор/редьюсер/снимок v2 с полем `album_completion`; (3) `"protocol": 2` и `"features": ["album_completion"]` в `/healthz`; (4) `docs/protocol-test-vectors-v2.json` (`version: 2`, 11 кейсов) + Go/Python-тесты, v1-векторы не изменены; (5) схема БД не меняется (payload JSON, у старых `album_completion: null`, бэкап, откат только без v2-операций); клиентская БД Android — Room v1 сразу с `album_completion_json`, миграция 1→2 не нужна (PM решение); (6) `tools/build_album_completion.py` + `album-completion.jsonl` (42 альбома: 292 update + 124 add = 416; 8 аномалий Deezer по `--include-anomalies`; 444 сингла исключены; 2 warning MUSIC 35/30, Title Tk 4/3; `--strict`/`--dry-run`/`--stats-json`/`--missing-file`/`--album-artist-overrides`/`--with-search-recipes`); детерминированный `op_id="album-completion:<track_id>:<sha16>"`, ULID 26 Crockford для без-ISRC; **синглы 1/1 (`single_track_album=true`, `album_completion=false`) не считать полными альбомами**; T7-fix дал 494 flagged = 50 многотрековых (42 + 8 аномалий Deezer) + 444 сингла; `go test`/`-race` зелёные, pytest 78 (сейчас 96 после tools `--sources`) | В 0.2.0: поле `album_completion` в `add`/`update`/снимке, `import-album-completion`, `protocol: 2`/`features`, `import-catalog` строго v1; деплой на `glebprod` — O9 (pending). Историческое (до 0.2.0): сервер v1 отвечал `400 invalid_op` на поле, не принимал расширенные поля/`trk_<ulid>`, команды не было; клиенты в v1-fallback | Алексей/ревьюер + серверный исполнитель | После ACCEPT: деплой O9 | **Resolved (ACCEPT сервера 0.2.0; деплой O9 остаётся open)** |
| **O21** | Что доработать перед массовой загрузкой по итогам T8 | **Код ACCEPT:** (а) `youtube.proxy` + `SPOTIK_YOUTUBE_PROXY` (валидация схем `socks5`/`socks5h`/`http`/`https`, маскировка секретов/значения в логах) и/или рецепт `soundcloud` через yt-dlp (валидация `url` `soundcloud.com`/`query` → `scsearch1:`, lossy-only, `isLossyOnlyRecipeType`); (б) qBittorrent: add-running → ожидание filelist (`qbt.metadata_timeout` 2m) → stop → `filePrio` → start; существующие торренты (завершённые/остановленные) корректно; очистка при ошибках/рестарте через state (`torrent_hash`/`cleanup_hash`); seeding off по умолчанию (stop после импорта при `delete_after_import=false`, delete при true); `.torrent`-URL без infohash — `ListHashes`/неоднозначность/удаление нового; единый `IsLosslessFormat` (+wave/wavpack); (в) герметичные тесты зелёные. **Остаётся:** живой E2E `spotik-fetcher` (реальные аккаунты/торрент-API), аккаунты O3, seeding O2; живые загрузки в T8 шли вручную/скриптами | Только по команде Алексея (ночью); до этого — живые E2E/аккаунты | T8/T4 + оркестратор | До массовой загрузки | **Код ACCEPT (O21); live E2E/O2/O3 — open** |

> Если вопрос не в этом списке, но влияет на архитектуру/безопасность/сроки — сначала добавить сюда (ID `O22+`), затем решать.

## Решения PM 2026-12-30

Зафиксированы архитектурные решения PM (повторяют/уточняют `02-DECISIONS.md`, `03-DATA-AND-SYNC.md`, `04-SERVER-AND-DEPLOY.md`, `05-ANDROID-APP.md`, `06-LINUX-APP.md`, ADR-0003/0004):

| # | Решение | Последствия / ссылка |
|---|---|---|
| а | **Android Room `SpotikDatabase` стартует с v1 сразу с `album_completion_json`; миграция 1→2 не нужна** (БД новая, сервер v2 0.2.0 уже есть) | `03-DATA-AND-SYNC.md` §12/§16, `05-ANDROID-APP.md` §6; убирает лишнюю миграцию/`androidTest`-тест 1→2 |
| б | **Точные per-field клоки на клиенте:** после первого синка `snapshot?include_deleted=1` выполнять replay ops `GET /v1/ops?since=0` (пагинация до `has_more=false`) и восстанавливать `spotik_field_clocks` по тройке `(ts, device_id, op_id)`; протокол не меняется; при недоступности replay — fallback seeded-клоки с warn | `03-DATA-AND-SYNC.md` §11/§12, `05-ANDROID-APP.md` §7; сервер уже отдаёт полный op-log с `since=0` |
| в | **413 bounded drain:** при oversize-теле (`Content-Length > 1 MiB`) — ограниченный drain до `4*MaxBodyBytes` с read deadline 1s и/или `Connection: close`; chunked — drain; `413 payload_too_large` доставляется стабильно без RST; тесты на реальном сервере | `04-SERVER-AND-DEPLOY.md` §4, `03-DATA-AND-SYNC.md` §8; ACCEPT |
| г | **Имена/ID Linux:** имя **Spotik Linux**; app-id/desktop/MPRIS/keyring SERVICE **`fun.r4r1ty.spotik`**; RPM/package **`spotik-linux`**; данные **`~/.local/share/spotik`**, конфиг/секреты **`~/.config/spotik`** (token fallback 0600), состояние **`~/.local/state/spotik`**; Kotlin namespace `com.varuna.rustify.*` сохранён (WM_CLASS — остаточный риск) | `06-LINUX-APP.md`, Linux P0 ACCEPT |
| д | **Android P0:** апдейтер удалён полностью (`data/update`, manifest permission/receiver/service, UI/настройки/тесты); namespace `com.pixel.player` оставлен | `05-ANDROID-APP.md` §4; `applicationId=fun.r4r1ty.player`, `app_name=r4r1ty.player` |
| е | **O5 (AAAA `player.r4r1ty.fun`):** проверено — запись пуста; **перепроверить перед Caddy/O9** | O5 в таблице выше, `04-SERVER-AND-DEPLOY.md` §12 |

## Шаблон принятия решения

Скопировать в `10-OPEN-QUESTIONS.md` (или в новый ADR, если решение архитектурное):

```markdown
### O<N>. <Краткий вопрос>

- **Дата решения:** YYYY-MM-DD
- **Кто решил:** Алексей / ревьюер / оркестратор
- **Контекст:** почему возник вопрос, какие факты/цифры известны (ссылки на файлы).
- **Варианты:**
  1. … (плюсы/минусы, стоимость, риски)
  2. …
  3. …
- **Решение:** выбранный вариант, одной фразой.
- **Последствия:** что меняется в коде/документах/инфраструктуре; какие задачи/файлы затронуты; нужны ли миграции/пересчёт данных.
- **Проверка:** как убедимся, что решение внедрено (тест/команда/артефакт).
- **Статус:** resolved (перенесено в 02-DECISIONS.md / ADR-000N).
```

Для архитектурных решений дополнительно:

1. Создать/обновить `docs/ADR-000N-<тема>.md` (контекст, факты, решение, последствия, критерии spike, связанные документы).
2. Обновить статус старого ADR (`superseded`/`rejected, fallback …`).
3. Сослаться на ADR из `02-DECISIONS.md` и `CHANGELOG.md`.
4. Если меняется контракт — обновить `docs/protocol.md` + `docs/protocol-test-vectors.json` (и v2-векторы) + тесты всех клиентов (после ACCEPT).

## Правила: что считается решённым

- Вопрос считается **решённым**, только если есть запись с датой, автором, выбранным вариантом и последствиями; устное «вроде решили» — не решение.
- До решения действует **дефолт** из таблицы; он должен быть одинаково отражён в коде/документах/тестах.
- Решение, меняющее принятый ADR/протокол, не применяется в коде до **ACCEPT ревьюера** (правило ревьюер-гейта, `08-DEV-WORKFLOW.md`).
- Решённые вопросы не удаляются из истории: строка помечается `resolved` и переносится в `02-DECISIONS.md` (или ADR) со ссылкой.
- Открытые вопросы пересматриваются на каждом этапе приёмки (фазы 0–7, `09-ROADMAP-AND-TASKS.md`).
