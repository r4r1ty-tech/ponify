# ponify-fetcher

Исполнитель рецептов источников для медиатеки Ponify: читает снимок манифеста, находит активные треки, которых нет локально, скачивает их по рецептам (`torrent` → qBittorrent Web API v2, `youtube`/`soundcloud` → yt-dlp, `soulseek` → slskd REST или `manual`, `http` → net/http с докачкой), проверяет аудио (`ffprobe`, `flac -t`, полное декодирование `ffmpeg`, длительность ±3000 мс, `sha256`), записывает метаданные трека манифеста и обложку (`artwork_url`) через `ffmpeg` (title/artist/album/album_artist/track/disc/date/label/ISRC/lyrics + встроенная обложка), атомарно переносит в библиотеку и ведёт очередь в state-файле.

Написан на Go 1.27 на **чистой стандартной библиотеке** (без внешних модулей, `CGO_ENABLED=0`), поэтому собирается в один статический бинарник для Linux x86-64 и Termux arm64.

## Сборка и установка

```sh
cd fetcher
go build -o ~/bin/ponify-fetcher ./cmd/ponify-fetcher
# для Termux arm64:
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o ponify-fetcher-arm64 ./cmd/ponify-fetcher
```

Проверка:

```sh
go test ./...
go vet ./...
go build ./...
```

## Как запускать

```sh
# разовый проход по локальному снимку
ponify-fetcher sync --snapshot manifest-snapshot.jsonl \
  --library ~/Music/Ponify --incoming ~/Downloads/ponify/incoming \
  --state ~/.local/state/ponify-fetcher/state.json

# снимок с сервера ponify-syncd (bearer-токен не логируется)
ponify-fetcher sync --server http://100.87.85.51:8787 --token "$PONIFY_TOKEN" --limit 20

# что будет сделано, без загрузки и без записи state
ponify-fetcher sync --snapshot snapshot.jsonl --dry-run --limit 10

# только один трек по ISRC/ID, повторный проход по needs_manual
ponify-fetcher sync --snapshot snapshot.jsonl --only RUUM72100689
ponify-fetcher sync --snapshot snapshot.jsonl --retry-manual

# фоновый режим с таймером (по умолчанию каждые 5 минут; SIGINT/SIGTERM — мягкая остановка)
ponify-fetcher sync --snapshot snapshot.jsonl --watch --interval 10m

# сводка по state
ponify-fetcher status --state ~/.local/state/ponify-fetcher/state.json
ponify-fetcher status --state ~/.local/state/ponify-fetcher/state.json --only RUUM72100689
```

Флаги: `--snapshot`, `--server`, `--token`, `--library`, `--incoming`, `--state`, `--config`, `--dry-run`, `--only`, `--once` (перекрывает `--watch`), `--watch`, `--interval`, `--limit`, `--retry-manual`, `--log-level`, `--version`.

Пути по умолчанию:

| Что | По умолчанию |
|---|---|
| библиотека | `~/Music/Ponify` |
| incoming | `~/Downloads/ponify/incoming` |
| state | `~/.local/state/ponify-fetcher/state.json` (или `$XDG_STATE_HOME`) |
| конфиг | `~/.config/ponify/fetcher.json` (или `$XDG_CONFIG_HOME/ponify/fetcher.json`), необязателен |

Переменные окружения: `PONIFY_SNAPSHOT`, `PONIFY_SERVER`, `PONIFY_TOKEN`, `PONIFY_LIBRARY`, `PONIFY_INCOMING`, `PONIFY_STATE`.

Один процесс на state-файл: при старте берётся неблокирующий `flock` на `<state>.lock`; второй экземпляр завершается с ошибкой. `status` читает state без блокировки.

## Конфигурация

JSON-файл; значения по умолчанию применяются к отсутствующим полям. Секреты можно хранить в `*_file` или передавать через env — в репозиторий и логи они не попадают. Пример: [`deploy/config.example.json`](deploy/config.example.json).

```json
{
  "max_size_bytes": 4294967296,
  "qbt": {
    "url": "http://127.0.0.1:8080",
    "username": "admin",
    "password": "",
    "password_file": "~/.config/ponify/qbt.pass",
    "category": "ponify",
    "poll_interval": "2s",
    "metadata_timeout": "2m",
    "timeout": "30m",
    "delete_after_import": false
  },
  "youtube": {
    "bin": "yt-dlp",
    "args": [],
    "audio_format": "opus",
    "audio_quality": "0",
    "format": "bestaudio/best",
    "proxy": "",
    "timeout": "15m"
  },
  "slskd": {
    "url": "http://127.0.0.1:5030",
    "api_key": "",
    "api_key_file": "~/.config/ponify/slskd.key",
    "downloads_dir": "~/Downloads/slskd",
    "mode": "auto",
    "poll_interval": "1s",
    "search_timeout": "20s",
    "transfer_timeout": "20m",
    "request_timeout": "30s"
  },
  "http": {
    "timeout": "30m",
    "user_agent": "ponify-fetcher/1"
  },
  "verify": {
    "ffprobe": "ffprobe",
    "ffmpeg": "ffmpeg",
    "flac": "flac",
    "duration_tolerance_ms": 3000,
    "timeout": "5m",
    "ignore_manifest_sha256": false
  },
  "tagging": {
    "enabled": true,
    "ffmpeg": "ffmpeg",
    "cover_max_bytes": 5242880,
    "timeout": "60s"
  },
  "retry": {
    "max_attempts": 3,
    "base_delay": "1m",
    "max_delay": "6h"
  },
  "run": {
    "interval": "5m"
  },
  "log": {
    "level": "info",
    "format": "json"
  }
}
```

Длительности — строки Go (`"30s"`, `"5m"`) или число секунд. Секция `tagging`: `enabled` (по умолчанию `true`), `ffmpeg` (пусто — берётся `verify.ffmpeg`), `cover_max_bytes` (по умолчанию 5 МиБ), `timeout` (по умолчанию `60s`). `log.format`: `json` (по умолчанию, структурные логи в stderr) или `text`. Неизвестные поля JSON отклоняются ошибкой (`DisallowUnknownFields`): в частности, устаревшее `http.max_size_bytes` даёт понятную ошибку с подсказкой перенести лимит на верхний уровень `max_size_bytes`. `qbt.metadata_timeout` (по умолчанию `2m`) должен быть `> 0` — это таймаут ожидания метаданных/filelist торрента. `youtube.proxy` (или `PONIFY_YOUTUBE_PROXY`) задаёт прокси для yt-dlp: допустимы схемы `socks5`, `socks5h`, `http`, `https` и непустой host; значение прокси и его userinfo никогда не логируются и маскируются в ошибках (в логах только `proxy=on/off`). Если поле `*_file` непустое, файл должен существовать (иначе ошибка конфига); пример в `deploy/` по умолчанию без файлов секретов.

CLI-флаги перекрывают env; env-значения (`PONIFY_TOKEN`, `PONIFY_SERVER`, `PONIFY_SNAPSHOT`, `PONIFY_LIBRARY`, `PONIFY_INCOMING`, `PONIFY_STATE`) читаются только после успешного разбора флагов и не подставляются значениями по умолчанию, поэтому `-h`/ошибка неизвестного флага не печатают секреты. `max_size_bytes` — общий лимит размера файла для всех исполнителей (http, torrent, slskd).

Переменные окружения (перекрывают файл):

- `PONIFY_QBT_URL`, `PONIFY_QBT_USERNAME`, `PONIFY_QBT_PASSWORD`, `PONIFY_QBT_PASSWORD_FILE`
- `PONIFY_YOUTUBE_BIN`, `PONIFY_YOUTUBE_TIMEOUT`, `PONIFY_YOUTUBE_PROXY`
- `PONIFY_SLSKD_URL`, `PONIFY_SLSKD_API_KEY`, `PONIFY_SLSKD_API_KEY_FILE`, `PONIFY_SLSKD_USERNAME`, `PONIFY_SLSKD_PASSWORD`, `PONIFY_SLSKD_PASSWORD_FILE`, `PONIFY_SLSKD_DOWNLOADS_DIR`, `PONIFY_SLSKD_MODE` (`auto`/`manual`)
- `PONIFY_LOG_LEVEL`

slskd: обязательны `api_key` либо пара `username`/`password` — если не задано ни то, ни другое, `do` возвращает `ManualError` («slskd: не заданы api_key или username/password»), трек уходит в `alt_sources`/`needs_manual`, а не в `failed`. С `api_key` используется заголовок `X-API-Key`; иначе выполняется `POST /api/v0/session`, токен кэшируется и переоформляется при 401. На каждый запрос slskd действует `slskd.request_timeout` (по умолчанию 30s) и общий таймаут HTTP-клиента; пароли, API-ключи, токены и cookie не логируются.

## Входные данные: снимок манифеста

`--snapshot` принимает:

- JSONL по строке на трек (как `catalog.jsonl`, но с добавленными `path`, `format`, `duration_ms`, `sha256`, `size_bytes`, `source`, `alt_sources`);
- JSON-объект `{"seq": 123, "tracks": [...]}` (формат `GET /v1/snapshot`);
- JSON-массив треков.

При `--server` выполняется `GET <server>/v1/snapshot` с `Authorization: Bearer <token>` (60 с таймаут, лимит 128 МБ).

Используемые поля трека:

```json
{
  "id": "trk_RUUM72100689",
  "isrc": "RUUM72100689",
  "title": "Но уже",
  "artists": ["LILDRUGHILL"],
  "album": "glow",
  "album_artist": "LILDRUGHILL",
  "release_date": "2021-08-13",
  "duration_ms": 125434,
  "track_no": 1,
  "disc_no": 1,
  "label": "LILDRUGHILL",
  "artwork_url": "https://cdn-images.dzcdn.net/images/cover/.../500x500.jpg",
  "lyrics": "[00:01.00]Текст песни\n...",
  "path": "LILDRUGHILL/glow/01 - Но уже.flac",
  "format": "flac",
  "size_bytes": 32123456,
  "sha256": "…",
  "source": {"type": "torrent", "infohash": "…", "files": ["01 - Но уже.flac"], "quality": "flac_16_44100"},
  "alt_sources": [
    {"type": "youtube", "video_id": "…", "quality": "opus_128"},
    {"type": "soulseek", "query": "LILDRUGHILL Но уже", "quality": "flac"},
    {"type": "http", "url": "https://example.org/track.flac"}
  ],
  "deleted": false
}
```

- `deleted: true` — трек игнорируется.
- `artwork_url` — необязательный URL обложки (HTTPS; HTTP допускается только для localhost/127.0.0.1 в тестах). Скачивается с ограничением `tagging.cover_max_bytes`, проверкой `Content-Type` (`image/jpeg`, `image/png`, `image/webp`) и HTTP 200; ошибка загрузки только логируется Warn, теги пишутся без обложки.
- `lyrics` — необязательный текст песни (до 65536 байт), пишется в контейнер (Vorbis `LYRICS` для FLAC/Opus, ID3 `TXXX:USLT` для MP3); сам текст не логируется.
- `label`/`release_date`/`disc_no` пишутся в теги (MP3: `TPUB`/`TDRC`/`TPOS`); `artists` склеиваются через `", "`, `album_artist` по умолчанию — первый артист.
- `--only <ISRC|ID>` сравнивает `isrc`, `id` и `trk_<ISRC>` без учёта регистра.
- Если `path` пуст, путь выводится после проверки из метаданных и фактического формата: `<album_artist|artists>/<album>/<NN - ><title>.<ext>` (Unicode сохраняется, запрещённые символы заменяются на `_`).
- `path` из манифеста валидируется: только POSIX-относительный, без `..`, `\`, абсолютных путей и NUL; иначе попытка загрузки заканчивается ошибкой (в библиотеку ничего не пишется).

### Форматы рецептов

| `type` | Поля | Поведение |
|---|---|---|
| `torrent` | `infohash`, `magnet`, `url` (magnet или `.torrent`), `files[]` | qBittorrent Web API v2 |
| `youtube` | `video_id` или `url` (`http(s)://` или `ytsearch…`; или `query` → `ytsearch1:`), `quality` только lossy (`opus_128`, `mp3_320`, `128K`, …) | yt-dlp; lossless-качество/формат запрещены |
| `soundcloud` | `url` (`http(s)://soundcloud.com/...` или `scsearch…`) или `query` → `scsearch1:`, `quality` только lossy | общий yt-dlp-исполнитель и секция `youtube.*`; lossless-качество/формат запрещены, результат всегда `lossy=true` |
| `soulseek` | `query`, опционально `peer`, `remote_path`, `quality` | slskd REST; без настроенного slskd/`mode=manual` — ошибка ручного разбора (переход к следующему рецепту) |
| `http` | `url` | net/http с Range-резюмом |
| `manual` / неизвестный | — | ошибка ручного разбора (переход к следующему рецепту) |

Рецепты пробуются по порядку: `source`, затем `alt_sources`.

### Исполнители

**torrent → qBittorrent Web API v2** (`/api/v2/auth/login`, `/torrents/add`, `/torrents/info`, `/torrents/files`, `/torrents/filePrio`, `/torrents/start`, `/torrents/stop`, `/torrents/delete`):

- вход с cookie-jar, при 403 повторный логин;
- существующий торрент по хешу переиспользуется (повторно не добавляется); завершённый (`progress ≥ 0.9999`) существующий торрент не перезапускается только если выбранный файл скачан (`progress ≥ 0.9999`) и реально лежит на диске; иначе (файла нет или он с `priority=0`/`progress<1`) выполняется `stop → filePrio → start`; если после перезапуска завершённого торрента файл так и отсутствует — быстрая ошибка без ожидания `qbt.timeout`; остановленный и не завершённый — стартует для получения/обновления filelist, затем при необходимости `stop → filePrio → start`;
- новый торрент добавляется **запущенным** (`paused=false`, `stopped=false`) с `savepath=<incoming>`, `category=ponify` (в qBittorrent 5.2.4 магнит, добавленный `paused=true`, не получает метаданные); тело ответа `add` проверяется (`Fails.` — ошибка);
- ожидание метаданных/filelist: опрос `/torrents/info` и `/torrents/files`, пока список файлов не станет непустым; таймаут `qbt.metadata_timeout` (по умолчанию `2m`, должен быть `> 0`); состояния `error`/`missingFiles` — ошибка;
- затем (для незавершённого торрента) `stop`, ожидание остановки (`pausedDL/pausedUP` в 4.x или `stoppedDL/stoppedUP` в 5.x), выбор файла и приоритеты: ненужные файлы `filePrio=0`, выбранный `filePrio=1`, затем `start`;
- при таймауте/ошибке ожидания метаданных или `Info`/`ListHashes` после `add` торрент останавливается; только что добавленный в этом вызове — удаляется с файлами (`delete`, `deleteFiles=true`), существующий — остаётся остановленным (если хеш уже известен/найден; иначе ошибка логируется);
- выбор файла: по `files[]` (точное имя/базовое имя case-insensitive, подстрока, glob `*?[`, `re:<regexp>`), либо автоматически по совпадению названия с треком/артистом среди аудиофайлов; при равенстве предпочитается lossless и формат из `format`;
- ожидание завершения с опросом `/torrents/info` и `/torrents/files`: засчитывается только `progress ≥ 0.9999` выбранного файла и совпадение его размера на диске; таймаут `qbt.timeout`; при таймауте и при транзиентной ошибке `Info`/`Files` (а также ошибке `filePrio`) торрент останавливается (`stop`, ошибка `stop` логируется `Warn`);
- очистка (seeding off по умолчанию): при `qbt.delete_after_import: false` торрент **останавливается** (`stop`), при `true` — удаляется с файлами (`delete`, `deleteFiles=true`). `Cleanup` вызывается после успешного импорта и на ошибках `Verify`/`Import`/пути после успешного `Fetch` (включая переход на alt/исчерпание попыток); ошибка `Cleanup` логируется, а хеш сохраняется в state (`cleanup_hash`) и повторно останавливается на следующем проходе (`cleanup_pending`);
- `infohash`/`magnet`/`url` взаимозаменяемы: хеш извлекается из magnet (hex40/base32); для `.torrent`-URL без `infohash` qBittorrent добавляет торрент асинхронно, поэтому список торрентов (`ListHashes`) опрашивается до `qbt.metadata_timeout` в ожидании ровно одного нового хеша (несколько новых — ошибка неоднозначности без удаления чужих; при ошибке/таймауте найденный хеш останавливается и удаляется). Найденный хеш запоминается (`rememberHash`) и сохраняется в state (`torrent_hash`), повторный `Fetch` того же рецепта и `Cleanup` после рестарта используют его без дублирующего `add`.

**youtube / soundcloud → yt-dlp**:

```
yt-dlp -x --audio-format opus --audio-quality 0 -f bestaudio/best \
  --no-playlist --no-progress -o <workdir>/%(id)s.%(ext)s \
  --print after_move:filepath [--proxy <value>] [<youtube.args>] -- <url>
```

`quality` рецепта переопределяет формат/качество (`mp3_320` → `-x --audio-format mp3 --audio-quality 320K`, `flac_16_44100` распознаётся как lossless-запрос и отклоняется); отрицательный quality (`-1`, `opus_-1`, `-128K`) отклоняется `ManualError` до запуска. Lossless-форматы (`flac`, `alac`, `wav`/`wave`, `aiff`/`aif`, `ape`, `wv`/`wavpack`; единый список `executors.IsLosslessFormat` для executor и engine) для YouTube и SoundCloud запрещены (`needs_manual`/переход к альтернативе). Несовместимость lossless-`format` манифеста с lossy-источником и обещание lossless в quality проверяются в движке **до** `exec.Fetch` — сразу `ManualError`, без скачивания и без 3 попыток; при наличии `alt_sources` пробуется альтернатива. Workdir трека очищается перед запуском yt-dlp, поэтому fallback не подберёт старый файл. К целевому URL добавляется `--`, а `url` рецепта обязан быть `http(s)://` (для SoundCloud — `soundcloud.com/...`) или `ytsearch…`/`scsearch…` — инъекция флагов исключена. Если задан `youtube.proxy` (или `PONIFY_YOUTUBE_PROXY`), в аргументы добавляется `--proxy <value>` до `--`; пользовательские `youtube.args` сохраняются. Прокси проверяется при загрузке конфига (схемы `socks5`, `socks5h`, `http`, `https`, непустой host); его значение и userinfo не логируются (в логе только `proxy=on/off`) и маскируются в stderr/ошибках. stderr/stdout ошибок также маскируются (URL без query/userinfo, cookie/authorization/token). Путь к `yt-dlp`, дополнительные аргументы, прокси и таймаут — в `youtube.*`. SoundCloud использует тот же исполнитель и секцию `youtube.*`: `url` — `http(s)://soundcloud.com/...`, `query` превращается в `scsearch1:<query>`, результат всегда `lossy=true`.

**soulseek → slskd REST API v0**:

- `POST /api/v0/searches` (`id`, `searchText`), опрос `GET /api/v0/searches/{id}` (при пустом `responses` — `/responses`) до стабилизации содержимого ответов или `slskd.search_timeout`; на таймауте возвращается последний непустой `responses`; после поиска `DELETE /api/v0/searches/{id}`;
- выбор файла: `peer`/`remote_path` (если заданы), затем скоринг по длительности ±3 с, совпадению названия/артиста, lossless-расширению, `quality: flac`, битрейту; залоченные файлы штрафуются;
- `POST /api/v0/transfers/downloads/{peer}` с `[{filename,size}]`, опрос `GET /api/v0/transfers/downloads/{peer}` до `Completed, Succeeded` (ошибки/отмена/таймаут — ошибка);
- готовый файл ищется в `slskd.downloads_dir` по basename: при известном размере кандидаты с другим размером отбрасываются; среди подходящих приоритет у файла в подкаталоге с именем `peer`, затем у самого свежего по mtime (при равенстве — лексикографически меньший путь); каталог обязателен для скачивания через slskd;
- `api_key` или `username`/`password` обязательны, иначе `ManualError` (переход к `alt_sources`/`needs_manual`), а не анонимный запрос;
- `slskd.url` пуст или `slskd.mode: "manual"` — ошибка ручного разбора: фетчер пробует следующий `alt_sources`, и только если рецепты исчерпаны — `needs_manual` (на Android — Seeker вручную). Размер кандидата проверяется до старта трансфера и после скачивания (`max_size_bytes`).

**http → net/http**: таймаут `http.timeout` (и общий таймаут HTTP-клиента), лимит `max_size_bytes`, `User-Agent`, докачка через `Range: bytes=N-` из `<file>.part` (частичный файл остаётся при ошибке/таймауте), корректная обработка 206/200/416 (для 416 при наличии `Content-Range: bytes */TOTAL` сверяется размер `.part`), атомарный `rename` `.part` → файл. Ошибки `http.Client.Do`/`url.Error` и логи санитизируются: query и userinfo URL не попадают в ошибки, логи и `LastError`/state. Внешние aria2c/curl не требуются.

## Верификация, импорт и state

Проверка файла перед импортом:

1. файл существует, регулярный, непустой;
2. `ffprobe -v error -print_format json -show_format -show_streams -select_streams a:0` — наличие аудиопотока, кодек, `sample_rate`, `channels`, `bits`, длительность;
3. длительность сравнивается с `duration_ms` трека: допуск `verify.duration_tolerance_ms` (по умолчанию ±3000 мс включительно);
4. если в манифесте задан `format` — фактический формат/кодек должен ему соответствовать (`flac`, `mp3`, `opus`, `aac`, `m4a`→aac/alac, `ogg`→vorbis/opus, `wav`, …);
5. если в манифесте задан `sha256` — он сверяется с фактическим (отключается `verify.ignore_manifest_sha256: true`); если задан `size_bytes` — размер должен совпасть;
6. для FLAC — `flac -t <file>`; для всех — полное декодирование `ffmpeg -v error -i <file> -f null -`;
7. считается фактический `sha256` и размер, признак `lossy` (lossless: flac/alac/wav/ape/wavpack/aiff; для YouTube/SoundCloud всегда `lossy=true`; если рецепт обещает lossless, а кодек lossy — отказ; если `format` пуст, а `track.source.quality` обещает lossless, то fallback на lossy-альтернативу отклоняется `ManualError` → следующий рецепт/`needs_manual`).

**Запись тегов и обложки** (после успешной проверки, до импорта; `tagging.enabled=false` — пропуск):

1. Метаданные из манифеста (`title`, `artist`, `album`, `album_artist`, `track`, `disc`, `date`, `label`, ISRC, `lyrics`) передаются в `ffmpeg` через временный файл `ffmetadata` (`-f ffmetadata -i ... -map_metadata N`), что безопасно для многострочного текста и спецсимволов и не упирается в лимит argv. Для MP3 ISRC пишется и стандартным `TSRC`, и `TXXX:ISRC`; `label` — `publisher` (TPUB). Для FLAC/Opus — Vorbis-комментарий `ISRC`/`LABEL`/`LYRICS`.
2. Обложка (если `artwork_url` задан) скачивается в временный файл рядом с аудио и удаляется после. FLAC/MP3 получают поток `attached_pic` (`-map 1:v:0 -disposition:v:0 attached_pic -metadata:s:v:0 comment=Cover (front)` — front cover, APIC type 3), Opus/Ogg — `METADATA_BLOCK_PICTURE` в Vorbis-комментарии (Ogg-муксер ffmpeg не принимает отдельный `attached_pic`-поток); структура блока собирается в Go (тип 3 — front cover, MIME, размеры изображения, данные).
3. `ffmpeg` пишет во временный файл `.<name>.ponify-tmp-*.<ext>` в том же каталоге, затем файл `fsync`-ится, получает атомарный `rename` поверх оригинала и синхронизацию каталога. Ошибка/таймаут `ffmpeg` или загрузки обложки не отменяет импорт: пишется Warn, импортируется исходный (или протегированный без обложки) файл.
4. После успешного тегирования пересчитываются `size_bytes`/`sha256` импортируемого файла; исходный `sha256`/`size_bytes` манифеста сохраняются в state (`manifest_sha256`/`manifest_size_bytes`), чтобы повторный проход не перекачивал протегированный файл, у которого хеш/размер изменились. Событие `теги записаны` с `has_cover`, `cover_bytes`, `cover_mime`, `lyrics`, `label`, `duration_ms` пишется только в slog-лог tagwriter (сам текст lyrics не логируется); в `state.Record` этих полей нет — state хранит фактические `sha256`/`size_bytes` и манифестные `manifest_sha256`/`manifest_size_bytes`.

Импорт: `incoming`/workdir → `library/<path>`; путь проверяется на выход за библиотеку и на символические ссылки в существующих компонентах; `mkdir -p` каталога, `rename` в пределах ФС; при `EXDEV` — копия в `.import-*.tmp` рядом с целью, `fsync`, `rename`, затем удаление исходника; старые `.import-*.tmp` (>1 ч) подчищаются. Перезапись существующего файла атомарна. После импорта проверяется размер, в state пишутся путь, sha256, размер, mtime, кодек/параметры/длительность, `source_type`, `done_at`. Падение между rename и записью state безопасно: следующий проход увидит файл в библиотеке по `path`/`sha256`/длительности и отметит `done`.

**Локальная проверка наличия** (каждый проход):

- путь — `track.path` (или `imported_path` из state, если `path` пуст);
- быстрый путь: state `done`, файл существует, совпадают размер и mtime, а `sha256` и `size_bytes` манифеста (если заданы) раздельно совпадают с фактическими `sha256`/`size_bytes` записи либо с `manifest_sha256`/`manifest_size_bytes` (протегированный файл);
- иначе — полная проверка: `size_bytes` (если задан), `sha256` (если задан в манифесте), `ffprobe` длительность ±допуск и формат; при отсутствии `ffprobe` в PATH проверка длительности пропускается. Сверка с `manifest_sha256`/`manifest_size_bytes` в медленном пути разрешена только если фактические `sha256`/размер файла всё ещё совпадают с `sha256`/`size_bytes` записи state (то есть файл не изменён); каждое поле манифеста сверяется отдельно, совпадение размера не подменяет проверку sha и наоборот;
- подходящий локальный файл помечается `done` в state (удобно после ручного импорта); несовпадение → трек возвращается в очередь.

### Очередь, статусы и ретраи

`pending → searching → downloading → verifying → importing → done` и ветки `needs_manual`, `failed`. Статусы `pending/searching/downloading/verifying/importing` сохраняются в state по ходу; «зависшие» после падения процесса статусы при следующем запуске трактуются как `pending`.

- `done`: трек есть локально; если файл исчез — сбрасывается в `pending` и докачивается.
- Ошибка загрузки/проверки/импорта: `attempts++`, статус `pending`, `next_retry_at = now + backoff(attempts)` (экспоненциально от `retry.base_delay`, потолок `retry.max_delay`). По истечении `retry.max_attempts` попыток на рецепт берётся следующий рецепт (попытки сбрасываются). Когда рецепты кончились — `failed`, `cycles++`, `next_retry_at = now + backoff(cycles)`; после истечения срока трек снова пробуется с первого рецепта. Отмена контекста (SIGINT/SIGTERM) не сжигает попытку.
- `needs_manual`: выставляется только когда все рецепты исчерпаны и последний из них — ручной (явный `manual`, неизвестный тип, не настроенный slskd) или рецептов нет; ошибка ручного разбора на одном рецепте сразу переводит обработку к следующему `alt_sources` без ожидания backoff. `needs_manual` автоматически не повторяется, пока не передан `--retry-manual`.
- `--limit N` ограничивает число попыток за проход; остальные недостающие треки остаются `pending` в state.
- `--dry-run` только логирует план (какой рецепт и статус), не вызывает исполнителей, не создаёт каталоги/файлы, не открывает/не блокирует state (`.lock` тоже не создаётся) и не пишет state; state открывается read-only, где `Set`/`Save` возвращают ошибку.

State — один JSON-файл (атомарная запись tmp + `fsync` + `rename`, права 0600) под `flock`:

```json
{
  "version": 1,
  "updated_at": "2026-12-29T12:00:00Z",
  "tracks": {
    "trk_RUUM72100689": {
      "isrc": "RUUM72100689",
      "status": "done",
      "recipe_index": 0,
      "attempts": 0,
      "cycles": 0,
      "imported_path": "LILDRUGHILL/glow/01 - Но уже.flac",
      "source_type": "torrent",
      "torrent_hash": "0123456789abcdef0123456789abcdef01234567",
      "sha256": "…",
      "size_bytes": 32123456,
      "mtime_unix_nano": 1798545600000000000,
      "codec": "flac",
      "format": "flac",
      "sample_rate": 44100,
      "channels": 2,
      "bits": 16,
      "duration_ms": 125434,
      "lossy": false,
      "done_at": "2026-12-29T12:00:00Z"
    }
  }
}
```

Поля `torrent_hash` (разрешённый infohash текущего torrent-рецепта для повторного `Fetch`/`Cleanup`, включая `.torrent`-URL без infohash) и `cleanup_hash` (хеш торрента, который ещё нужно остановить/удалить после ошибки `Cleanup` или падения процесса) опциональны и появляются только у torrent-рецептов; `cleanup_hash` повторно обрабатывается в начале следующего прохода.

Фетчер **не** пишет op-log на сервер: результат (`path`, `sha256`, `size_bytes`, `format`) лежит в state и в структурных логах; отправка `add/update` op в `ponify-syncd` — задача синк-клиента/приложения (см. `ARCHITECTURE.md` §4.5).

Логи — JSON в stderr через `log/slog`. Логируются старт/стоп, проход и счётчики, смены статусов, ошибки и длительности; **не** логируются пароли, API-ключи, bearer-токены, cookie и query-параметры URL http-рецептов (URL логируется без userinfo/query).

## systemd user timer

Юниты лежат в `deploy/`:

```sh
mkdir -p ~/.config/systemd/user ~/.config/ponify ~/.local/share/ponify
cp deploy/ponify-fetcher.service deploy/ponify-fetcher.timer ~/.config/systemd/user/
cp deploy/config.example.json ~/.config/ponify/fetcher.json   # поправить пути/секреты
systemctl --user daemon-reload
systemctl --user enable --now ponify-fetcher.timer
systemctl --user list-timers ponify-fetcher.timer
journalctl --user -u ponify-fetcher.service -f
```

`ponify-fetcher.service` — `Type=oneshot`, запускает `sync --snapshot %h/.local/share/ponify/snapshot.jsonl`; `--config` не передаётся, поэтому конфиг `~/.config/ponify/fetcher.json` необязателен (читается, только если существует). `ponify-fetcher.timer` — `OnBootSec=2min`, `OnUnitActiveSec=10min`, `Persistent=true`. Для снимка с сервера замените аргументы на `--server ... --token-file`-подобный вариант через `EnvironmentFile=%h/.config/ponify/env` (`PONIFY_TOKEN=...`) и `--server http://...` (переменные `PONIFY_SERVER`/`PONIFY_TOKEN` читаются автоматически). Альтернатива таймеру — один долгоживущий процесс `--watch --interval 10m` (например, отдельный user service с `Restart=on-failure`).

## Termux / Android

- Сборка/установка: `go build` (или готовый arm64-бинарник) в `~/bin/ponify-fetcher`; `pkg install ffmpeg flac python` (ffprobe/ffmpeg/flac обязательны для верификации), `pip install -U "yt-dlp[default]"`, `pkg install deno` или `nodejs-lts` (для yt-dlp), при желании `pkg install aria2` (не требуется — http-исполнитель использует net/http).
- Библиотека: `~/storage/shared/Music/Ponify` (после `termux-setup-storage`), incoming — рядом или в `$HOME/incoming` (межфС-импорт поддержан атомарным копированием, но лучше держать incoming на той же ФС). State и конфиг — в `$HOME/.local/state/ponify-fetcher/state.json` и `$HOME/.config/ponify/fetcher.json` (там работает `flock` и атомарный `rename`).
- После импорта: `termux-media-scan -r ~/storage/shared/Music/Ponify` (или `am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d file://...`), чтобы плеер (Auxio/Musicolet) увидел файлы.
- Запуск по расписанию: `termux-job-scheduler --script ~/bin/ponify-sync.sh --period-ms 900000 --persisted true --network unmetered` (минимум 15 минут; Doze может откладывать); надёжный ручной триггер — Termux:Widget или `RUN_COMMAND`-интент из patched-приложения (`com.termux.permission.RUN_COMMAND`, `allow-external-apps=true`).
- Soulseek на Android — `slskd.mode: "manual"` (или пустой `slskd.url`), треки помечаются `needs_manual` и разбираются вручную в Seeker; после ручного добавления файла в библиотеку следующий проход сам пометит трек `done` по `path`/`sha256`/длительности.
- yt-dlp на Android отдаёт только lossy (Opus/AAC); если в манифесте `format: flac` и `sha256`, fallback на YouTube не пройдёт проверку формата/sha — это честно помечается ошибкой/`needs_manual` (см. компромиссы).

## Тесты

`go test ./...` — полностью герметичные, без сети и реальных загрузок:

- `internal/config` — дефолты, JSON/duration, env-override (включая `PONIFY_YOUTUBE_PROXY`), password_file, валидация (`qbt.metadata_timeout > 0`, схемы/host `youtube.proxy` без утечки пароля в ошибках), отклонение неизвестных полей (включая `http.max_size_bytes`);
- `internal/sanitize` — санитизация URL/ошибок (`URL`, `URLString`, `HTTPError` с сохранением `Unwrap`, `TextURLs`), отсутствие query/userinfo/секретов;
- `internal/manifest` — JSONL/JSON-снимок/массив, `/v1/snapshot` через `httptest` (Bearer), безопасность путей, вывод пути;
- `internal/state` — атомарная запись, повторное открытие, `flock`-конфликт, битый файл;
- `internal/importer` — rename, перезапись, EXDEV-fallback, path traversal, проверка размера;
- `internal/verify` — фейковые `ffprobe`/`ffmpeg`/`flac` в PATH: успешный FLAC, границы ±3000 мс, несоответствие формата/sha, падение `flac -t`/`ffmpeg`, таймаут;
- `internal/tagwriter` — фейковый `ffmpeg` (аргументы, ffmetadata, атомарная замена/очистка tmp, ошибка/таймаут не портит оригинал), скачивание обложки через `httptest` (jpeg/png, 404, не-картинка, лимит байт, недопустимый URL, таймаут), Opus `METADATA_BLOCK_PICTURE` vs FLAC/MP3 `attached_pic`, экранирование многострочного `lyrics`; реальный smoke-тест с настоящими `ffmpeg`/`ffprobe` (FLAC/Opus/MP3: теги, обложка attached_pic, ISRC, lyrics; пропускается, если утилит нет в PATH);
- `internal/qbit` — `httptest`-мок qBittorrent: логин/cookie, add запущенным (`paused=false`/`stopped=false`), files, filePrio, start/stop/delete, повторный логин после 403, отсутствие пароля/cookie в логах и ошибках;
- `internal/executors` — выбор файлов торрента по именам/подстрокам/glob/regex/названию; полный цикл торрента с моком qBittorrent (add running → ожидание filelist → stop → filePrio → start, отложенный filelist, таймаут метаданных → stop/delete только добавленного, асинхронное появление хеша `.torrent`-URL через `ListHashes`, таймаут/ошибка/неоднозначность поиска хеша, повторный `Fetch` без дублирующего `add`, `Cleanup`/`RestoreHash` по запомненному хешу, завершённый существующий без файла/с priority 0, ожидание `error`/`missingFiles` в `waitStopped`, cleanup: stop при `delete_after_import=false` / delete с файлами при `true`, распознавание состояний 4.x/5.x); yt-dlp фейковый скрипт (youtube и soundcloud: аргументы, `--proxy` до `--`, качество из рецепта, scsearch, ошибки с маскировкой прокси/секретов, таймаут, запрет lossless включая `wave`); slskd `httptest`-мок (поиск, ожидание ответов с изменением содержимого/таймаутом/отменой контекста, выбор peer/remote_path/длительности/качества, приоритет `findDownloaded` по размеру/peer/свежести, трансфер, manual-режим, обязательность авторизации, кэш токена и 401, таймауты запросов); http (Range-резюм 206, игнор Range 200, 416, 500, лимит размера, таймаут с сохранением `.part`);
- `internal/engine` — сквозные сценарии с фейковыми утилитами: http → проверка → атомарный импорт → `done`, идемпотентность/повторная докачка после удаления, dry-run без побочных эффектов, backoff/attempts/failed-циклы, fallback рецептов (включая manual → alt), ошибка проверки, Cleanup после успешного Fetch при ошибке Verify/Import (retry/alt/исчерпание), повтор очистки по сохранённому хешу и восстановление хеша после рестарта, YouTube/SoundCloud lossy=true/запрет lossless и fallback, отсутствие секрета прокси в LastError/state/логах, локальное наличие по sha/размеру/длительности, `--limit`/`--only`, path traversal, вывод пути, очистка workdir, отсутствие секретов в логах/state, отмена контекста; `cmd` — env-секреты не попадают в usage, dry-run не создаёт каталоги/state/.lock.

## Компромиссы и что не проверено вживую

- **Состояние — JSON + `flock`, а не SQLite**: очередь маленькая (тысячи записей), JSON проще, атомарен и без внешних зависимостей/сборки C; минус — полная перезапись файла на каждое изменение статуса (для 1745 треков это единицы МБ, приемлемо) и отсутствие истории переходов.
- **Теги и обложка**: реальный smoke покрывает FLAC/Opus/MP3; для прочих контейнеров (m4a/wav/...) попытка тегирования выполняется тем же путём, при ошибке `ffmpeg` импорт не блокируется (Warn). Для Opus обложка хранится в `METADATA_BLOCK_PICTURE` (ffprobe показывает её как `attached_pic`-поток, но `format_tags` у Ogg пуст — теги лежат в `stream_tags` аудиопотока). Скачивание обложки идёт без bearer-токена и без прокси-настроек (обычный `net/http`), только HTTPS (HTTP — для localhost в тестах).
- **Фетчер не пишет манифест/ops**: он пишет только свой state и файлы; интеграция с op-log (`add/update` с `path/sha256/size`) остаётся синк-клиенту. Поэтому `sha256`/`format` в манифесте должны соответствовать ожидаемому результату: при заданном `sha256` верификация строго требует совпадения (`verify.ignore_manifest_sha256` отключает), при заданном `format` — совпадения формата. Для lossy-fallback (YouTube/Soulseek при `format: flac`) это осознанно приводит к ошибке/`needs_manual`, а не к тихой подмене качества.
- **qBittorrent**: API проверен только на httptest-моке; реальный qBittorrent 5.2.4 не запускался — живая проверка 5.2.4 обязательна. Новый торрент добавляется запущенным (`paused=false`, `stopped=false`), filelist ждётся опросом `Files`/`Info` до `qbt.metadata_timeout`, затем `stop` с ожиданием `paused*`/`stopped*` (4.x/5.x), `filePrio` и `start`; завершение ждётся по прогрессу выбранного файла; при `delete_after_import=false` выполняется `stop` (seeding off). Для `.torrent`-URL без `infohash` `ListHashes` опрашивается до `metadata_timeout` в ожидании ровно одного нового хеша (несколько новых — ошибка неоднозначности, чужие не удаляются); если хеш так и не найден из-за ошибки/таймаута, остановить/удалить конкретный торрент невозможно — ошибка логируется. Хеш сохраняется в state и восстанавливается после рестарта; `Cleanup` вызывается и на ошибках Verify/Import после Fetch, а его ошибка сохраняется в `cleanup_hash` и повторяется на следующем проходе (если очистка не удалась и хеш неизвестен, повтор возможен только со следующим Fetch/очисткой). Возможные отличия: формат `id` в `filePrio` (`|` — по докам Web API v2), `save_path` в `info` для single-file торрентов, необходимость `Referer`/CSRF (передаётся).
- **slskd**: эндпоинты `/api/v0/searches`, `/responses`, `/transfers/downloads/{peer}` и формат состояния трансфера (`Completed, Succeeded` и т.п.) реализованы по документации/типичным ответам slskd и проверены на httptest-моке; живой slskd не поднимался. Расположение готового файла в `slskd.downloads_dir` ищется по basename (и размеру), а не по внутренней раскладке slskd — при конфликте одинаковых имён выбирается самый свежий/с нужным размером. Авторизация `POST /api/v0/session` кэширует токен до 401, таймауты запросов покрыты тестами на моках.
- **yt-dlp**: реальные загрузки не запускались; аргументы (включая `--proxy`) и разбор `after_move:filepath` проверены фейковым скриптом. На практике нужны актуальный yt-dlp, JS-рантайм (Deno/Node) и PO-token-провайдер; для YouTube может понадобиться SOCKS5/HTTP-прокси (`youtube.proxy`/`PONIFY_YOUTUBE_PROXY`); загрузки с ограничениями/бот-чеком будут ошибкой рецепта → следующие рецепты/`failed`.
- **Торрент-выбор**: при пустом `files[]` используется эвристика по токенам названия/артиста и предпочтению lossless; сложные дискографии/неоднозначные имена могут потребовать явного `files[]`.
- **HTTP-резюм** живёт в workdir `<incoming>/.work/<track>-<recipeIndex>-<hash8 рецепта>`; очистка сверяет точный формат имени (`<sanitized>-<digits>-<16hex>`), чтобы не задеть чужие каталоги; при смене рецепта/исчерпании/успехе/ручном разборе каталоги трека удаляются, при retry с тем же рецептом — сохраняются для докачки. Таймаут общий на всю загрузку (не idle-таймаут).
- **Секреты**: пароль qBittorrent, API-ключ slskd и значение/userinfo `youtube.proxy` не логируются (только `proxy=on/off`); URL http-рецептов, ошибки `url.Error`, stderr yt-dlp и `LastError`/state санитизируются (без query/userinfo/токенов). Содержимое манифеста (названия треков, пути) логируется — это не секреты.
- **Проверено вживую**: сборка `go build`/`go vet`/`go test ./...`, запуск `--version/--help`; реальные qBittorrent, slskd, yt-dlp, торрент/YouTube-загрузки, ffprobe/ffmpeg/flac на настоящем аудио и Android/Termux не запускались (по условию задачи и из-за отсутствия slskd/aria2c в окружении).
