# sources/scripts — воспроизводимая сборка карты источников T7

Все входные данные для офлайн-пересборки лежат в `sources/work/` (сырые ответы
apibay/Deezer/YouTube, `deezer_isrc.jsonl`, `matches_v2.json`). Пути в скриптах
указывают на `/home/alex/dev/spotik/sources/work`; `build_sources.py` также
понимает переменную окружения `SPOTIK_WORK`.

## Пересборка витрины (офлайн, без сети)

```bash
python3 sources/scripts/build_sources.py
# читает: catalog.jsonl, sources/work/{matches_v2.json,tracker_matches.json,
#   deezer_isrc.jsonl,deezer_meta.jsonl,deezer_albums_v2.json,youtube_hits_*.jsonl}
# пишет: sources/sources.jsonl, sources/coverage.json, sources.jsonl (корень, идентично)
```

`tracker_matches.json` — проверенные .torrent файл-листы RuTracker/NNM-Club
(тип `torrent`, infohash/magnet/url/files/quality). Если файла нет, сборка
работает как раньше.

## Полный цикл обновления (сеть, rate-limit)

```bash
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

Правила:
- YouTube считается подтверждённым только при `duration_ok_3s=true`
  (`|Δ| <= 3000 мс`) и `title_ratio >= 0.5`; иначе кандидат `found=false`,
  `search_only=true`, `confidence=low`, `verified=false`, `mismatch_reasons[]`.
- Альбомы: при `catalog_tracks > 1` и `total_tracks < 2` это аномалия Deezer —
  `deezer_total_tracks_anomaly=true`, `single_track_album=false`, `flag=true`,
  `reason=deezer_total_tracks_anomaly`. Синглы 1/1: `single_track_album=true`,
  `album_completion=false`.
- Секретов и cookie в `sources/` нет; доступы хранить только в
  `~/.config/spotik/accounts.env` (0600) и отдельных cookie-файлах (0600).

## Поиск на RuTracker/NNM-Club с cookie-сессией

```bash
python3 sources/scripts/tracker_cookie_search.py \
  --artifact-dir artifacts/sourcing-cookies-<timestamp> --mode both
# читает cookies только через `curl -b ~/.config/ponify/cookies/{rutracker,nnm}.cookies.txt`
# (значения cookie не читаются и не логируются), nice -n 19, пауза 1.2 с
# пишет: artifacts/sourcing-cookies-<timestamp>/{raw/,search_log.jsonl,
#   targets_*.json,tracker_matches.json} и sources/work/tracker_matches.json
```

- `--mode missing` — треки без публичного fallback (из `sources/sources.jsonl`);
  `--mode kunteynir` — все треки Kunteynir по темам RuTracker/NNM;
  цели сохраняются в `artifacts/.../targets_*.json` и переиспользуются при
  повторном запуске с тем же `--artifact-dir`.
- Сырые HTML поиска/тем и .torrent лежат в `raw/`; в `search_log.jsonl` нет
  URL с токенами и нет cookie.
- LosslessClub не поддерживается: аккаунт не авторизован.
