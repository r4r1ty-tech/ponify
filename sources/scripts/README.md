# sources/scripts — воспроизводимая сборка карты источников T7

Все входные данные для офлайн-пересборки лежат в `sources/work/` (сырые ответы
apibay/Deezer/YouTube, `deezer_isrc.jsonl`, `matches_v2.json`). Пути в скриптах
указывают на `/home/alex/dev/spotik/sources/work`; `build_sources.py` также
понимает переменную окружения `SPOTIK_WORK`.

## Пересборка витрины (офлайн, без сети)

```bash
python3 sources/scripts/build_sources.py
# читает: catalog.jsonl, sources/work/{matches_v2.json,deezer_isrc.jsonl,
#   deezer_meta.jsonl,deezer_albums_v2.json,youtube_hits_*.jsonl}
# пишет: sources/sources.jsonl, sources/coverage.json, sources.jsonl (корень, идентично)
```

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
