# 07. Докачка, источники и доверие

> **Статус:** политика источников — **Accepted** (решения Алексея Q17–Q20); **T7 / T7-fix — ACCEPT (T7R2)** + **lossless-обогащение 2026-12-30**: `sources/sources.jsonl`, `sources/coverage.json` (`generated_at 2026-12-30T14:03:59Z`), `SOURCES.md`, `TORRENTS.md`; **lossless 638** (FLAC 579, ALAC 55, WAV 4; `lossless_torrent` 623 + `lossless_other` 15), lossy 1039 (youtube 1022, lossy_torrent 17), needs_account 8 (Kunteynir, все с YouTube-fallback), unresolved 60; источники: RuTracker/NNM (+541 новых lossless; 615 треков/265 раздач), apibay (+14), Internet Archive (+15 http, `lossless_other`; 136 матчей); **T8** (пилот-10) — **ACCEPT**; **T10** — **ACCEPT (T10R5)**; **сервер 0.3.0 (`artwork_url`/`lyrics`, O22) и 0.2.0 (`album_completion`, O20) — ACCEPT и задеплоены на `glebprod`** (`https://player.r4r1ty.fun`, `max_seq` 5754; O9 resolved); каталог обогащён: `artwork_url` 1663 (1636 Deezer + 27 iTunes), `lyrics` 1223/1745 (LRCLIB 1212, lyrics.ovh 11; high 1206/medium 5/low 12; не найдено 520, instrumental 2, ошибок 0); **O21 — код `ponify-fetcher` ACCEPT** (включая `internal/tagwriter` для тегов/обложек/lyrics: ffmetadata через ffmpeg, атомарно, `tagging.*`, ошибки не валят импорт); **`tools/build_manifest.py --sources sources.jsonl` — ACCEPT** (96 pytest сейчас 123, Go-overlay compat; рецепты: youtube 1030, torrent 640, http 15, без source 60; alt_sources 3061 = soulseek 1745/torrent 674/youtube 642); **E2E сервер+2 клиента — ACCEPT** (`scripts/e2e.sh`, PASS=51); **Android P0–P7 + ребрендинг + artwork/lyrics — ACCEPT** (P8/P9 не начаты); **Linux L3 + artwork/lyrics — ACCEPT** (`scripts/linux-e2e.sh`, PASS=36 на сервере 0.3.0, schema 3); E2E-тестеры 6/6 — PASS. Живой E2E фетчера, аккаунты O3 и seeding O2 остаются открытыми; массовая загрузка аудио не запускалась (по указанию Алексея — только манифест).
> **Дата:** 2026-12-30
> **Основано на:** `sources/coverage.json` (`generated_at: 2026-12-30T14:03:59Z`), `sources/sources.jsonl` (1745 строк), `SOURCES.md`, `sources/scripts/`, `sources/work/`, `TORRENTS.md`, `artifacts/pilot-10/report.md`, `artifacts/pilot-10/verify/*.json`, `artifacts/lossless-search-20261230-111734/REPORT.md`, `artifacts/lossless-apibay-20261230-111902/REPORT.md`, `artifacts/lossless-archiveorg-20261230-111917/REPORT.md`, `artifacts/lossless-other-20261230-151811/REPORT.md`, `artifacts/lossless-merge-20261230-180025/REPORT.md`, `artifacts/deploy-0.3.0-20261230T142913Z/desired-stats.json`, `artifacts/lyrics-fetch-20261230-173803/stats.json`, `artifacts/artwork-server-20261230-173704/report.md`, `sources.jsonl` (корень = `sources/sources.jsonl`, sha256 `795a25a8…`), `docs/downloader-in-apk.md` (ред. 2 + T10-fix4), `fetcher/README.md`, `tools/README.md`, `docs/protocol.md` §10–§11, `docs/pixelplayer-integration.md` §3.8, `docs/spec/08-DEV-WORKFLOW.md` §9.

## Оглавление

1. [Зачем этот документ](#зачем-этот-документ)
2. [Политика источников и доверия](#политика-источников-и-доверия)
3. [Файлы T7 и их размеры](#файлы-t7-и-их-размеры)
4. [Покрытие каталога (актуальные цифры T7)](#покрытие-каталога-актуальные-цифры-t7)
5. [Правила выбора и проверки трека](#правила-выбора-и-проверки-трека)
6. [Торренты: выборочная загрузка и seeding](#торренты-выборочная-загрузка-и-seeding)
7. [Правило альбомов >50% и `album_completion`](#правило-альбомов-50-и-album_completion)
8. [Аккаунты трекеров и cookies](#аккаунты-трекеров-и-cookies)
9. [Инструменты: qBittorrent, yt-dlp, slskd, beets, verify_audio](#инструменты-qbittorrent-yt-dlp-slskd-beets-verify_audio)
10. [Как работает `ponify-fetcher`](#как-работает-ponify-fetcher)
11. [Встроенный загрузчик Android (T10, ACCEPT)](#встроенный-загрузчик-android-t10-accept)
12. [Пилот-10 (T8, ACCEPT) и массовая загрузка](#пилот-10-t8-accept-и-массовая-загрузка)
13. [Объём, вес и кэш](#объём-вес-и-кэш)
14. [Правовые риски и ограничения](#правовые-риски-и-ограничения)
15. [Открытые вопросы по источникам](#открытые-вопросы-по-источникам)

## Зачем этот документ

Аудио на VDS не хранится: каждое устройство докачивает недостающие треки по рецептам `source`/`alt_sources`. Здесь зафиксировано: какие источники приоритетны, как проверяется качество/подлинность файла, что делать с альбомами, торрентами, аккаунтами и правовыми рисками, где лежат данные T7/T8 и что ещё открыто.

## Политика источников и доверия

1. **FLAC (lossless) в приоритете; lossy — только осознанный fallback с честной пометкой** (`quality` в `sources/sources.jsonl` — только `lossless`/`lossy`; конкретный кодек/битрейт — в `codec`/`bit_rate`/`quality_detail`; в пилоте — `verify`). Не выдавать lossy за lossless. В протоколе `Track` верхнеуровневого поля `lossy`/`quality` **нет** (только `source.quality`/`alt_sources[].quality` внутри рецептов); `lossy` — локальная пометка, в ops/манифест не пишется (сервер отвергнет `400 invalid_op`).
2. **Trust ranking (по убыванию доверия; детально — `SOURCES.md`):**
   1. **RuTracker / LosslessClub FLAC/ALAC** (приватный lossless, аккаунт/VPN; trust 0.84–0.94, подтверждённые темы Kunteynir);
   2. **Soulseek FLAC** (search-only, trust 0.32; `slskd` на Linux, Seeker вручную на Android);
   3. **apibay FLAC/ALAC** (0.84–0.86) и **apibay MP3 320/VBR0/256/192/unknown** (0.72/0.65/0.58/0.48/0.50);
   4. **YouTube/Opus ~128–160k** (verified 0.38–0.46; unverified 0.20; query 0.15);
   5. Поиск RuTracker/LosslessClub/NNM под аккаунтом (0.25–0.30, только запрос);
   6. Deezer — trust 0.0, **только метаданные** (`role: "metadata"`, `downloadable: false`; 1733/1745 ISRC; без ARL полный трек недоступен).
   - Поправки для торрентов: сиды ≥10 +0.06, ≥3 +0.04, ≥1 +0.02, 0 сидов −0.20; точное совпадение названия +0.02; альбом +0.03; оценка длительности MP3 320 по размеру ±6 с +0.03, >25 с −0.12; неоднозначность файла −0.04; битрейт вне 64–420 kbps −0.15. `confidence`: `high` при trust ≥0.68 и seeders >0, `medium` ≥0.42, иначе `low`.
3. **Проверка длительности ±3 с** против `duration_ms` (допуск `verify.duration_tolerance_ms = 3000`), формата/кодека, `flac -t` для FLAC, полное декодирование `ffmpeg -v error -nostdin -i FILE -f null -`, `sha256`, `size_bytes`, ISRC из тегов (если задан). При несовпадении — следующая альтернатива (`alt_sources`), затем `needs_manual`/`failed` с backoff.
4. **Метаданные — из каталога Spotify CSV** (`catalog.jsonl`), не из автотеггинга: MusicBrainz не знает андеграунд; `beets` импортировать с `autotag: no` (помнить: `beet import -C` не отключает move — нужен ещё `-M`).
5. **Рецепты без секретов:** в `source`/`alt_sources` запрещены ключи `cookie`, `token`, `authorization`, `password`, `secret`, `session`, `arl`; никаких подписанных URL с секретами; лимиты протокола: рецепт ≤65536 байт, `alt_sources` ≤64 записей и суммарно ≤65536 байт JSON, вложенность ≤8.
6. **Массовая загрузка — только по команде Алексея (ночью)**; пилот-10 завершён и принят (T8 ACCEPT).
7. **Seeding off по умолчанию** (открытый вопрос O2): после готовности нужного файла — пауза/удаление торрента; полностью запретить отдачу во время загрузки нельзя (только ограничивать upload-limit; предупреждение в UI).

## Файлы T7 и их размеры

| Файл | Размер / содержимое | Статус |
|---|---|---|
| `sources/sources.jsonl` | **10 126 573 Б**, 1745 строк (одна на трек): `id, isrc, title, artists, album, release_date, duration_ms, spotify_track_id, spotify_uri, coverage_class, coverage_detail, quality, needs_account, unresolved, needs_manual, has_public_fallback, best_candidate, candidates[], album_download, recommendation, notes, merged_from` | Канонический вывод T7-fix |
| `sources/coverage.json` | **441 917 Б**, `generated_at: 2026-12-29T19:03:18Z`, `catalog_tracks: 1745`; ключи `data_sources, coverage, torrents, accounts, albums, unresolved_tracks, needs_account_tracks, by_artist, by_album, top_uncovered_artists, issues` | Каноническая сводка T7-fix |
| `SOURCES.md` | **~27 КБ**, описание файлов, покрытия, строгой проверки YouTube (M1), trust, правила >50% (M2, аномалии/синглы), аккаунтов, правовых рисков и хранения доступов (L5), воспроизводимости | Есть, актуален (T7-fix) |
| `sources.jsonl` (корень) | **10 126 573 Б** — **байт-в-байт та же карта**, что `sources/sources.jsonl` (sha256 `795a25a8…`), 1745 строк, в каждой `merged_from` со ссылкой на legacy | Идентичен `sources/sources.jsonl` |
| `sources/legacy_other_agent_sources.jsonl` | **1 657 111 Б** (старая карта другого агента: `primary`/`sources`, 84 трека apibay) | Сохранён как legacy для сверки |
| `sources/scripts/` | Скрипты сборки/обновления (`build_sources.py` — офлайн-пересборка витрины, `match_v2.py`, `yt_*.py`, `fetch_deezer_meta_fast.py`, `fix_albums.py`, `fetch_new_filelists.py`, `README.md`) | В репозитории (T7-fix) |
| `sources/work/` | Сырые входные данные для офлайн-пересборки (`apibay_files*.jsonl`, `deezer_*`, `youtube_hits*`, `matches_v2.json`, `torrent_hits.jsonl`, `artist_stats.json`) | В репозитории (T7-fix) |

`best_candidate` в актуальной схеме — **объект или `null`** (не строка): например `{type, provider, video_id, url, query, title, channel, duration_s, delta_ms, duration_ok_3s, title_ratio, quality, lossless, trust, confidence, found, needs_account, search_only, method, note}`; для unresolved — `null`.

## Покрытие каталога (актуальные цифры T7 + lossless-обогащение 2026-12-30)

Источник: `sources/coverage.json` (**`generated_at 2026-12-30T14:03:59Z`**) и `sources/sources.jsonl` (1745 строк). Файл пересчитан после lossless-обогащения (RuTracker/NNM, apibay, Internet Archive; `artifacts/lossless-*/REPORT.md`); старые значения (`lossless 2/609`, `lossy 1522`, `unresolved 142`, `needs_account 79` и т.п.) не использовать.

### Классы покрытия

| Метрика | Треков | Доля | Комментарий |
|---|---:|---:|---|
| Всего треков | **1745** | 100% | `catalog_tracks` |
| `lossless` | **638** | 36.6% | лучшее качество: FLAC **579**, ALAC **55**, WAV **4**; `by_detail`: `lossless_torrent` **623** (RuTracker/NNM/apibay) + `lossless_other` **15** (Internet Archive, http) |
| `lossy` | **1039** | 59.5% | `youtube_verified` **1022** (Opus ~128–160k) + `lossy_torrent` **17** (mp3_320 12, mp3_vbr0 4, mp3_160 1) |
| `needs_account` | **8** | 0.5% | все 8 — Kunteynir (качество неизвестно: `unknown (дискография, 8 альбомов; проверить после входа)`); у всех **8** есть подтверждённый YouTube-fallback, без публичного fallback — **0** |
| `unresolved` | **60** | 3.4% | нет подтверждённого публичного или аккаунтного источника; у 27 есть неподтверждённый YouTube-кандидат |
| `needs_manual` | **60** | — | все 60 — `unresolved` |
| `needs_account_only_no_public_fallback` | **0** | — | публичный fallback есть у всех needs_account |
| `with_public_found_source` | **1677** | 96.1% | 638 lossless + 1022 YouTube + 17 lossy-torrent |
| `with_torrent_match` | **644** | 36.9% | треков с torrent-матчем в `candidates`/`alt_sources` (лучший рецепт `torrent` — 640; RuTracker/NNM/apibay) |
| `with_http_archiveorg_match` | **136** | 7.8% | studio-матчи Internet Archive (из них 15 стали лучше лучшим `http`-источником, `lossless_other`) |
| `with_youtube_verified` | **1672** | 95.8% | строгий критерий: `duration |Δ| ≤ 3000 мс` **И** `title_ratio ≥ 0.5`; без подтверждённого видео 73 = 36 неподтверждённых кандидатов + 37 без видеокандидата |
| `with_youtube_unverified_candidate` / `unresolved_with_unverified_youtube` | 36 / 27 | — | неподтверждённые кандидаты: `search_only=true`, `found=false`, `verified=false`, `confidence=low`, `trust=0.20`, `mismatch_reasons[]` |
| `with_deezer_metadata` | **1733** | 99.3% | ISRC не найден у 12 |
| `with_soulseek_query` / `with_account_search_query` | 1745 / 1745 | 100% | поисковые запросы есть для всех |

> `has_public_fallback: true` в строках `sources/sources.jsonl` — 1685 (1677 подтверждённых публичных + 8 `needs_account` с подтверждённым YouTube); `with_public_found_source` в `coverage.json` — **1677**.

### `by_detail` / `by_quality`

| `coverage_detail` | Треков | `quality` (лучший) |
|---|---:|---|
| `youtube_verified` | **1022** | `opus_128_160` |
| `lossless_torrent` | **623** | `flac` 568, `alac` 55 |
| `lossy_torrent` | **17** | `mp3_320` 12, `mp3_vbr0` 4, `mp3_160` 1 |
| `needs_account_topic` | **8** | `unknown (дискография, 8 альбомов; проверить после входа)` |
| `lossless_other` | **15** | `flac` 11, `wav` 4 (Internet Archive, http) |
| `unresolved` | **60** | `none` |

### `best_candidate` по типам (актуальная схема)

| `best_candidate` | Треков | Качество |
|---|---:|---|
| `youtube` (verified) | **1022** | `opus_128_160` |
| `torrent` | **640** | `flac` 568, `alac` 55, `mp3_320` 12, `mp3_vbr0` 4, `mp3_160` 1 |
| `http` (archive.org) | **15** | `flac` 11, `wav` 4 |
| `rutracker` | **8** | `unknown (дискография, 8 альбомов; проверить после входа)` |
| `null` (объект отсутствует) | **60** | unresolved (у 27 из них неподтверждённый YouTube-кандидат лежит в `candidates[]`, не в `best_candidate`) |

**Рецепты в манифесте (`build_manifest.py --sources sources.jsonl`):** `source` — youtube **1030** (1022 verified + 8 YouTube-fallback для `needs_account` Kunteynir), torrent **640**, http **15**, без source **60**; `alt_sources` **3061** (soulseek 1745, torrent 674, youtube 642). Сверка: `artifacts/deploy-0.3.0-20261230T142913Z/desired-stats.json`.

### Источники (`data_sources`) и проблемы (`issues`)

| Источник | Факты |
|---|---|
| **RuTracker / NNM-Club** | `artifacts/lossless-search-20261230-111734/REPORT.md`: поиск 452 артиста (1397 запросов, 10187 тем, 3583 lossless-темы, 925 `.torrent`), **+541** новых lossless (240 RuTracker + 11 NNM раздач FLAC/ALAC; было 74 трека / 14 раздач → 615 треков / 265 раздач в `tracker_matches.json`); доступы/аккаунты остаются O3-хвостом (файл-листы брались из `.torrent` без входа). |
| **apibay (TPB)** | `artifacts/lossless-apibay-20261230-111902/REPORT.md`: lossless-скан (287 раздач, 1612 кандидатов, 61 раздача / 90 треков с lossless), **+14** новых lossless сверх уже имевшихся; в манифесте apibay-треки входят в `torrent` (lossy mp3 и lossless). |
| **Internet Archive** | `artifacts/lossless-archiveorg-20261230-111917/REPORT.md`: 7931 item просмотрено, 524 metadata, 7064 lossless-файла; **136** studio-треков (`matched_tracks`), из них **+15** новых `lossless_other` (http); live/demo/bootleg исключены из `matched_tracks`. |
| **Прочие площадки** | `artifacts/lossless-other-20261230-151811/REPORT.md`: Bandcamp — 195 треков / 60 релизов / 315 lossless-офферов (FLAC), но всё платно (checkout) и в карту источников не добавлялось; Muzofond/FMA/Jamendo/Audius/Soulseek/Deezer ARL — 0 lossless (нет доступа/только MP3). |
| **Deezer** | ISRC-метаданные у **1733**, не у 12; `total_tracks` известен у 1032 из 1106; **обложки**: `tools/fetch_artwork.py` проставил `artwork_url` у **1663** (1636 Deezer `cdn-images.dzcdn.net` + 27 iTunes `is1-ssl.mzstatic.com`), null 82. |
| **lyrics** | `tools/fetch_lyrics.py`: **1223** из 1745 (70.1%) — LRCLIB 1212, lyrics.ovh 11; confidence high 1206/medium 5/low 12; не найдено 520, instrumental 2, ошибок 0 (`artifacts/lyrics-fetch-20261230-173803/stats.json`). |
| **YouTube** | строго подтверждено **1672** (95.8%), неподтверждённый кандидат — 36, без видеокандидата — 37; критерий verified: `duration_ok_3s` (`|Δ| ≤ 3000 мс`) **и** `title_ratio ≥ 0.5`; методы: `youtube_innertube_api` и `yt-dlp ytsearch`. |
| **LosslessClub / NNM** | поисковые кандидаты `needs_account: true` есть у всех 1745 (гостевой поиск 404/пуст); доступы не переданы; логиниться не пытались. |
| **Soulseek** | поисковый запрос есть у всех 1745; search-only кандидат (не подтверждён без slskd/Seeker); `manual_android: true`. |
| **SoundCloud/HTTP** | в фетчере рецепт `soundcloud` поддержан (O21, код ACCEPT) — `url`/`query`→`scsearch1:`, lossy-only; http-рецепты — 15 archive.org. |

Топ `unresolved` (60) — см. `SOURCES.md`/`coverage.json`; у 27 из них есть неподтверждённый YouTube-кандидат; Kunteynir 8/8 — `needs_account` (с YouTube-fallback). Бывшие 142 `unresolved` сокращены lossless-поиском до 60. `by_artist` — **456** первичных артистов, `by_album` — ровно **1106** групп (220 многотрековых, 886 однотрековых). Массовая загрузка аудио не запускалась (по указанию Алексея — только манифест).

## Правила выбора и проверки трека

Порядок для каждого трека (реализовано в `ponify-fetcher` для Linux; Android — по тем же правилам, контракт `RecipeDto` 1:1 с `fetcher/internal/model/model.go`):

1. Взять рецепты из `source`, затем `alt_sources` по порядку.
2. Исполнить: `torrent` → qBittorrent (Linux) / libtorrent4j (Android); `youtube`/`soundcloud` → yt-dlp (Linux) / NewPipeExtractor (Android); `soulseek` → slskd REST (Linux) / `needs_manual` (Android); `http` → net/http/OkHttp с Range; `manual`/неизвестный → `NeedsManual`.
3. Проверить файл (`tools/verify_audio.py` / `SpotikAudioVerifier`):
   - существует, регулярный, непустой;
   - `ffprobe`/TagLib: аудиопоток, кодек, sample_rate, channels, bits, длительность;
   - `|duration_ms − ожидаемая| ≤ 3000 мс` (включительно);
   - при заданном `format` — фактический формат/кодек соответствует (`flac`, `mp3`, `opus`, `aac`, `m4a`→aac/alac, `ogg`→vorbis/opus, `wav`, …);
   - при заданном `sha256` — совпадает (отключается `verify.ignore_manifest_sha256: true`); при заданном `size_bytes` — размер совпадает;
   - FLAC → `flac -t`; все → полное декодирование `ffmpeg -f null -`;
   - `sha256`/размер/признак `lossy`; если рецепт обещает lossless, а кодек lossy — отказ; если `format` пуст, а `track.source.quality` обещает lossless, fallback на lossy-альтернативу отклоняется `ManualError`.
4. При ошибке/несовпадении — следующий рецепт; при исчерпании — `needs_manual`/`failed` + backoff (`attempts`, `next_retry_at`), идемпотентность по `(track_id, sha256)`.
5. Импорт: `incoming`/staging → `library/<path>` атомарно (rename; при `EXDEV` — копия `.import-*.tmp` + fsync + rename + удаление исходника), проверка выхода за библиотеку/симлинков; путь из манифеста (если пуст — вывести по метаданным: `<album_artist|artists>/<album>/<NN - ><title>.<ext>`), санитизация NFC/запрещённые символы.
6. Записать результат: в `ponify-fetcher` — state JSON (`path`, `sha256`, `size_bytes`, `mtime`, `codec`, `sample_rate`, `channels`, `bits`, `duration_ms`, `lossy`, `source_type`, `done_at`); **op-log пишет синк-клиент/приложение**, не фетчер (`add/update` с `path`, `sha256`, `size_bytes`, `format`).

Для `yt-dlp` (общий раннер для `youtube` и `soundcloud`): `yt-dlp -x --audio-format opus --audio-quality 0 -f bestaudio/best --no-playlist --no-progress -o <workdir>/%(id)s.%(ext)s --print after_move:filepath [--proxy <value>] [<youtube.args>] -- <url>`; `quality` рецепта переопределяет формат/качество; lossless-форматы/качество для YouTube и SoundCloud запрещены (`needs_manual`/следующая альтернатива), результат всегда `lossy=true`; отрицательный quality отклоняется; `soundcloud` принимает `url` `http(s)://soundcloud.com/...` или `query` → `scsearch1:`; прокси — `youtube.proxy`/`PONIFY_YOUTUBE_PROXY` (схемы `socks5`/`socks5h`/`http`/`https`, валидация при загрузке конфига; значение и userinfo не логируются — только `proxy=on/off`, маскируются в ошибках); актуальный yt-dlp (2026.12.12+), JS-рантайм (Deno/Node), PO-token-провайдер (`bgutil-ytdlp-pot-provider`); локальный yt-dlp 2026.08.19 устарел; URL без query/userinfo в логах.

## Торренты: выборочная загрузка и seeding

**Linux (`ponify-fetcher` → qBittorrent Web API v2):**

- вход с cookie-jar, повторный логин при 403; существующий торрент по хешу переиспользуется; завершённый (`progress ≥ 0.9999`) существующий торрент не перезапускается только если выбранный файл скачан (`progress ≥ 0.9999`) и лежит на диске; иначе (`файла нет`/`priority=0`/`progress<1`) — `stop → filePrio → start`, а при отсутствии файла после перезапуска завершённого торрента — быстрая ошибка без ожидания `qbt.timeout`; остановленный/без файлов — стартует и ждёт filelist, затем при необходимости `stop → filePrio → start`;
- новый торрент добавляется в qBittorrent **запущенным** (`paused=false`, `stopped=false`): в qBittorrent 5.2.4 магнит, добавленный `paused=true`/`stopped=true`, навсегда остаётся в `stoppedDL` и не получает метаданные; файлы ждутся опросом `Files`/`Info` с таймаутом `qbt.metadata_timeout` (по умолчанию 2m, >0); затем `stop` и ожидание `pausedDL/pausedUP` (4.x) или `stoppedDL/stoppedUP` (5.x), `filePrio=0` ненужным, `filePrio=1` выбранному, затем `start`; при таймауте/ошибке ожидания метаданных (или `Info`/`ListHashes` после `add`) — `stop`, только что добавленный торрент удаляется с файлами (`deleteFiles=true`), существующий остаётся остановленным (если хеш известен/найден; иначе ошибка логируется);
- `.torrent`-URL без `infohash`: qBittorrent добавляет асинхронно, поэтому `ListHashes` опрашивается до `qbt.metadata_timeout` в ожидании ровно одного нового хеша; несколько новых — ошибка неоднозначности без удаления чужих; при ошибке/таймауте найденный хеш останавливается и удаляется (`deleteFiles=true`), если найден; найденный хеш запоминается в state (`torrent_hash`) и переиспользуется повторным `Fetch`/`Cleanup` после рестарта;
- выбор файла: по `files[]` (точное имя/базовое имя case-insensitive, подстрока, glob `*?[`, `re:<regexp>`), либо автоматически по совпадению названия с треком/артистом среди аудиофайлов; при равенстве — lossless и `format`;
- ожидание: только `progress ≥ 0.9999` выбранного файла и совпадение размера на диске; таймаут `qbt.timeout` (30m); при таймауте/транзиентной ошибке — `stop` (ошибка `stop` логируется); состояния `error`/`missingFiles` — ошибка;
- `qbt.delete_after_import: true` — после успешного импорта удалить торрент с файлами; **по умолчанию false** (раздачи-дискографии могут содержать другие нужные треки);
- **seeding:** по умолчанию **off**: при `delete_after_import: false` торрент обязательно **останавливается** (`StopTorrent`), при `true` — удаляется с файлами (`DeleteTorrent(deleteFiles=true)`); `Cleanup` вызывается после успешного импорта и на ошибках `Verify`/`Import`/пути после успешного `Fetch` (включая переход на alt/исчерпание попыток); ошибка `Cleanup` логируется, её хеш сохраняется в state (`cleanup_hash`) и повторно останавливается на следующем проходе. Если для `.torrent`-URL хеш так и не удалось определить из-за ошибки/таймаута `ListHashes`, остановить конкретный торрент невозможно — ошибка логируется. В T8 торренты добавлялись вручную/через WebUI API в отдельный временный профиль `/tmp/opencode/qbt-prof` с `upnp:false`, `random_port:false`, `listen_port:51888`; RuTracker требует ratio — открытый вопрос O2: включение только осознанно.

**Android (`libtorrent4j`, T10 ACCEPT/T10R5):** magnet/`.torrent` → дождаться метаданных; сопоставить файлы с `source.files` (fallback — нормализация имени/размер/длительность); всем ненужным `handle.filePriority(i, Priority.IGNORE)`, нужным `DEFAULT`/`TOP_PRIORITY`; по завершении `fileProgress()` — сразу `pause()` + `sessionManager.remove(handle)` (без удаления файла в staging), **не сидировать**; отдача во время загрузки ограничивается ненулевым upload-limit (полностью запретить нельзя), UI-предупреждение; забрать только целевые файлы в `filesDir/spotik/staging/<track_id>/`, остальное дерево удалить; fastresume — в приватной папке; проверка свободного места (`DownloadStorage`, резерв 300 МБ), сверка `infoHash()` после метаданных; проверить в spike, не создаёт ли libtorrent 0-байтные файлы для `IGNORE`.

**Безопасность торрентов:** качать только музыкальные категории с реальными сидами; не запускать `.exe/.scr/.lnk`; проверять `num_files`; фейки — `ffprobe` и спектрограмма для подозрительных FLAC (transcode-детект; трансcode-детект в MVP не автоматизирован); apibay при частых запросах отдаёт `429` (нужны паузы/кэш; в T8 — rate-limit ~0.45 с), `f.php` у части раздач возвращает `Filelist not found` и два формата JSON (`name:[...]` и `name:{"0":...}`).

**Доступность трекеров (из TORRENTS.md):** apibay.org — напрямую с ноута, без VPN, гостевой поиск полный; rutracker.org — заблокирован РКН, Cloudflare challenge, поиск/темы только с аккаунтом и VPN с «человеческим» IP; nnmclub.to — открыт, поиск гостям не отдаёт; rutor — JS-форма, вручную; 1337x/solidtorrents/btdig/bitsearch/torrentgalaxy — Cloudflare 403 из CLI.

## Правило альбомов >50% и `album_completion`

- **Правило (T7-fix, M2):** для альбомной группы (первичный артист + альбом) `total_tracks` — из Deezer `album.nb_tracks`, `catalog_tracks` — сколько треков группы в каталоге; `album_download.flag = catalog_tracks > total_tracks / 2`. **Аномалии Deezer:** при `catalog_tracks > 1` и `total_tracks < 2` — `flag=true`, `single_track_album=false`, `deezer_total_tracks_anomaly=true`, `reason: "deezer_total_tracks_anomaly"`. **Синглы 1/1:** `flag=true`, `single_track_album=true`, но **`album_completion=false`** — T2 v2 не должен создавать из них 444 «полных альбома-сингла» (проверять `single_track_album`/`album_completion`, а не только `flag`).
- **Цифры (`sources/coverage.json → albums`):** всего групп **1106** (`by_album` — 1106 ключей; 220 многотрековых, 886 однотрековых); `total_tracks` известен для **1032**, неизвестен для **74** (67 ошибок Deezer + 7 без привязки); под правило >50% попадает **494** группы = **50 многотрековых** (42 с `total_tracks >= 2` + **8 аномалий** `deezer_total_tracks_anomaly`: пояна — цветение 2/1, VampViolence — Divine Decree 5/1, Овсянкин — ЗОЛОТЫЕ ХИТЫ 2/1, Metox — Полдень трудного дня 4/1, LIL KRYSTALLL — KRISTINA 3/1, Brennan Jones — Brennan Jones 1 4/1, Heymylan — Heymylan Beat 2/1, fleurnothappy — HYDRA 2/1) + **444 сингла 1/1** (`album_completion=false`). **Flagged-групп с apibay-файлами — 6** (5 многотрековых: Playboi Carti — MUSIC 21/30 (14 файлов), The Breeders — Last Splash 9/15, Pod 7/12, Safari 3/4, Title Tk 3/3; + 1 сингл 1/1 Tame Impala — End Of Summer); без файлов — **45 многотрековых** flagged-групп. Поля `files[]`/`missing_tracks[]`/`torrent_releases[]` есть у 760 строк (треки 494 flagged-групп; непустой `files[]` — у 44 строк), у остальных 985 строк `album_download` компактный.
- **Протокол:** в v1 поля `album_completion` **нет** (неизвестные поля `set` → `400 invalid_op`). **Протокол v2 — реализовано и ACCEPT на сервере `ponify-syncd` 0.2.0 (в 0.3.0 сохранено и задеплоено)** (`docs/protocol.md` §10–§11, `03-DATA-AND-SYNC.md` §16–§17): nullable-объект `album_completion {album, album_artist, complete, expected_total, expected_track_ids}`, поле Track, LWW как скаляр, `protocol: 2` в `/healthz` (`features: ["album_completion","artwork","lyrics"]` в 0.3.0); **T2 v2 / `import-album-completion`** импортирует не-лайкнутые треки полного альбома (v1 `import-catalog` не принимает `album_artist/track_no/disc_no/path/format/size_bytes/sha256/source/alt_sources/album_completion` и `trk_<ulid>`, но с 0.3.0 принимает `artwork_url`/`lyrics`). Для старых серверов v1 — **v1-fallback**: «Альбомы» только по уже импортированным 1745 трекам, локальная таблица `spotik_album_completion`, бейдж `expected_total` скрыт, отсутствующие не-лайкнутые треки — «нет в манифесте»/`needs_manual`, клиент не создаёт `add`.
- `tools/build_album_completion.py` + `album-completion.jsonl` (42 альбома / 416 записей) — **реализовано и ACCEPT**; `import-album-completion` v2; сервер 0.2.0/0.3.0 задеплоен на `glebprod` (`album_completion` 416).

## Аккаунты трекеров и cookies

- **Есть аккаунты** RuTracker, LosslessClub, NNM-Club (со слов Алексея, зафиксировано в T13). В `coverage.json` (`accounts.needs_account_notes`): «Доступы к RuTracker/LosslessClub/NNM не переданы; `needs_account=true` у кандидатов, логиниться не пытались» — **8 треков** с лучшим кандидатом, требующим аккаунт (все 8 — Kunteynir, качество неизвестно; у всех 8 подтверждённый YouTube-fallback, **0** — без публичного fallback). `SOURCES.md` (T7-fix, раздел L5) фиксирует: доступы/логины/пароли/ARL — только в `~/.config/ponify/accounts.env` (`0600`), cookie-файлы трекеров — отдельно `~/.config/ponify/cookies/<tracker>.cookies.txt` (`0600`); **не** в `sources/`, манифест, логи, чат, коммиты; в `sources/` только факт `needs_account`/`needs_vpn` и публичные `topic_id`/URL.
- **Как передать (позже, по команде Алексея):** `~/.config/ponify/accounts.env` с правами **0600** (не в репозиторий, не в логи), например `RUTRACKER_USERNAME=`, `RUTRACKER_PASSWORD=`, `LOSSLESSCLUB_USERNAME=`, `LOSSLESSCLUB_PASSWORD=`, `NNM_USERNAME=`, `NNM_PASSWORD=` (точные имена согласовать при реализации), cookies — в `~/.config/ponify/cookies/<tracker>.cookies.txt` (0600) или в `accounts.env`; путь/формат зафиксировать в `SOURCES.md`/README фетчера до реализации.
- **Правила:** не логировать значения, не коммитить, не встраивать в манифест/рецепты (`cookie`/`token`/`password`/`session` в `source` запрещены); учитывать бан аккаунта/Cloudflare; RuTracker — только через VPN с «человеческим» IP, автоматизация может ломаться. В пилоте аккаунты/премиум не использовались. Deezer-ARL в карту не попадает (Deezer — только метаданные).
- **Пока доступов нет:** `needs_account` треки не пытаться качать анонимно; в UI/отчёте — «нужен аккаунт/ручной разбор». 60 `unresolved`/`needs_manual` — ручной разбор по рекомендации `SOURCES.md`: неподтверждённый YouTube-кандидат (у 27) → Soulseek (FLAC) → RuTracker/LosslessClub/NNM под аккаунтом → покупка/ручной поиск. После передачи доступов — повторить обогащение `sources/coverage.json` с авторизованными кандидатами, затем массовая загрузка.

## Инструменты: qBittorrent, yt-dlp, slskd, beets, verify_audio

| Инструмент | Роль | Команды/настройки |
|---|---|---|
| **qBittorrent 5.2.4** (Linux, GUI Wayland или headless; `qbittorrent-nox` в системе не было — в T8 запускали `QT_QPA_PLATFORM=offscreen qbittorrent --profile=<tmp> --no-splash --confirm-legal-notice --webui-port=18081`) | торренты (`torrent`-рецепты) | категория `ponify`, `savepath ~/Downloads/ponify/incoming`, pause after download / seeding off; пароль — `password_file`/env, не в логах; WebUI `Password_PBKDF2` требует формат `@ByteArray(base64(salt16):base64(PBKDF2-HMAC-SHA512, 100000 итер., 64 байта))`, не hex; конфиг перезаписывается при выходе — править только на остановленном процессе; по умолчанию отключить UPnP/NAT-PMP/random_port. |
| **yt-dlp** | YouTube/SoundCloud lossy fallback | актуальный 2026.12.12+, JS-рантайм Deno/Node, PO-token-провайдер; формат/качество из рецепта, lossless запрещён; прокси через `youtube.proxy`/`PONIFY_YOUTUBE_PROXY` (`--proxy`, значение не логируется). В T8: напрямую без прокси — bot-check/пустые ответы/таймауты на ряде клиентов (наблюдение сессии, полного лога нет; старый 2026.08.19 и свежий 2026.12.12 с Node 22); **рабочий обход** — локальный SOCKS5 `127.0.0.1:1080`, ~36–39 с/трек. SoundCloud: AAC 160k HLS → ffmpeg libopus 160k; официальные загрузки бывают DRM-protected (`This video is DRM protected`), фан-загрузки могут не пройти ±3 с. |
| **slskd** (Linux) | Soulseek (`soulseek`-рецепты) | REST API v0 (`/api/v0/searches`, `/responses`, `/transfers/downloads/{peer}`); `api_key` или `username/password`; режим `auto`/`manual`; живьём не поднимался (httptest-мок). На Android/без slskd — `needs_manual` + Seeker. |
| **beets 2.15** | теги/раскладка/обложки/ReplayGain | `uv tool install "beets[fetchart,embedart,lyrics,replaygain,chroma]"`; `autotag: no`, канон из CSV, пути `$albumartist/$album/$track $title`, `asciify_paths: false`; `beet import -C` не отключает move (нужен `-M`); MusicBrainz-автотеггинг андеграунда портит теги — не использовать. |
| **`tools/verify_audio.py`** | проверка скачанного файла (CLI) | `python3 tools/verify_audio.py track.flac --expected-duration-ms 200 --tolerance-ms 3000 --isrc RUUM72100689 --json`; `ffprobe`, `flac -t`, полный декод `ffmpeg`, `sha256`, размер, ISRC; коды 0/1/2; поля JSON: `ok, status, file, expectations, probe, duration_delta_ms, sha256, size_bytes, checks{file,sha256,ffprobe,audio_stream,duration,isrc,flac_test,decode}, errors`. Использован в T8 для 10/10 файлов. |
| **`tools/m3u.py`** | плейлисты/wanted из снимка | `python3 tools/m3u.py --snapshot manifest-snapshot.jsonl --library ~/Music/Ponify --out-dir ~/Music/Ponify`; пишет `liked_newest.m3u8`, `liked_oldest.m3u8`, `top_2026.m3u8`, `missing.m3u8`, `wanted.json`. |
| **`tools/build_manifest.py`** | снимок и ops | `manifest-snapshot.jsonl`, `initial-ops.json`, чанки `initial-ops-NNN.json` (≤500 оп / ≤1 MiB). **ACCEPT `--sources sources.jsonl`:** добавляет рецепты `source`/`alt_sources` из карты (актуально 2026-12-30): `source` youtube **1030** (1022 verified + 8 YouTube-fallback для needs_account), torrent **640**, http **15**, без source **60**; `alt_sources` **3061** (soulseek 1745, torrent 674, youtube 642); allowlist полей `Recipe`, секрет-фильтр, лимиты 64/64 KiB, canonical sort, дедуп, quality-маппинг; переносит `artwork_url`/`lyrics` из `catalog.jsonl` в snapshot/initial-ops (non-null); 96 pytest (сейчас 123), Go-overlay compat-тесты; v1 `import-catalog` по-прежнему отвергает `source`/`alt_sources`. |
| **Soulseek на Android** | только вручную | **Seeker** v3.15.1 (GPL-3.0-only + §7), отдельное приложение; deep-link/поиск проверить; после ручного добавления файла в `Music/Ponify` — обычный скан/импорт. |

## Как работает `ponify-fetcher`

Go 1.27, чистая стандартная библиотека (`CGO_ENABLED=0`), один бинарник Linux x86-64/Termux arm64. Сборка: `cd fetcher && go build -o ~/bin/ponify-fetcher ./cmd/ponify-fetcher`; `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o ponify-fetcher-arm64 ./cmd/ponify-fetcher`. Проверки: `go test ./...`, `go vet ./...`, `go build ./...`.

| Команда/флаг | Назначение |
|---|---|
| `sync --snapshot manifest-snapshot.jsonl --library ~/Music/Ponify --incoming ~/Downloads/ponify/incoming --state ~/.local/state/ponify-fetcher/state.json` | разовый проход по локальному снимку |
| `sync --server https://player.r4r1ty.fun --token "$PONIFY_TOKEN" --limit 20` | снимок с `ponify-syncd` (`GET /v1/snapshot`, Bearer, таймаут 60 с, лимит 128 МБ; токен не логируется). Для tombstone-семантики клиентам/скриптам, строящим локальное состояние, использовать `include_deleted=1` (фетчер `--server` вызывает `/v1/snapshot` для поиска недостающих; уточнить параметр при доработке) |
| `sync ... --dry-run --limit 10` | только план, без загрузки/записи state/создания каталогов |
| `sync ... --only RUUM72100689` / `--retry-manual` | один трек по ISRC/ID / повтор `needs_manual` |
| `sync ... --watch --interval 10m` | фоновый режим (SIGINT/SIGTERM — мягкая остановка) |
| `status --state ... [--only ...]` | сводка по state |

Пути по умолчанию: библиотека `~/Music/Ponify`; incoming `~/Downloads/ponify/incoming`; state `~/.local/state/ponify-fetcher/state.json`; конфиг `~/.config/ponify/fetcher.json` (необязателен). Env: `PONIFY_SNAPSHOT, PONIFY_SERVER, PONIFY_TOKEN, PONIFY_LIBRARY, PONIFY_INCOMING, PONIFY_STATE` и профильные (`PONIFY_QBT_*`, `PONIFY_YOUTUBE_*`, `PONIFY_SLSKD_*`, `PONIFY_LOG_LEVEL`). Один процесс на state-файл — неблокирующий `flock` на `<state>.lock`; state — JSON (атомарная запись tmp+fsync+rename, 0600).

Конфиг (`fetcher/deploy/config.example.json`): `max_size_bytes` (4 ГиБ), `qbt`, `youtube`, `slskd`, `http`, `verify` (ffprobe/ffmpeg/flac/duration_tolerance_ms=3000/timeout/ignore_manifest_sha256), `retry` (max_attempts=3/base_delay=1m/max_delay=6h), `run.interval=5m`, `log`. Неизвестные поля JSON отклоняются (`DisallowUnknownFields`). Статусы: `pending → searching → downloading → verifying → importing → done` + `needs_manual`, `failed`; «зависшие» после падения → `pending`; `done` сбрасывается в `pending`, если файл исчез; backoff/ретраи/переход к следующему рецепту. `--limit N` ограничивает попытки за проход. systemd: `deploy/ponify-fetcher.service` (`Type=oneshot`, `sync --snapshot %h/.local/share/ponify/snapshot.jsonl`, `EnvironmentFile=-%h/.config/ponify/env`) и `.timer` (`OnBootSec=2min`, `OnUnitActiveSec=10min`, `Persistent=true`, `RandomizedDelaySec=30`).

**Компромиссы/не проверено вживую** (`fetcher/README.md`): state — JSON + flock (не SQLite); фетчер не пишет op-log; qBittorrent/slskd/yt-dlp проверены на моках/фейковых скриптах; O21-доработки (add-running → filelist → stop → filePrio → start, `.torrent`-URL, прокси, soundcloud, seeding-off, `IsLosslessFormat`) — код **ACCEPT**; `e2e.sh` прогоняет реальный `ponify-fetcher` по локальному HTTP-рецепту (ACCEPT); живой E2E с реальными аккаунтами/торрент-API/yt-dlp ещё впереди (O21 open-часть, O3); секреты не логируются.

## Встроенный загрузчик Android (T10, ACCEPT)

Актуальная редакция — `docs/downloader-in-apk.md` (редакция 2 + T10-fix4; **T10 ACCEPT — T10R5**: финальные правки `format_mismatch`/`size_mismatch`, `cancel(jobId)`, strict-sha для `format==""`; **Android P0–P7 + ребрендинг ACCEPT**: P7 — HTTP-исполнитель, `SpotikAudioVerifier`, `SpotikMediaStoreWriter`, `SpotikDownloadWorker`, `spotik_downloads` v2; **P8 (YouTube/torrent/Soulseek-исполнители) не начат**, заглушки `manual_required`). Рекомендованный стек:

- **YouTube:** **NewPipeExtractor v0.27.2** (GPL-3.0, Java, JitPack, ~2.7 МБ с Rhino/jsoup) — основной; **InnerTubeX v0.14.0** (GPL-3.0, KMP, AAR 2.08 МБ) — запасной. Только lossy: itag **251** (WebM/Opus ~160 kbps) → remux **WebM→Ogg/Opus через `androidx.media3:muxer:1.10.1` (`OggMuxer`)** (MatroskaExtractor читает сэмплы, `OggMuxer` пишет Ogg; теги после remux через TagLib), иначе fallback **140** (AAC 128 kbps `.m4a`); cookies для MVP не нужны; cooldown/backoff на 429/403; `youtubedl-android` отклонён (Python 3.8 vs yt-dlp ≥3.11, 59–139 МБ).
- **Торренты:** **libtorrent4j 2.1.0-39** (обёртка MIT, libtorrent BSD-3; `libtorrent4j.so` 15.9 МБ arm64, x86_64 jar 6.03 МБ, 16 KB alignment проверен) — основной; **librqbit 9.1.0** (Apache-2.0, Rust через JNI) — запасной; ABI splits + x86_64 для AVD; `Priority.IGNORE`, `pause()+remove(handle)` без удаления staging, проверка infohash/места, ограничение отдачи.
- **HTTP:** существующие OkHttp 5.5.1 + `CloudTrackDownloadWorker`/`PartialDownload` (Range/If-Range), но **отдельный строгий OkHttp-клиент** для рецептов: HTTPS-only (без cleartext/user-CA), `ConnectionSpec.MODERN_TLS`, системные CA, запрет приватных IP/редиректов/даунгрейда, sanitize URL/заголовков/ошибок.
- **Контракт рецептов:** единая модель **`RecipeDto`** 1:1 с `fetcher/internal/model/model.go` (snake_case `video_id`, `remote_path`, `infohash`, `files[]`, `quality`; нормализация `type`/`infohash`; секретные ключи запрещены; лимиты ≤65536 байт на рецепт, `alt_sources` ≤64 записей и ≤65536 байт суммарно); `PinnedRecipe` (pinnedSha256/headers) — только runtime, не сериализуется в `source`/outbox/Room/логи. Интерфейс `SpotikDownloadExecutor` с `jobId`, `cancel(jobId)` (отменяет только своё задание), `DownloadOutcome` (`Done`/`NeedsManual`/`Retry`/`Failed`), статусы только `pending/searching/downloading/verifying/importing/done/needs_manual/failed`; `lossy`/`quality` в манифест не пишутся.
- **Политика lossy/lossless (как в `ponify-fetcher`):** lossless-контракт (`isLosslessFormat(track.format)` или `format==""` + lossless `source.quality`) запрещает YouTube/Opus/AAC/MP3-результат: пропуск рецепта до загрузки/после проверки, staging удаляется, `needs_manual`/`lossy_refused_lossless`, ноль вставок в MediaStore, `update` не пишется. **T10-fix4:** lossless `format` требует совпадения фактического формата результата (иначе `format_mismatch` до sha/публикации); строгий pin (`sha256`/`size_bytes`) — при lossless-контракте с совпавшим форматом, **или при `track.format == ""` + непустых `track.sha256`/`size_bytes`** (синхронно с `fetcher/verify.go`), или runtime `PinnedRecipe.pinnedSha256/pinnedSizeBytes`; при несовпадении — удалить staging, один раз перекачать, затем `sha_mismatch`/`size_mismatch`; lossy-замена получает новые sha256/размер (осознанное отличие Android от фетчера). `cancel(jobId)` отменяет только своё задание; статусы только `pending/searching/downloading/verifying/importing/done/needs_manual/failed`.
- **Soulseek:** `needs_manual` + Seeker (кнопка «Открыть Seeker»/копировать запрос); `soulseek-rs-lib` 22.0.0 (MIT) через JNI — фаза 2.
- **Проверка:** TagLib 1.0.6 + Media3 FFmpeg decoder (полный декод) + `MediaMetadataRetriever` + sha256; опционально libFLAC JNI; `ffmpeg-kit` архивирован/не использовать, `ffmpeg-kit-next` — только локальная сборка (не в MVP).
- **Запись:** MediaStore Audio `Music/Ponify` (`RELATIVE_PATH="Music/Ponify/<album_artist>/<album>/"`, `IS_PENDING=1→0`, upsert по `(RELATIVE_PATH, DISPLAY_NAME)`, санитизация `SpotikPaths`, теги TagLib в staging до публикации, очистка pending при старте); **M3U — только через `SpotikM3uWriter`/`DocumentTreeM3uFolder`/`FolderGrants`**, не через `CloudDownloadExports`; `CloudDownloadExports` — только пример SAF/для обложек/не-аудио. Единый `SpotikLibraryMutex` (single-writer) на запись `spotik_tracks`/`local_tracks`/`song_map`/`outbox`/`wanted`/M3U.
- **Апдейтер апстрима полностью отключён:** убрать `updateCheckScheduler.start()`, `UpdateCheckWorker`/`UpdateInstallReceiver`/`UpdateDownloadService`, `REQUEST_INSTALL_PACKAGES`, F-Droid-ветку, скрыть `Destination.UPDATES`/`Screen.Updates`/`ACTION_OPEN_UPDATES`; `allowBackup`-исключения для `spotik_credentials`/`spotik_database`/`files/spotik/`; подпись своим ключом, sideload/F-Droid-подобный канал (не Play).
- **Оценка T10:** полный объём внедрения **11–20 рабочих дней** (фаза 0: 1–2; фазы 1–7: 10–18; перекрывается с P0–P7/P9, не прибавляется целиком); P8 (исполнители) реалистично **5–7 дней** (вместо 3–5); рост APK (arm64) ~+18–21 МБ. **Общая оценка PixelPlayer по `downloader-in-apk.md`:** 17–25 дней (P8 3–5 внутри) с заменой P8 на 5–7 → **19–27 рабочих дней**.

## Пилот-10 (T8, ACCEPT) и массовая загрузка

**Требование:** 10 тестовых треков в `artifacts/pilot-10/music` для проверки пайплайна (скачивание → верификация). **Статус: T8 завершён и ACCEPT.**

**Итог (`artifacts/pilot-10/report.md`, 22:50):**
- Скачано **10 из 10**; `tools/verify_audio.py` — **10/10 `ok`** (ffprobe, полное декодирование, `flac -t` для FLAC, длительность ±3000 мс, sha256/размер); отчёты по каждому — `artifacts/pilot-10/verify/<ISRC>.json`, сводка — `artifacts/pilot-10/sources.jsonl`.
- Объём: **203 630 700 Б (~194,2 MiB)**.
- Состав: **6 Opus lossy** (132–191 kbps), **3 FLAC lossless** (2 × 24/96, 1 × 16/44,1), **1 MP3 320** (321 kbps); все lossy честно помечены.
- Аккаунты трекеров/премиум не использовались; `~/Music/Ponify` не трогали; торренты — qBittorrent 5.2.4 WebUI API v2 (временный профиль), только нужный файл `filePrio` (остальные `0`), после копирования торрент остановлен и удалён вместе с файлами (seeding off); папка `artifacts/pilot-10/torrents/` удалена.
- Максимальное расхождение длительности **+726 мс** (Ежемесячные) — в допуске ±3000 мс; у двух FLAC 0 мс; встроенных тегов ISRC ни в одном файле нет (verify помечает проверку ISRC как пройденную, соответствие подтверждено названием/артистом/длительностью/источником).

| # | ISRC / ID | Трек | Источник | Качество | Длит. ожид./факт (Δ), мс | Размер, Б |
|---|---|---|---|---|---|---:|
| 1 | `FRX872152475` | Дух Русской эмо школы — Молодёжьвыбираеткосмос, Овсянкин, Sasha Skul | SoundCloud fan upload (AAC 160k → opus 160k) | lossy, opus 154 kbps | 266796 / 266861 (+65) | 5 145 707 |
| 2 | `FR2X42655837` | На посту — Платина, LIL VAN | **YouTube (офиц. канал Платина, через SOCKS5), video `vtKiBPsR77M`** | lossy, opus 132 kbps | 120020 / **120460** (+440) | **1 994 858** |
| 3 | `RUA1D2208020` | стивен, ты действительно нечто — конъюнктура | **YouTube (офиц. канал konunktura, через SOCKS5)** | lossy, opus 134 kbps | 220125 / 220140 (+15) | **3 682 261** |
| 4 | `FR96X1741705` | Пуля для наркомана — Ежемесячные | SoundCloud fan upload | lossy, opus 164 kbps | 165335 / 166061 (+726) | 3 413 588 |
| 5 | `RUUM72100689` | Но уже — LILDRUGHILL | SoundCloud artist upload | lossy, opus 191 kbps | 125434 / 125488 (+54) | 2 995 289 |
| 6 | `QMFMF1453532` | Дождя не будет — Kunteynir | SoundCloud fan upload | lossy, opus 173 kbps | 283573 / 283518 (−55) | 6 121 784 |
| 7 | `GBAFL2300102` | No Aloha - 2023 Remaster — The Breeders | apibay/TPB torrent, selective (`04. No Aloha (2023 Remaster).flac`) | **FLAC 24/96 lossless** (3114 kbps) | 126960 / 126960 (0) | 49 416 620 |
| 8 | `AUUM71500292` | Let It Happen — Tame Impala | apibay/TPB torrent, selective (`320/01. Let It Happen.mp3`) | lossy, MP3 320 (321 kbps) | 467586 / 467000 (−586) | 18 749 552 |
| 9 | `GBAFL0700145` | Where Is My Mind? - 2007 Remaster — Pixies | apibay/TPB torrent, selective | **FLAC 24/96 lossless** (2842 kbps) | 234973 / 234973 (0) | 83 471 374 |
| 10 | `GBCEL2000154` | when you sleep — my bloody valentine | apibay/TPB torrent, selective | **FLAC 16/44,1 lossless** (911 kbps) | 251920 / 251452 (−468) | 28 639 667 |

> Замечания T8 по загрузке (наблюдения сессии, полных логов в `artifacts/` нет — перепроверить при массовой загрузке): YouTube напрямую без прокси — bot-check/пустые ответы/таймауты; рабочий обход — локальный SOCKS5 `127.0.0.1:1080`; SoundCloud официальные загрузки бывают DRM-protected; фан-загрузка «На посту» (124,93 с, Δ +4910 мс) не прошла ±3000 мс и заменена на официальный YouTube; Yandex Music API без премиума отдаёт только 30-секундный preview 128 kbps; VK без токена недоступен.

**Массовая загрузка аудио не запускалась — только по команде Алексея (ночью)**, после решения O1–O3 (по указанию Алексея выполнено только обогащение манифеста: artwork/lyrics/lossless-карта источников). Вход готов: `tools/build_manifest.py --sources sources.jsonl` ACCEPT (96 pytest сейчас 123), O21 — код фетчера ACCEPT (включая `tagwriter`), сервер 0.3.0 задеплоен (`max_seq` 5754), E2E сервер+2 клиента ACCEPT (`scripts/e2e.sh`, включая реальный `ponify-fetcher` по локальному HTTP-рецепту; PASS=51), Android P0–P7 + artwork/lyrics ACCEPT, Linux L3 + artwork/lyrics ACCEPT (PASS=36). Остаются: живой E2E фетчера с реальными торрент-API/yt-dlp (файловый прогон в E2E уже есть), аккаунты O3, seeding O2, O1 (место на Pixel).

## Объём, вес и кэш

- **Целевой вес библиотеки на ноутбуке:** **20–30 ГБ** (FLAC 16/44.1 реалистично 25–35 ГБ на 1745 треков; Opus 128/160/192 — 4.4/5.5/6.5 ГБ; фактические 10 файлов пилота 203 630 700 Б ≈ 194 МБ; на `/home` свободно ~145 ГБ).
- **Кэш/временные файлы отдельно:** `~/Downloads/ponify/incoming` (incoming/workdir qBittorrent/yt-dlp), `~/.local/state/ponify-fetcher/` (state), staging Android — `filesDir/spotik/staging/<track_id>/`, torrents/fastresume — `filesDir/spotik/torrents/`, trash — `filesDir/spotik/trash/`/`~/.local/share/ponify/ponify/trash/` (30 дней). Не смешивать с `~/Music/Ponify`/`Music/Ponify` и не хранить в сканируемом корне.
- **На VDS аудио не хранится** (только `manifest.db` КБ–МБ + бэкапы в `/home/deploy/backups/ponify/`).
- **На Pixel:** что хранить (FLAC vs Opus-зеркало vs выборочно) и сколько места — **открытый вопрос O1**; по умолчанию Android хранит то, что докачал (место ограничено).
- **Диск-менеджмент:** `DownloadStorage` (резерв 300 МБ) на Android; на Linux следить за `/home`; не качать целые дискографии без выборочной загрузки/удаления лишнего.

## Правовые риски и ограничения

- **Авторские права:** скачивание коммерческих записей через торренты, YouTube, SoundCloud, Soulseek, Deezer в обход интерфейсов нарушает ToS сервисов и может нарушать авторские права (гл. 70 ГК РФ; ст. 1273 — не универсальная индульгенция). Легально — покупка (Qobuz/Bandcamp/CD) или стриминг. Решение и ответственность — на пользователе (Алексее); в документации не позиционировать как «легальный обход».
- **Раздача (seeding):** повышает ответственность; **по умолчанию off** (в `ponify-fetcher` — `StopTorrent` при `delete_after_import=false` или удаление с файлами при `true` после импорта и при ошибках после успешного `Fetch`, с повтором по `cleanup_hash` из state; на Android — `pause()+remove`; RuTracker требует ratio — O2).
- **YouTube:** нарушение ToS; приложение с такой функцией не пройдёт модерацию Google Play — только sideload/F-Droid/личная сборка с предупреждением; cookies (если понадобятся) — только в Keystore, отдельный аккаунт, риск бана; в манифесте не хранить.
- **Трекеры:** rutracker.org заблокирован РКН, Cloudflare; nnmclub/rutor — вручную; не запускать исполняемые файлы из раздач; проверять malware/подмены (ffprobe, длительность, спектр).
- **GPL/AGPL:** PixelPlayer GPL-3.0-or-later, Rustify GPL-3.0-only, NewPipeExtractor/InnerTubeX GPL-3.0 — совместимо; `slskd`/`slskr` AGPL-3.0 — не смешивать в одном процессе с GPL-3.0 (политически не берём); при распространении APK/исходников — открыть исходники форка, сохранить `LICENSE`/`THIRD_PARTY_NOTICES.md`.
- **Личное использование:** для себя правки можно не публиковать; при передаче бинарников/исходников третьим лицам или сетевом сервисе на базе форка — обязательства AGPL/GPL (см. ADR-0003/0004).

## Открытые вопросы по источникам

Полный список — [`10-OPEN-QUESTIONS.md`](10-OPEN-QUESTIONS.md). Здесь:

| ID | Вопрос | Дефолт/статус |
|---|---|---|
| O1 | Что хранить на Pixel (FLAC/Opus/выборочно) и сколько места | Не решено; на ноутбуке 20–30 ГБ |
| O2 | Seeding (off по умолчанию; нужен ли ratio на RuTracker) | off; решить позже |
| O3 | Передача доступов RuTracker/LosslessClub/NNM через `~/.config/ponify/accounts.env` (0600) + cookies | Ожидает Алексея; 8 `needs_account` (Kunteynir, все 8 с YouTube-fallback; без публичного fallback — 0) |
| O7 | Выбор библиотек загрузчика Android (T10) | **Resolved: T10 ACCEPT (T10R5)** — NewPipeExtractor 0.27.2 + libtorrent4j 2.1.0-39 + строгий OkHttp + media3-muxer `OggMuxer` + TagLib/Media3 + Soulseek `needs_manual`; финальные правки `format_mismatch`/`size_mismatch`, `cancel(jobId)`, strict-sha для `format==""` |
| O8 | `album_completion` и лайки в протоколе | Контракт v2 зафиксирован (`protocol.md` §10; v1-fallback); **сервер 0.3.0 ACCEPT и задеплоен** (O20/O9 resolved); Android Room v1→v3 (`album_completion_json`, `artwork_url`/`lyrics`); лайки — read-modify-write LWW `contexts` (см. `06-LINUX-APP.md`) |
| O22 | `artwork_url`/`lyrics` в протоколе | **Resolved:** протокол 0.3.0 (`protocol.md` §11), features `artwork`/`lyrics`, каталог 1663/1223, Android Room v3 + tagwriter/Linux schema v3, задеплоено (`max_seq` 5754) |
| O14 | ~~Расхождение покрытия apibay 84 (`match_only.py`/legacy) vs 113 (`sources/coverage.json`, `SOURCES.md`)~~ | **Resolved:** `TORRENTS.md` (23:04) получил баннер с каноном 113/64 (511 файл-листов из 1372 раздач); «84 трека» оставлено как историческая оценка GLM; `SOURCES.md` — канон 113/64 |
| O15 | `SOURCES.md`, корневой `sources.jsonl` | **Resolved:** `SOURCES.md` есть (T7-fix, ~27 КБ, правовой раздел/доступы); корневой `sources.jsonl` = `sources/sources.jsonl` байт-в-байт (10 126 573 Б, 1745 строк, sha256 `795a25a8…`); скрипты — `sources/scripts/`, данные — `sources/work/` |
| O16 | Формат `--wanted`/интеграция `ponify-fetcher` с `ponify.sqlite` на Linux | Согласовать при T11R: фетчер читает snapshot/`/v1/snapshot`, не SQLite; для tombstone использовать `include_deleted=1` |
| O20 | Сервер v2 / `import-album-completion` (`album_completion`, расширенные поля, `trk_<ulid>`, `protocol: 2`, v2-векторы; синглы 1/1 с `album_completion=false` не считать полными альбомами) | **Resolved: ACCEPT (сервер 0.2.0, задеплоен 0.3.0)** — 42 альбома: 292 update + 124 add = 416 записей; 8 аномалий Deezer по `--include-anomalies`; 444 сингла исключены; 2 warning MUSIC 35/30, Title Tk 4/3 |
| O21 | Доработки перед массовой загрузкой по итогам T8 | **Код ACCEPT:** прокси YouTube (`youtube.proxy`/`PONIFY_YOUTUBE_PROXY`, схемы socks5/socks5h/http/https, маскировка), рецепт `soundcloud` через yt-dlp (`url`/`scsearch1`, lossy-only, `isLossyOnlyRecipeType`), qBittorrent «запущенным → filelist → stop → filePrio → start» (включая `.torrent`-URL через `ListHashes`, сохранение/восстановление `torrent_hash`/`cleanup_hash` в state, очистку на ошибках после `Fetch`), seeding off по умолчанию (stop при `delete_after_import=false`, delete при true), единый `IsLosslessFormat` (+wave/wavpack); **`internal/tagwriter`** (теги/обложка/lyrics через ffmetadata, атомарно, `tagging.*`, ошибки не валят импорт; state `manifest_sha256`/`manifest_size_bytes`). Остаётся: живой E2E `ponify-fetcher`, аккаунты O3, seeding O2 | **Код ACCEPT; живой E2E/O3/O2 — open** |
