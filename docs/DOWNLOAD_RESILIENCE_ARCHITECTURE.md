# Архитектура отказоустойчивого скачивания треков Ponify (Download Resilience Architecture)

> Спроектировано для максимальной отказоустойчивости загрузок: адаптивное чанковое скачивание с `.part.meta` докачкой, серверный multi-source proxy с `ytsearch1:` и кэшем URL, клиентский пул релеев с Circuit Breaker.

## 1. Ключевые принципы
1. **Zero-Waste Progress** — обрыв TCP/TLS на середине файла или чанка не теряет уже скачанные байты (`.part` + `.part.meta`, `Range: bytes=start-end`).
2. **Adaptive Chunking** — адаптивный размер чанка (`1 MiB` → `512 KiB` → `256 KiB` → `128 KiB`).
3. **Multi-Source & Multi-Relay Cascade** — локальный кэш → `HTTP` → `Torrent` → `YouTube` → `AudioSourceRegistry` → `/v1/proxy/download` по пулу релеев с `ytsearch1:` фоллбэком.
4. **Zero-Disk Server Proxy** — сервер не пишет аудио на диск, кэшируя только resolved URL в RAM (`10m` TTL).
5. **Strict Security & Quality Invariants** — SSRF/DNS-защита, HTTPS-only, запрет lossy при `LOSSLESS_ONLY`, строгий прокси-контур при `PonifyProxyMode.ALWAYS`.

## 2. Серверная часть (`GET /v1/proxy/download`)
- `selectProxyCandidates`: перебор всех `http` и `youtube` источников из `Source` + `AltSources`, плюс синтетический `ytsearch1:<artists> - <title>` / `<ISRC>` при `quality != "lossless"`.
- `proxyResolveCache`: in-memory TTL `10m`, max `512` записей, sticky-индекс рабочего кандидата между Range-чанками, инвалидация при `403`/`404`/`410`.
- `SetWriteDeadline(time.Time{})` до `yt-dlp`, внутренние upstream-ретраи (`ProxyUpstreamRetries = 2`), синтетический strong `ETag` (`"ponify-..."`) с локальной проверкой `If-Range`, заголовки `X-Ponify-Proxy-Source` (`http`/`youtube`/`ytsearch`) и `X-Ponify-Source-Index`.
- Лимиты: `ProxyMaxGlobal = 16`, `ProxyMaxPerUser = 4`, отдельный rate-limiter `1200 req/min` (burst `120`).

## 3. Клиентская часть (`ChunkedDownloadClient` + `ProxyRelayPool`)
- `ChunkedDownloadClient`: ступени `1 MiB` / `512 KiB` / `256 KiB` / `128 KiB`, атомарный `.part.meta`, crash-safe `truncate`, обработка `206`/`200` (No-Range fallback)/`416`/`If-Range`, сохранение частичного прогресса при обрыве посреди чанка.
- `ProxyRelayPool`: список `serverUrl` + `ponify_proxy_mirrors`, Circuit Breaker (`CLOSED` / `OPEN` / `HALF_OPEN`), EWMA score, All-OPEN safety valve.
- Caddy на VDS-релеях (`*.broodmother.me`): `flush_interval -1`, без Cloudflare перед аудио-потоком.
