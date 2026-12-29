# Spotik — карта источников (SOURCES.md)

Дата: 2026-12-29, исправления по ревью T7R (M1/M2/L3/L5). Канонический вывод T7:
`sources/sources.jsonl`, `sources/coverage.json`, корневой `sources.jsonl`
(идентичен `sources/sources.jsonl`). Аудио не качалось, в RuTracker/LosslessClub/
NNM не логинились, `catalog.jsonl`, `server/`, `tools/`, `fetcher/`, `docs/spec/`
не менялись.

## Файлы

| Файл | Что внутри |
|---|---|
| `sources/sources.jsonl` | 1745 строк (одна на трек): `id`, `isrc`, `title`, `artists`, `album`, `duration_ms`, `spotify_track_id`, `spotify_uri`, `coverage_class`, `coverage_detail`, `quality`, `needs_account`, `unresolved`, `needs_manual`, `has_public_fallback`, `best_candidate`, `candidates[]`, `album_download`, `recommendation`, `notes`, `merged_from` |
| `sources/coverage.json` | Сводка: классы/детализация/качество, apibay/Deezer/YouTube-статистика, аккаунты, альбомы >50% (включая 8 аномалий и 444 сингла), `by_artist`, `by_album` (1106 ключей), `unresolved_tracks`, `needs_account_tracks`, топ-пробелы |
| `sources.jsonl` (корень) | Байт-в-байт та же улучшенная карта 1745 строк, что `sources/sources.jsonl`; в каждой строке `merged_from` со ссылкой на legacy-файл другого агента |
| `sources/legacy_other_agent_sources.jsonl` | Копия старой карты другого агента (`build_sources.py`, 1745 строк) для сверки/истории |
| `sources/scripts/` | Скрипты сборки и обновления; `build_sources.py` пересобирает витрину офлайн |
| `sources/work/` | Сырые входные данные для офлайн-пересборки (apibay/Deezer/YouTube) |

## Покрытие (1745 треков)

| Класс (`coverage_class`) | Треков | Доля | Что это |
|---|---:|---:|---|
| `lossless` | 2 | 0.1% | публичная apibay-раздача с FLAC, без аккаунта |
| `lossy` | 1522 | 87.2% | лучший публичный подтверждённый источник lossy: apibay MP3 — 111, YouTube (Opus ~128–160k) — 1411 |
| `needs_account` | 79 | 4.5% | лучший/целевой источник — тема RuTracker (все 79 — Kunteynir); из них 41 lossless-тема (FLAC/ALAC), 38 с неизвестным качеством; у 73 есть подтверждённый YouTube-fallback, у 6 публичного fallback нет |
| `unresolved` | 142 | 8.1% | нет подтверждённого публичного или аккаунтного источника; поисковые запросы и метаданные; у 62 есть НЕподтверждённый YouTube-кандидат (см. M1) |

Детализация (`coverage_detail`): `youtube_verified` 1411, `lossy_torrent` 111,
`needs_account_topic` 79, `lossless_torrent` 2, `unresolved` 142.

### YouTube (строгая проверка, M1)

Раньше 68 треков попадали в `youtube_verified` с ложными совпадениями: 34 с
`duration_ok_3s=false` (например, Crush Δ=709 734 мс, Wi-Fi Δ=126 471 мс,
Вверх Δ=−86 620 мс, Егор Егор Δ=−51 067 мс) и 34 с `title_ratio<0.5`
(Sayonara Cross Teck — `title_ratio=0.0`). Теперь:

- **подтверждён** только YouTube-кандидат с `duration_ok_3s=true`
  (`|Δ длительности| <= 3000 мс`) **и** `title_ratio >= 0.5`;
- проверка выбирает лучший подтверждённый кандидат среди всех сохранённых
  результатов поиска (не только прежний `best`), поэтому часть треков получила
  альтернативное корректное видео, остальные понижены;
- неподтверждённый кандидат остаётся в `candidates[]` с `video_id`/`url`, но
  `verified=false`, `found=false`, `search_only=true`, `confidence=low`,
  `trust=0.20`, `mismatch_reasons[]`; трек без другого источника получает
  `coverage_class=unresolved`, `unresolved=true`, `needs_manual=true`;
- если видео в результатах поиска нет вообще — кандидат-запрос `trust=0.15`.

Итог: **строго подтверждено 1596 из 1745 (91.5%)**; 65 треков имеют только
неподтверждённого кандидата, 84 — без видеокандидата; всего без подтверждённого
видео 149 = 142 unresolved + 6 Kunteynir без публичного fallback + 1 apibay MP3. Из 1596
подтверждённых: 1411 — лучший источник YouTube, 110 — apibay MP3, 73 —
`needs_account`, 2 — публичный FLAC. Среди 142 unresolved у 62 есть
неподтверждённый YouTube-кандидат (рекомендация — проверить вручную).

### Остальные источники

- **Deezer-метаданные** (ISRC -> `deezer_id`, альбом, длительность) — у 1733 из
  1745 (99.3%), не найдены у 12. Deezer — только метаданные
  (`role: "metadata"`, `downloadable: false`), полный трек без ARL недоступен.
- **Soulseek-запрос** сформирован для всех 1745 (`query`, приоритет FLAC, на
  Android — вручную через Seeker); это поисковый кандидат, не подтверждённый файл.
- **Поисковые кандидаты под аккаунтом** (RuTracker/LosslessClub/NNM) есть у всех
  1745 треков (`search_only: true`, `needs_account: true`). Трек-уровневый
  `needs_account=true` — только у 79 треков (Kunteynir, подтверждённые темы);
  у остальных флаг стоит лишь на поисковых кандидатах, не на треке.
- `needs_manual`: **142** трека (все — `unresolved`; из них 62 с неподтверждённым
  YouTube-кандидатом). `with_public_found_source`: 1524 (2 lossless + 111 MP3 +
  1411 YouTube).

### Публичные торренты apibay

- Просмотрено 1372 уникальных музыкальных раздачи (`sources/work/torrent_hits.jsonl`,
  скан по 574 артистам каталога). Файл-лист получен для 511 раздач (оба формата
  ответа `f.php`: dict `{"0": ...}` и list; остальные — `Filelist not found`).
- Сматчилось **113 треков из 64 раздач** (6.5% каталога): 2 FLAC, 107 MP3 320,
  2 MP3 192, 2 MP3 VBR0. У 0-сидовых раздач trust снижен, кандидат сохранён.
- Топ раздач: The Breeders — Discography (31 трек, 10 сидов), Playboi Carti —
  Music / Sorry 4 Da Wait 2025 (14), Pixies — Essentials (11), Playboi Carti —
  Whole Lotta Red 320 (10), My Bloody Valentine — Top 30 (7), Fugazi —
  Discography (6), Kanye West — Bully / Bully Deluxe (5+5), The Smiths —
  Discography (3), Big Baby Tape — MIXTAPE (3).
- Русский рэп/андеграунд на apibay/TPB отсутствует — главный пробел публичных
  торрентов без аккаунта.

### По артистам и альбомам

- 456 первичных артистов, 1106 альбомных групп (нормализованный ключ
  `(первичный артист.lower(), альбом.lower())`; 220 многотрековых, 886
  однотрековых). В `coverage.json` `by_album` теперь ровно **1106** ключей
  (раньше было 1109 из-за 3 дублей регистра) — полная разбивка там.
- Крупнейшие: Kunteynir 79/79 `needs_account`; OBLADAET 51 lossy + 5 unresolved;
  AQUAKEY 53 + 1; Овсянкин 43 + 1; Big Baby Tape 43; Playboi Carti 41;
  The Breeders 32 apibay MP3; Valentin Strykalo 25 + 6; Polumyagkiye 33 + 3;
  WHITENER 29 + 3; Heymylan 21 + 6; VampViolence 28 + 3; FACE 28 + 2.
- Топ `unresolved` (142): xxxmanera (8), Heymylan (6), Kuznetsky Squad (6),
  Valentin Strykalo (6), Околорэп (5), OBLADAET (5), Metox (5), WHITENER (3),
  Ежемесячные (3), n01r (3), VampViolence (3), Polumyagkiye (3), Zemfira (3),
  Sasha Skul (2), Brennan Jones (2), ROCKET (2), Showbiz School (2), Платина (2),
  atán (2), FACE (2), Sematary (2), fleurnothappy (2), LIL MORTY (2),
  Sexhater (2) и ещё 35 артистов по 1 треку.

## Правило доверия (trust) и ранжирование

`trust` — 0..1; сортировка: подтверждённые (`found: true`) по убыванию trust,
затем поисковые (`search_only`), затем Deezer-метаданные. `best_candidate` —
лучший подтверждённый кандидат или `null` для unresolved.

| Приоритет | Источник | trust | Как получено |
|---|---|---:|---|
| 1 | RuTracker / LosslessClub FLAC/ALAC (приватный lossless) | 0.84–0.94 | 8 найденных тем Kunteynir (`topic_id`, `needs_account: true`, `needs_vpn: true`); файл-лист не проверен без входа; +0.02 за совпадение с альбомом |
| 2 | Soulseek FLAC | 0.32 (search-only) | `query` по `артист + название`; не подтверждено, пока не выполнен поиск через slskd/Seeker |
| 3 | apibay FLAC/ALAC | 0.84–0.86 | совпадение файла по названию в файл-листе; +сиды/альбом/точное имя |
| 4 | apibay MP3 320 / VBR0 / 256 / 192 / unknown | 0.72 / 0.65 / 0.58 / 0.48 / 0.50 | качество из названия раздачи + оценка битрейта по `size_b / duration_ms` |
| 5 | YouTube/Opus ~128–160k | 0.38–0.46 (verified), 0.20 (unverified), 0.15 (query) | `verified` только при `duration_ok_3s` и `title_ratio>=0.5`; `delta_ms`, `title_ratio`, `score`; unverified — `found:false`, `confidence:low` |
| 6 | Поиск RuTracker/LosslessClub/NNM под аккаунтом | 0.25–0.30 | только запрос; `needs_account: true` |
| — | Deezer | 0.0 | только метаданные |

Поправки для торрентов: сиды >=10 +0.06, >=3 +0.04, >=1 +0.02, 0 сидов −0.20;
точное название +0.02; альбом +0.03; оценка длительности MP3 320 по размеру
±6 с +0.03, >25 с −0.12; неоднозначность файла −0.04; битрейт вне 64–420 kbps
−0.15. Confidence: `high` при trust >= 0.68 и seeders > 0, `medium` >= 0.42,
иначе `low`. В apibay-файл-листах нет длительности: для MP3 320 она оценена по
размеру, после скачивания обязательны `ffprobe` (±3 с) и `flac -t`. В
`candidates[]` у торрента есть `files[]` (путь файла для `filePrio`), `magnet`,
`infohash`, `seeders`, `size_b`, `quality`, `confidence`.

## Правило полного альбома (>50%, M2)

Для группы (первичный артист + альбом) `total_tracks` — из Deezer
`album.nb_tracks`, `catalog_tracks` — сколько треков группы в каталоге.
`album_download.flag = catalog_tracks > total_tracks / 2`.

- Всего групп: 1106; `total_tracks` известен для 1032, неизвестен для 74
  (67 ошибок Deezer album API + 7 групп без привязки к альбому Deezer).
- **Под правило >50% попадает 494 альбома:**
  - **50 многотрековых**: 42 с `total_tracks >= 2` + **8 аномалий Deezer**
    (`catalog_tracks > 1`, но Deezer отдал `total_tracks = 1`);
  - **444 сингла 1/1** (`single_track_album: true`, `album_completion: false` —
    T2 v2 не должен создавать из них 444 «полных альбома-сингла»).
- 8 аномалий (исправлено: `single_track_album=false`, `flag=true`,
  `deezer_total_tracks_anomaly=true`, `reason: "deezer_total_tracks_anomaly"`):
  пояна — цветение (2/1), VampViolence — Divine Decree (5/1), Овсянкин —
  ЗОЛОТЫЕ ХИТЫ (2/1), Metox — Полдень трудного дня (4/1), LIL KRYSTALLL —
  KRISTINA (3/1), Brennan Jones — Brennan Jones 1 (4/1), Heymylan — Heymylan
  Beat (2/1), fleurnothappy — HYDRA (2/1).
- **У 6 flagged-групп есть apibay-файлы** (пересчитано): 5 многотрековых
  (Playboi Carti — MUSIC 21/30 — 14 файлов; The Breeders — Last Splash 9/15,
  Pod 7/12, Safari 3/4, Title Tk 3/3) + 1 сингл 1/1 (Tame Impala — End Of
  Summer). У остальных 45 многотрековых flagged-групп файлов apibay нет.
- **Поля `files[]`, `missing_tracks[]`, `torrent_releases[]` есть только у 760
  строк** (треки 494 flagged-альбомов; из них непустой `files[]` лишь у 44
  строк). У остальных 985 строк `album_download` компактный: `flag: false`,
  `reason`, `total_tracks`, `deezer_album_id` и т.д., без `files[]`/
  `missing_tracks[]`/`torrent_releases[]`.
- Для синглов 1/1: `flag: true`, `single_track_album: true`,
  `album_completion: false` (T2 v2 должен проверять `single_track_album` или
  `album_completion`, а не только `flag`).

Крупнейшие многотрековые альбомы >50%:

| Артист — альбом | В каталоге / всего | Файлы apibay |
|---|---:|---:|
| Playboi Carti — MUSIC | 21 / 30 | 14 |
| Kunteynir — Основа | 19 / 24 | 0 (RuTracker/аккаунт) |
| Kunteynir — 5 лет | 15 / 23 | 0 (RuTracker FLAC/аккаунт) |
| OBLADAET — PLAYERS CLUB 2 | 15 / 17 | 0 |
| Valentin Strykalo — Смирись и расслабься | 14 / 17 | 0 |
| Big Baby Tape — Dragonborn | 13 / 23 | 0 |
| 9mice — Heavy Metal 2 | 12 / 21 | 0 |
| Valentin Strykalo — Часть чего-то большего | 11 / 14 | 0 |
| AQUAKEY — ROUND DANCE OF DEATH | 10 / 13 | 0 |
| OBLADAET — PLAYERS CLUB | 10 / 14 | 0 |
| AQUAKEY — g33k glam, Vol. 2 | 9 / 10 | 0 |
| The Breeders — Last Splash | 9 / 15 | 9 |
| fleurnothappy — FLEUR91 | 8 / 10 | 0 |
| AQUAKEY — g33k glam, Vol. 1 | 7 / 10 | 0 |
| Big Baby Tape — Hoodrich Tales | 7 / 8 | 0 |

## Аккаунты и ручной разбор

- **RuTracker** (нужны аккаунт + VPN): найдены 8 тем Kunteynir/Паша Техник из
  индекса `TORRENTS.md` (файл-лист не проверен без входа!): t=4513641
  (5 лет + Основа, FLAC), t=3845537 (дискография 2004–2007, ALAC), t=4815146
  (дискография, 8 альбомов), t=6782767 (Побочки), t=5160182 (Последняя запись),
  t=5925644 (Дорога в облака), t=5503411 (Крыса, MP3), t=6529153 (CD-R).
  79 треков Kunteynir получили трек-уровневый `needs_account: true`; логин не
  выполнялся. После передачи доступов проверить файл-листы и скачать нужные
  файлы (`filePrio=0` для лишних).
- **LosslessClub и NNM-Club**: аккаунты есть, доступы не переданы; поисковые
  кандидаты `needs_account: true` добавлены для всех 1745 (LosslessClub —
  гостевой поиск 404; NNM — гостевой поиск пуст).
- **Soulseek**: `slskd` REST на Linux / Seeker вручную на Android;
  `manual_android: true`, приоритет FLAC.
- **Ручной разбор (`needs_manual: true`, 142)**: все 142 — `unresolved` (нет
  подтверждённого YouTube/торрента/аккаунтной темы); у 62 есть неподтверждённый
  YouTube-кандидат, который стоит проверить руками. Рекомендация: проверить
  YouTube-кандидата (если есть) -> Soulseek (FLAC) -> RuTracker/LosslessClub/NNM
  под аккаунтом -> покупка/ручной поиск.
- **SoundCloud/HTTP**: проверенных ссылок T7 нет, кандидаты в `sources.jsonl`
  не добавлялись (по данным GLM SoundCloud отдаёт AAC ~161k без аккаунта, но
  поиск по нему в T7 не выполнялся).

## Правовые риски и хранение доступов (L5)

- **Правовые риски**: скачивание коммерческих записей через торренты
  (apibay/TPB, RuTracker, NNM), YouTube/yt-dlp и Soulseek нарушает авторские
  права (гл. 70 ГК РФ) и/или ToS сервисов; раздача (seeding) рискованнее
  скачивания — seeding отключать/ограничивать. RuTracker заблокирован РКН
  (доступ только через VPN; с датацентровых IP — Cloudflare), требуется аккаунт
  и ratio. Не запускать `.exe/.scr/.lnk` из раздач; проверять `ffprobe`/`flac -t`
  и спектр для подозрительных FLAC (transcode). Ответственность за использование
  источников — на владельце библиотеки.
- **Хранение доступов и cookie**: логины/пароли/ARL — только в
  `~/.config/spotik/accounts.env` с правами `0600` (вне репозитория, в
  `.gitignore`); cookie-файлы трекеров — отдельными файлами
  (например `~/.config/spotik/cookies/<tracker>.cookies.txt`, `0600`), не
  смешивать с `sources.jsonl`/манифестом. **Не передавать доступы, cookie,
  токены и ARL в чат, логи, коммиты и `sources/`.** В `sources/` только факт
  `needs_account`/`needs_vpn` и публичные `topic_id`/URL; секретов нет.
- **Аккаунты Deezer**: полный трек требует ARL/Premium — считаем Deezer только
  источником метаданных; ARL в карту не попадает.

## Заметки из параллельного исследования (GLM, не откатывая T7)

- 8 тем RuTracker по Kunteynir/Паше Технику найдены через поисковый индекс;
  файл-листы не проверены без входа (в T7 — те же 8 тем, `needs_account: true`).
- Пайплайн скачивания yt-dlp: версия 2026.12.12 + Deno + `bgutil-ytdlp-pot-provider`,
  туннель `ssh -D 1080 glebprod` → Opus ~125–156k, cookies не нужны
  (GLM скачал 3 трека для проверки; T7 аудио не качал). В `sources.jsonl`
  YouTube-кандидаты подтверждены по публичному поиску (InnerTube/HTML), без
  скачивания.
- SoundCloud: GLM скачал 1 трек AAC ~161k без аккаунта; в T7 кандидаты
  SoundCloud не искались и не добавлялись.
- На момент проверки GLM на ноутбуке отсутствовали `qbittorrent-nox` и `sudo`
  (установка не выполнялась; в T7 ничего не устанавливалось).
- Deezer: у GLM было 1413 `deezer_id`, у T7 — 1733 (полный проход
  `/track/isrc:` с resume и добором альбомов).

## Топ проблем

1. **Публичные торренты закрывают только 113 треков (6.5%)**: 1372 раздачи
   apibay, файл-листы у 511, матчатся 64 раздачи. Русский андеграунд
   (Kunteynir, OBLADAET, AQUAKEY, Овсянкин, Valentin Strykalo и др.) на TPB
   отсутствует.
2. **Публичный lossless — всего 2 трека** (The Velvet Underground — Sister Ray,
   Agent Orange — Bloodstains); остальной FLAC — только Soulseek,
   RuTracker/LosslessClub или Deezer ARL (не кандидат для скачивания без ARL).
3. **142 unresolved**; 149 без строго подтверждённого YouTube (142 unresolved +
   6 Kunteynir без публичного fallback + 1 apibay MP3); 65 имеют неподтверждённого
   YouTube-кандидата, 84 — без видеокандидата. Топ: xxxmanera 8, Heymylan 6,
   Kuznetsky Squad 6, Valentin Strykalo 6, Околорэп 5, OBLADAET 5, Metox 5.
4. **Deezer**: 12 ISRC не найдены; 74 альбома без `total_tracks` (67 ошибок
   album API); 8 аномалий `total_tracks=1` при `catalog_tracks>1` помечены
   отдельно (`deezer_total_tracks_anomaly`).
5. **YouTube — lossy Opus ~128–160k**; для 142 unresolved нужен ручной разбор,
   для 79 Kunteynir — доступ к RuTracker (41 тема обещает FLAC/ALAC).
6. **Длительность торрент-файлов**: в apibay файл-листе нет duration; для MP3
   320 оценена по размеру, для остальных не проверена — после скачивания
   обязательны `ffprobe`/`flac -t`.

## Как обновлять (воспроизводимость)

Скрипты лежат в репозитории: `sources/scripts/`; сырые входные данные для
офлайн-пересборки — в `sources/work/` (7.5 МБ: `torrent_hits.jsonl`,
`apibay_files*.jsonl`, `youtube_hits_*.jsonl`, `deezer_meta.jsonl`,
`deezer_albums_v2.json`, `deezer_isrc.jsonl`, `matches_v2.json`,
`artist_stats.json`). `build_sources.py` использует `sources/work/` по умолчанию
(можно переопределить `SPOTIK_WORK`) и пишет `sources/sources.jsonl`,
`sources/coverage.json` и корневой `sources.jsonl` (идентично).

```bash
# офлайн-пересборка витрины (без сети):
python3 /home/alex/dev/spotik/sources/scripts/build_sources.py

# полный цикл обновления (сеть, rate-limit):
cd /home/alex/dev/spotik/sources/work
python3 ../scripts/scan_apibay_retry_par.py     # добор артистов apibay
python3 ../scripts/refetch_filelists_par.py    # файл-листы (resume)
python3 ../scripts/fetch_new_filelists.py      # файл-листы только для новых раздач
python3 ../scripts/match_v2.py                 # -> matches_v2.json
python3 ../scripts/yt_inner_search.py 24       # -> youtube_hits_api.jsonl (resume)
python3 ../scripts/fetch_deezer_meta_fast.py   # -> deezer_meta.jsonl, deezer_albums_v2.json
python3 ../scripts/fix_albums.py               # добить битые альбомы/трек-листы
python3 ../scripts/build_sources.py
```

Если менялся `TORRENTS.md` (новые найденные темы) — обновить
`RUTRACKER_TOPICS` в `sources/scripts/build_sources.py`. Подробности — в
`sources/scripts/README.md`.

## Расхождения с другими агентами и источник данных

- На старте T7 `SOURCES.md` отсутствовал; `sources/` не существовал.
- Другой агент (GLM) параллельно вёл `TORRENTS.md` и собрал
  `/home/alex/dev/spotik/sources.jsonl` старым скриптом
  `/tmp/opencode/spotik-work/build_sources.py`: 1745 строк, `primary:
  "torrent_apibay"` у 84, `primary: "rutracker"` у 1661 (общий поисковый
  запрос, даже без подтверждённой темы), `deezer_id` у 1413, YouTube только
  query без `video_id`, нет `files[]`/trust/`needs_account`/`album_download`/
  `coverage_class`. Его старый `SOURCES.md` был перезаписан T7-fix (в нём было
  84 трека, 1413 Deezer, без T7-схемы); полезные факты GLM перенесены выше.
- Наша карта (T7-fix): apibay **113 треков / 64 раздачи** (вместо 84 / 15),
  YouTube строго подтверждён **1596**, `unresolved` **142**, `needs_manual`
  **142**, альбомы: **494 flagged = 50 многотрековых (42 + 8 аномалий) +
  444 сингла 1/1**, 6 flagged-групп с apibay-файлами. Старый файл сохранён как
  `sources/legacy_other_agent_sources.jsonl`; корневой `sources.jsonl` и
  `sources/sources.jsonl` — идентичная улучшенная карта с `merged_from` в
  каждой строке (ссылка на legacy-файл, `legacy_primary`, `legacy_deezer_id`).
  `TORRENTS.md` не перезаписывался, но помечен: его цифра 84 — старая оценка
  GLM, актуально 113 (см. врезку в разделе «Покрытие каталога»).
- Предыдущая версия `SOURCES.md` от GLM (52 строки, 6333 байта) сохранена в
  истории переписки; её таблица методов/пайплайна кратко отражена в заметках
  выше, схема T7 сохранена.

## Что не делалось

- Аудио не скачивалось; торренты не добавлялись в qBittorrent; `ffprobe`/
  `flac -t` по реальным файлам не запускались.
- Логины в RuTracker/LosslessClub/NNM и Deezer не выполнялись (у Deezer только
  публичный API метаданных, без ARL).
- `catalog.jsonl`, `server/`, `tools/`, `fetcher/`, `docs/spec/` не изменялись;
  коммиты не создавались.
