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

`tracker_matches.json` — проверенные .torrent файл-листы RuTracker/NNM-Club и
смерженные lossless-матчи apibay (тип `torrent`, infohash/magnet/url/files/quality),
а также студийные находки archive.org (тип `http`: `identifier`, `file_url`,
прямой `url` файла + `details_url` страницы item, `files`, `quality`, `trust`;
без `infohash`/`magnet`). live/demo/bootleg-находки archive.org не мержатся.
`build_sources.py` для `type=http` кладёт в `best_candidate`/`candidates`
прямой URL (`url = file_url or url`, `source_verified=true`), выставляет
`coverage_class=lossless`, `coverage_detail=lossless_other` и формирует в
манифесте рецепт `{"type":"http","url":"https://archive.org/download/..."}`.
Если файла нет, сборка работает как раньше.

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

## Поиск LOSSLESS (FLAC/ALAC/WAV/APE/WV) на RuTracker/NNM-Club

```bash
python3 sources/scripts/tracker_lossless_search.py \
  --artifact-dir artifacts/lossless-search-<timestamp> \
  --pause 1.0 --time-budget 480
# resume: повторный запуск с тем же --artifact-dir продолжает с state.json
# для широкого прохода без альбомных запросов:
#   --no-album-queries --max-title-queries 0
# только посчитать/слить state и пересобрать tracker_matches.json:
#   --report-only
```

- Берёт треки с `coverage_class != "lossless"` из `sources/sources.jsonl`,
  группирует по основному артисту (приоритет — рок и крупные артисты),
  ищет на RuTracker/NNM-Club (`nm=<artist>`, при необходимости
  `<artist> <album>` и `<title>`), отбирает только темы с lossless-метками
  (`FLAC`, `ALAC`, `lossless`, `WAV`, `AIFF`, `APE`, `WV`, `CD-Rip`,
  `tracks+.cue`, `image+.cue`, `Hi-Res`), игнорируя MP3-only и видео-раздачи.
- По каждой теме скачивает `.torrent` авторизованной cookie-сессией
  (`curl -b`), парсит файл-лист/infohash, матчит треки (нормализация из
  `match_v2.py`), отбрасывает lossy-файлы, live/remix/трибьюты/каверы.
- Сырьё и доказательства: `artifacts/lossless-search-<ts>/raw/{rutracker,nnmclub}/`
  (`search/*.html`, `torrents/*.torrent`), `search_log.jsonl`, `run_log.jsonl`,
  `state.json`, `summary.json`, `backup/tracker_matches.json`.
- Лимиты нагрузки: `nice -n 19`, пауза `--pause` (1–2 с), без параллельных
  запросов, при 403/429/503 пауза и один повтор. Аудио не скачивается.
- Мержит новые матчи в `sources/work/tracker_matches.json`, не теряя старые
  кандидаты/раздачи и не дублируя по `(infohash, files)`; после сбора:
  `python3 sources/scripts/build_sources.py`.
- Ключевые опции: `--time-budget` (сек, 0 = без лимита), `--max-artists`,
  `--artists "A,B"`, `--max-topics` (5), `--priority-topics` (14),
  `--max-pages` / `--priority-pages`, `--max-album-queries`,
  `--no-album-queries`, `--max-title-queries`, `--report-only`.
- Cookies читаются только через `curl -b ~/.config/ponify/cookies/*.cookies.txt`;
  значения cookie не читаются и не логируются. Секретов в артефактах нет.
