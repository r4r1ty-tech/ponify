# Spotik — исследование: замена Spotify (Linux + Android, без аудио на VDS)

Дата: 2026-12-29. Цель: единая медиатека ~2000 треков на ноутбуке (Fedora) и Android, на VDS только манифест, аудио локально на устройствах, изменения синкаются, недостающее докачивается из источника.

## Вердикт

Готового продукта «под ключ» нет. Классические медиасерверы (Navidrome, Jellyfin, Ampache, Koel, Funkwhale, gonic, Plex/Ampache и т.п.) все требуют аудио на сервере. У клиентов (Symfonium, Finamp, Tempus, Plexamp) — только офлайн-кэш с сервера.

Реалистичные варианты:

- **Основной (рекомендуется): свой тонкий агент + готовые плееры.**
  VDS: Go-сервис + SQLite (append-only op-log, монотонный `seq`, tombstone) на `127.0.0.1:8787`, доступ только через Tailscale.
  Linux: `spotik-agent` (сканер библиотеки, редьюсер, M3U, загрузчики) + systemd user timer + beets + Strawberry.
  Android: Termux + тот же клиент (или Python-скрипт) + Auxio/Musicolet; триггер — Termux:Widget (кнопка «Синк») + опционально `termux-job-scheduler`.
- **Запасной без серверного кода:** Syncthing v2.2.0 на VDS держит только папку манифеста (`ops/<device>.jsonl`), на Android — Syncthing-Fork (`researchxxl/syncthing-android`, v2.2.0.2, F-Droid). Движок клиента тот же.
- **Почти готово, но с оговорками:** Rufin (rufin-app/rufin, GPL, Rust, Linux+Android, v0.23.0 от 20.12.2026) — P2P-синк профиля библиотеки/плейлистов и sync folder без сервера; молодой 0.x, вместо читаемого манифеста зашифрованные файлы, чужой источник только пока устройство онлайн, качество по умолчанию Opus 128k. Не закрывает ТЗ полностью.
- **Без кода вообще:** Syncthing синкает папку `Music` между ноутбуком и телефоном (P2P), а папку манифеста — со всеми, включая VDS. Не «докачка из источника», а полная реплика; VDS аудио не хранит.

## VDS (`moyavds`, VM-452277)

- Прямой IP `194.87.52.18` с ноутбука недоступен (SYN не доходит до eth0 VDS — проблема до VDS). Рабочий вход: `ssh -o IdentitiesOnly=yes -i ~/.ssh/moyavds_ed25519 root@100.87.85.51` (Tailscale, нода `prod`, `prod.taila943ee.ts.net`).
- Debian 13, 4 vCPU, RAM 3.8 GiB (available 2.2–2.4 GiB, swap занят 2–2.3 GiB), диск `/` 59G: занято 47G, **свободно 9.7G**.
- Нагрузка фоновая высокая: `telemetry-etl` каждые 10 мин пиково ест 2.3–2.7G RAM; зависший `python3 -` (PID 1712107 с 22.12) и `notes-brain` жрут по ядру; steal 19%.
- Есть: git 2.47.3, python3 3.13 (sqlite3 модуль), go 1.26.11, node 22, nginx 1.26.3, rsync, tailscale. Нет: docker/podman, sqlite3 CLI, syncthing, rclone, pip/uv. Интернет есть.
- Свободные порты: 8000, 8001, 8081, 8443, 9090, 5000, 3000, 4000. nginx-шаблон статики — `r4r1ty.conf`.
- Вывод: манифест (КБ–МБ) влезает без проблем. Лучше всего — один статический Go-бинарник + SQLite (~10–30 МБ RAM) или вообще bare git/статика. Syncthing (~30–80 МБ) допустим с `MemoryMax`. Диск не забивать аудио (9.7G — не резина).

## Источники аудио и объём

Разбор CSV:
- `Liked_Songs.csv`: 1814 строк, все Track URI уникальны, 1743 уникальных ISRC; 70 CSV-групп дублей ISRC (71 лишняя строка в лайках); 31 ISRC в нижнем регистре (Valentin Strykalo); 470 строк с несколькими артистами через `;`.
- `Your_Top_Songs_2026.csv`: 99 строк, `Added At` = 1970 у всех (порядок = rank 1..99); 97 из 99 уже в лайках. Реально новых по ISRC две записи: «Дух Русской эмо школы» (`FRX872152475`) и «На посту» (`FR2X42655837`); `Enter the Bando` и `LEGO` — алиасы уже имеющихся.
- Итого **1745 уникальных треков** (1743 liked-уникальных + 2 top-only), **1814 + 99 = 1913 строк CSV**; 168 записей `aliases` у 151 трека; 75.75 ч. *(уточнено при сборке `catalog.jsonl`; канонические цифры — в `docs/protocol.md`)*.
- FLAC 16/44.1 реалистично 25–35 ГБ; Opus 128/160/192 — 4.4/5.5/6.5 ГБ. На ноутбуке `/home` свободно 145 ГБ.

Покрытие источников:
- **Deezer API по ISRC: 1733 из 1745 (99.3%)** найдено, у ключевых артистов (Kunteynir, AQUAKEY, OBLADAET, Овсянкин, Платина, Sasha Skul, LILDRUGHILL, Valentin Strykalo, Polumyagkiye, The Breeders, Playboi Carti, Big Baby Tape) — 100%. Обе новые записи из топа есть. Не найдено 12; 10 флагов по расхождению длительности >3 с (ручной разбор).
- Qobuz содержит русский андеграунд, но это магазин (£7–17 за альбом) и поиск по ISRC не работает; покупка всей библиотеки нереалистична.
- Tidal-инструменты нестабильны (streamrip баг качества, tidal-dl устарел).
- **Soulseek** (`slskd` REST API на Linux, Seeker на Android) — резерв для 12+10 спорных и редких версий; поиск только по именам, не по ISRC, P2P.
- **YouTube/YT Music через yt-dlp** — последний fallback, только lossy (Opus/AAC 128–160k; 256k с Premium-cookies). Локальный yt-dlp 2026.08.19 устарел (актуальный 2026.12.12), нужен JS-рантайм (Deno/Node) и PO-token-провайдер (`bgutil-ytdlp-pot-provider`); уже ловит bot check.
- Установленные на ноуте инструменты: yt-dlp (старый), ffmpeg/ffprobe 9.0.2 (flac, libopus), python3 3.15.2, uv 0.11.28, Go 1.27, rustc 1.96. Нет: beets, spotdl, slskd, fpcalc, deno.

Рекомендуемый пайплайн сидирования:
1. Сгенерировать `catalog.jsonl` (1745 треков / 168 записей `aliases` у 151 трека, контексты liked/top2026; 1814+99=1913 строк CSV свёрнуты в 1745 треков).
2. Deezer по ISRC → `deemix` форк `bambanah/deemix` (ARL, FLAC) или `streamrip` при наличии Qobuz/Tidal. Альтернатива без подписок: Soulseek первым + yt-dlp.
3. Остаток (12 + 10 флагов + ошибки) → `slskd` (FLAC), затем yt-dlp (Opus, честно помечать lossy).
4. Проверка: `ffprobe` длительность ±2–3 с, `flac -t`, полное декодирование, `sha256`, спектр для подозрительных FLAC.
5. Теги/раскладка: `beets` 2.15 через `uv tool` (autotag: no, канон из CSV; пути `$albumartist/$album/$track $title`, `asciify_paths: false`), обложки Deezer/oEmbed, ReplayGain ffmpeg, дубли.
6. M3U генерировать своим скриптом из манифеста: `liked_newest.m3u8` (added_at desc), `liked_oldest.m3u8`, `top_2026.m3u8` (rank). Порядок строк = порядок воспроизведения.
7. Для телефона — Opus-зеркало 128–160k (или FLAC, если места хватает).

Правовой момент: массовое скачивание с Deezer/YouTube/Soulseek в обход интерфейсов нарушает ToS и может нарушать авторские права (гл. 70 ГК РФ; ст. 1273 не универсальная индульгенция). Легально — покупка (Qobuz/Bandcamp/CD) или стриминг. Решение за Алексеем.

## Синхронизация манифеста

Сравнение:
- **HTTP API + SQLite (Go):** ~250–350 строк MVP (500–700 с тестами/логами), ~10–30 МБ RAM, один бинарник, systemd, bearer-токены, Tailscale. Плюсы: единый источник истины, `seq`, идемпотентность `op_id`, нет файловых конфликтов, Tombstone, история/бэкап SQLite. Android ходит curl/CLI из Termux.
- **Syncthing только для манифеста:** v2.2.0, на VDS демон ~30–80 МБ RAM; Android — Syncthing-Fork (официальное приложение архивировано 03.12.2024). Схема `ops/<device_id>.jsonl` (один писатель на файл) снимает конфликты. Плюс: ноль серверного кода. Минус: ещё один фоновый сервис, Doze-exemption, конфликты файлов.
- **Git bare repo:** дёшево и с историей, но на Android вне Termux автоматизации нет (MGit — ручной, релиз 2023); `pull --rebase` вручную; хуки и валидация — на вас.
- **git-annex:** метаданные в git, контент локально, `git annex get` — концептуально близко, но на Android symlinks/shared storage боль, special remotes не понимают YouTube/Soulseek-рецепты; избыточно.
- **WebDAV/rclone bisync/Nextcloud/Resilio/Unison:** не рекомендую (хрупко/тяжело/нет Android).

Рекомендуемая схема:
```
Linux (spotik-agent)  ── HTTPS/Tailscale ──►  VDS: spotik-syncd (Go+SQLite, 127.0.0.1:8787)
   сканер ~/Music, редьюсер, M3U                ops: seq, op_id, device_id, track_id, ts, set{...}
   скачивание из источника                      только tailnet / bearer-токен / systemd / бэкап .backup
Android: Termux-клиент ── HTTPS/Tailscale ──►  та же схема + termux-media-scan для плеера
```
API: `GET /healthz`, `POST /v1/ops`, `GET /v1/ops?since=<seq>&limit=500`, `GET /v1/snapshot`.

Формат записи манифеста:
```json
{
  "id": "trk_01KD8Z6Y8V9Q2M3N4P5R6S7T8U",
  "isrc": "RUUM72100689",
  "title": "Но уже",
  "artists": ["LILDRUGHILL"],
  "album": "glow",
  "album_artist": "LILDRUGHILL",
  "duration_ms": 125434,
  "added_at": "2026-12-29T05:08:19Z",
  "path": "LILDRUGHILL/glow/01 - Но уже.flac",
  "format": "flac",
  "size_bytes": 32123456,
  "sha256": "…",
  "source": {"type": "deezer", "id": "2222566027", "url": "https://www.deezer.com/track/2222566027", "quality": "flac_16_44100"},
  "alt_sources": [{"type": "soulseek", "query": "LILDRUGHILL Но уже"}, {"type": "youtube", "query": "LILDRUGHILL - Но уже"}],
  "ids": {"spotify_track_id": null, "musicbrainz_recording_id": null},
  "deleted": false, "deleted_at": null,
  "updated_at": "2026-12-29T12:00:00.123Z", "updated_by": "linux-laptop"
}
```
Операция: `{op_id, device_id, track_id, ts, set:{...}}`. Победитель конфликта — max `(ts, device_id, op_id)` (HLC-часы), `seq` только для доставки. Удаление = tombstone (`deleted: true`), файл на других устройствах → в `trash/` на 30 дней. Файл исчез, но трек активен → докачать. Дубликаты → `merged_into`/`aliases`. Никаких cookies/ARL/токенов в манифесте.

## Linux (Fedora 45, niri/Wayland)

- Плеер: **Strawberry 1.2.31** (RPM, inotify-вотчер коллекции, M3U с автоопределением кодировки, smart-плейлисты, FLAC/Opus, ReplayGain, MPRIS). Запасные: Quod Libet 4.7.1, Tauon 15.2.0 (Flatpak), Elisa 26.12.
- Теггер: **beets 2.15.0** через `uv tool install "beets[fetchart,embedart,lyrics,replaygain,chroma]"`. Внимание: `beet import -C` не отключает move (нужен ещё `-M`); MusicBrainz-автотеггинг андеграунда может портить теги — импорт as-is, канон из CSV.
- Агент: Rust или Python/uv; SQLite-очередь; systemd user timer (1–5 мин) + inotify/`notify` watcher с дебаунсом + полный reconcile; `flock`. Всё логировать, без секретов.
- Синк: git либо HTTP API. Если git — один писатель (ноут), `pull --rebase`, push, ретраи; M3U и `trash/` локально.
- Окружение: свободно 145 ГБ, `yt-dlp` обновить, `~/Music` ещё нет. Tailscale CLI/демона на ноуте не установлено (при этом `100.87.85.51` пингуется и SSH отвечает — проверить, как именно маршрутизируется; вероятно, через tailnet-роутер).

## Android (без root)

- Плеер: **Auxio 4.1.5** (GPL, F-Droid, авто-отслеживание изменений ФС, M3U импорт/экспорт, FLAC/Opus) — лучший для «файлы докачались снаружи». Альтернатива — **Musicolet** (удобнее, нет Internet permission, рескан при открытии) или **Symfonium** (платный, Auto sync). OuterTune/InnerTune/Metrolist не подходят — это YouTube-клиенты.
- Автоматизация: **Termux + Termux:API + Termux:Boot + Termux:Widget** (все из F-Droid/GitHub, не смешивать с Play). В Termux: python, ffmpeg, deno/nodejs, aria2, git, openssh, curl. `termux-setup-storage`, `termux-wake-lock`, `termux-media-scan -r` после скачивания.
- Триггеры: `termux-job-scheduler` (минимум 15 мин, `--network unmetered`/`--charging true`, `--persisted true`) — может откладываться Doze; **Termux:Widget с кнопкой «Синк»** — надёжный минимум; Termux:Boot — после перезагрузки. Phantom process killer на Android 12+: включить «Disable child process restrictions» в «Для разработчиков» (Android 14+) или adb-настройку.
- Права: Termux F-Droid/GitHub targetSdk 28 + legacy storage — как правило пишет в `Music/` без SAF; проверить на устройстве. Аудио в `~/storage/shared/Music/Spotik`, состояние/скрипты — в `$HOME` Termux (там symlinks/exec/sqlite).
- Tailscale на Android: v1.106.7 (17.12.2026); Always-on VPN помогает, но есть открытые баги Android 15/16 (отвал через 30–120 мин, потеря при переходе Wi-Fi→LTE); занимает единственный VPN-слот (конфликт с IziProxy). Альтернатива — HTTPS API на VDS с токеном (тогда телефону Tailscale не нужен, но endpoint публичный).
- Soulseek на телефоне — только вручную через **Seeker** (v3.15.1); `slskd` CLI в Termux не проверен, поэтому в манифесте для `soulseek` можно помечать `manual`.
- yt-dlp на Android: `pip install -U "yt-dlp[default]"`, `pkg install deno` (arm64) или `nodejs-lts`, `yt-dlp-ejs`; качество только lossy.

## Трудозатраты

- VDS-сервис Go+SQLite+systemd+бэкап: 0.5–2 дня (MVP ~0.5).
- Общий клиентский движок (редьюсер, локальная БД, импорт, сканер, переименования/удаления, M3U): 2–4 дня.
- Загрузчики (yt-dlp/HTTP/Soulseek): 1–2 дня.
- Linux обвязка (systemd, beets, Strawberry): 0.5–1 день.
- Android (Termux-скрипт, права, Tasker/Widget): 0.5–1 день.
- Первичное сидирование 1745 треков + проверка/теги: 4–12 ч машинного времени + 3–6 ч ручного разбора.
- Итого MVP 3–5 дней, рабочая версия 6–10 дней (+ фоновое скачивание).

Запасные оценки: Syncthing-транспорт ~3–5 дней MVP; полностью готовый Rufin — быстрее, но с оговорками; Syncthing-реплика без кода — часы на настройку.

## Открытые вопросы перед реализацией

1. Есть ли аккаунт Deezer (ARL/Premium) или идём через Soulseek + YouTube? Это определяет качество основной массы (FLAC vs lossy) и скорость.
2. Транспорт: свой Go-сервис на VDS (рекомендую) или Syncthing-Fork только для манифеста?
3. Плеер Android: Auxio (авто-появление файлов) или Musicolet (удобнее)?
4. Автоматика Android: сразу полная (JobScheduler/Boot) или начать с кнопки Termux:Widget?
5. Модель на телефоне: FLAC (25–35 ГБ) или Opus-зеркало (4.4–6.5 ГБ)?
6. Кто пишет манифест при удалении: только VDS/ноут или и телефон (иначе случайное удаление на телефоне создаст лавину tombstone)?
7. Начинать ли реализацию: сервер + catalog + пилот 50–100 треков?
