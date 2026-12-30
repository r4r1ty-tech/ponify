#!/usr/bin/env python3
"""Обогащение catalog.jsonl обложками (artwork_url) через Deezer API и iTunes Search.

Для каждого уникального альбома из `sources/work/deezer_meta.jsonl` запрашивает
`https://api.deezer.com/album/<album_id>` и берёт `cover_big` (500x500), при его
отсутствии — `cover_xl`/`cover_medium`/`cover_small`. Результат кешируется в
`artwork_cache.json`. Для треков без Deezer-альбома или без обложки используется
fallback: iTunes Search API (`artworkUrl100` -> `600x600bb`).

Существующие non-null `artwork_url` в catalog.jsonl не перезаписываются.
Запись catalog.jsonl и кеша атомарная (tmp + fsync + os.replace).
"""

from __future__ import annotations

import argparse
import json
import logging
import os
import re
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from collections import Counter
from pathlib import Path
from typing import Any, Callable, Mapping

LOGGER = logging.getLogger("ponify.fetch_artwork")

ROOT = Path(__file__).resolve().parent.parent
DEFAULT_CATALOG = ROOT / "catalog.jsonl"
DEFAULT_DEEZER_META = ROOT / "sources" / "work" / "deezer_meta.jsonl"
DEFAULT_CACHE = ROOT / "sources" / "work" / "artwork_cache.json"
DEEZER_ALBUM_URL = "https://api.deezer.com/album/{album_id}"
ITUNES_SEARCH_URL = "https://itunes.apple.com/search"
USER_AGENT = "PonifyArtwork/0.1 (+https://github.com/r4r1ty-tech/ponify)"
MAX_URL_BYTES = 2048
DEEZER_COVER_KEYS = ("cover_big", "cover_xl", "cover_medium", "cover_small")
ITUNES_SIZE_RE = re.compile(r"\d+x\d+bb")


class FetchError(RuntimeError):
    """Ошибка сетевого запроса или разбора ответа."""


def is_valid_artwork_url(url: Any) -> bool:
    """Проверить, что значение — допустимый абсолютный http(s) URL обложки."""
    if not isinstance(url, str) or not url or url != url.strip():
        return False
    if len(url.encode("utf-8")) > MAX_URL_BYTES:
        return False
    if any(ord(ch) < 0x20 or ord(ch) == 0x7F or ch.isspace() for ch in url):
        return False
    try:
        parsed = urllib.parse.urlsplit(url)
    except ValueError:
        return False
    if parsed.scheme not in {"http", "https"}:
        return False
    if not parsed.hostname:
        return False
    if parsed.username is not None or parsed.password is not None:
        return False
    return True


def artwork_domain(url: str) -> str:
    """Вернуть hostname URL обложки (или пустую строку)."""
    try:
        return urllib.parse.urlsplit(url).hostname or ""
    except ValueError:
        return ""


def select_deezer_cover(payload: Any) -> str | None:
    """Выбрать URL обложки из ответа Deezer (cover_big -> xl -> medium -> small)."""
    if not isinstance(payload, dict):
        return None
    if "error" in payload and payload.get("error"):
        return None
    for key in DEEZER_COVER_KEYS:
        value = payload.get(key)
        if is_valid_artwork_url(value):
            return value
    return None


def select_itunes_artwork(payload: Any) -> str | None:
    """Выбрать обложку 600x600 из ответа iTunes Search API."""
    if not isinstance(payload, dict):
        return None
    results = payload.get("results")
    if not isinstance(results, list):
        return None
    for item in results:
        if not isinstance(item, dict):
            continue
        raw = item.get("artworkUrl100")
        if not isinstance(raw, str) or not raw:
            continue
        url = raw.replace("100x100bb", "600x600bb")
        if "100x100bb" in url:
            url = ITUNES_SIZE_RE.sub("600x600bb", url, count=1)
        if is_valid_artwork_url(url):
            return url
    return None


def normalize_isrc(value: Any) -> str:
    """Нормализовать ISRC (TrimSpace + upper)."""
    if not isinstance(value, str):
        return ""
    return value.strip().upper()


def load_deezer_meta(path: Path) -> dict[str, int]:
    """Прочитать deezer_meta.jsonl и вернуть соответствие ISRC -> album_id."""
    mapping: dict[str, int] = {}
    with path.open("r", encoding="utf-8") as handle:
        for line_no, line in enumerate(handle, start=1):
            stripped = line.strip()
            if not stripped:
                continue
            try:
                row = json.loads(stripped)
            except json.JSONDecodeError as exc:
                raise ValueError(f"Некорректный JSON в {path}:{line_no}: {exc}") from exc
            if not isinstance(row, dict):
                raise ValueError(f"Строка {path}:{line_no} должна быть JSON-объектом")
            isrc = normalize_isrc(row.get("isrc"))
            album_id = row.get("album_id")
            if not isrc or album_id in (None, ""):
                continue
            try:
                album_id_int = int(album_id)
            except (TypeError, ValueError):
                continue
            if album_id_int <= 0:
                continue
            mapping.setdefault(isrc, album_id_int)
    LOGGER.info("Загружено Deezer meta: %d уникальных ISRC с album_id (%s)", len(mapping), path)
    return mapping


def load_catalog(path: Path) -> list[dict[str, Any]]:
    """Прочитать catalog.jsonl."""
    rows: list[dict[str, Any]] = []
    with path.open("r", encoding="utf-8") as handle:
        for line_no, line in enumerate(handle, start=1):
            stripped = line.strip()
            if not stripped:
                continue
            try:
                row = json.loads(stripped)
            except json.JSONDecodeError as exc:
                raise ValueError(f"Некорректный JSON в {path}:{line_no}: {exc}") from exc
            if not isinstance(row, dict):
                raise ValueError(f"Строка {path}:{line_no} должна быть JSON-объектом")
            rows.append(row)
    LOGGER.info("Прочитано записей каталога: %d из %s", len(rows), path)
    return rows


def empty_cache() -> dict[str, Any]:
    """Пустая структура кеша обложек."""
    return {"version": 1, "deezer": {}, "itunes": {}}


def load_cache(path: Path) -> dict[str, Any]:
    """Загрузить кеш (отсутствующий файл => пустой кеш)."""
    if not path.is_file():
        return empty_cache()
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ValueError(f"Не удалось прочитать кеш {path}: {exc}") from exc
    if not isinstance(raw, dict):
        raise ValueError(f"Кеш {path} должен быть JSON-объектом")
    cache = empty_cache()
    for section in ("deezer", "itunes"):
        values = raw.get(section) or {}
        if not isinstance(values, dict):
            raise ValueError(f"Кеш {path}: секция {section} должна быть объектом")
        cache[section] = {str(key): value for key, value in values.items()}
    return cache


def atomic_write_text(path: Path, text: str) -> None:
    """Атомарно записать UTF-8 текст (tmp + fsync + os.replace)."""
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=path.parent)
    tmp_path = Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(text)
            handle.flush()
            os.fsync(handle.fileno())
        os.chmod(tmp_path, 0o644)
        os.replace(tmp_path, path)
    except BaseException:
        tmp_path.unlink(missing_ok=True)
        raise


def write_catalog_atomic(path: Path, records: list[dict[str, Any]]) -> None:
    """Атомарно записать catalog.jsonl (по одной JSON-записи в строке)."""
    payload = "".join(json.dumps(record, ensure_ascii=False) + "\n" for record in records)
    atomic_write_text(path, payload)
    LOGGER.info("Записано %d записей каталога в %s", len(records), path)


def write_cache_atomic(path: Path, cache: Mapping[str, Any]) -> None:
    """Атомарно записать кеш обложек."""
    payload = json.dumps(cache, ensure_ascii=False, indent=2, sort_keys=True) + "\n"
    atomic_write_text(path, payload)
    LOGGER.info("Кеш обложек сохранён: %s", path)


def fetch_json(
    url: str,
    *,
    timeout: float = 15.0,
    retries: int = 2,
    sleep_fn: Callable[[float], None] = time.sleep,
) -> Any:
    """GET JSON с ограниченными ретраями (сеть/5xx; 4xx не ретраятся)."""
    last_error: Exception | None = None
    for attempt in range(retries + 1):
        try:
            request = urllib.request.Request(
                url,
                headers={"User-Agent": USER_AGENT, "Accept": "application/json"},
            )
            with urllib.request.urlopen(request, timeout=timeout) as response:
                status = getattr(response, "status", 200)
                if status != 200:
                    raise FetchError(f"HTTP {status}")
                body = response.read(4 * 1024 * 1024)
            return json.loads(body.decode("utf-8"))
        except urllib.error.HTTPError as exc:
            last_error = exc
            if 400 <= exc.code < 500:
                break
        except Exception as exc:  # noqa: BLE001 - сетевые/JSON ошибки ретраятся
            last_error = exc
        if attempt < retries:
            sleep_fn(min(2.0, 0.5 * (2**attempt)))
    raise FetchError(f"request failed for {url}: {type(last_error).__name__}: {last_error}")


def new_stats() -> dict[str, Any]:
    """Создать словарь статистики обогащения."""
    return {
        "total_rows": 0,
        "processed_rows": 0,
        "preserved_existing": 0,
        "assigned_deezer": 0,
        "assigned_itunes": 0,
        "no_artwork": 0,
        "deezer_requests": 0,
        "deezer_cache_hits": 0,
        "deezer_cache_misses": 0,
        "deezer_no_cover": 0,
        "deezer_errors": 0,
        "itunes_requests": 0,
        "itunes_cache_hits": 0,
        "itunes_cache_misses": 0,
        "itunes_errors": 0,
        "itunes_no_result": 0,
        "errors": 0,
        "domains": {},
        "schemes": {},
    }


def enrich_catalog(
    records: list[dict[str, Any]],
    isrc_to_album: Mapping[str, int],
    cache: dict[str, Any],
    *,
    fetch_fn: Callable[[str], Any] = fetch_json,
    sleep_fn: Callable[[float], None] = time.sleep,
    sleep_seconds: float = 0.3,
    limit: int | None = None,
    dry_run: bool = False,
) -> tuple[dict[str, Any], bool]:
    """Обогатить записи каталога artwork_url; вернуть (stats, cache_dirty).

    Записи изменяются на месте. При dry_run кеш в памяти может пополняться,
    но на диск ничего не пишется (решение о записи принимает main).
    """
    stats = new_stats()
    stats["total_rows"] = len(records)
    deezer_cache: dict[str, Any] = cache.setdefault("deezer", {})
    itunes_cache: dict[str, Any] = cache.setdefault("itunes", {})
    dirty = False
    network_calls = 0
    failed_albums: set[str] = set()
    failed_itunes: set[str] = set()
    domains: Counter[str] = Counter()
    schemes: Counter[str] = Counter()

    def paced_fetch(url: str) -> Any:
        nonlocal network_calls
        if network_calls > 0 and sleep_seconds > 0:
            sleep_fn(sleep_seconds)
        network_calls += 1
        return fetch_fn(url)

    selected = records[:limit] if limit is not None else records
    for index, row in enumerate(selected, start=1):
        stats["processed_rows"] += 1
        existing = row.get("artwork_url")
        if isinstance(existing, str) and existing.strip():
            # Существующий non-null artwork_url не перезаписываем.
            stats["preserved_existing"] += 1
            if is_valid_artwork_url(existing):
                domains[artwork_domain(existing)] += 1
                schemes[urllib.parse.urlsplit(existing).scheme] += 1
            continue

        final_url: str | None = None
        source: str | None = None
        isrc = normalize_isrc(row.get("isrc"))
        album_id = isrc_to_album.get(isrc) if isrc else None
        if album_id is not None:
            key = str(album_id)
            if key in deezer_cache:
                stats["deezer_cache_hits"] += 1
                candidate = deezer_cache[key]
                if candidate is None or is_valid_artwork_url(candidate):
                    final_url = candidate
                    if final_url is not None:
                        source = "deezer"
            else:
                stats["deezer_cache_misses"] += 1
                if key in failed_albums:
                    final_url = None
                else:
                    try:
                        stats["deezer_requests"] += 1
                        payload = paced_fetch(DEEZER_ALBUM_URL.format(album_id=album_id))
                        candidate = select_deezer_cover(payload)
                        deezer_cache[key] = candidate
                        dirty = True
                        if candidate:
                            final_url = candidate
                            source = "deezer"
                        else:
                            stats["deezer_no_cover"] += 1
                    except Exception as exc:  # noqa: BLE001 - одна ошибка не валит прогон
                        failed_albums.add(key)
                        stats["deezer_errors"] += 1
                        stats["errors"] += 1
                        LOGGER.warning("Deezer album %s: ошибка запроса: %s", key, exc)

        if final_url is None:
            itunes_key = isrc or str(row.get("id") or f"row:{index}")
            if itunes_key in itunes_cache:
                stats["itunes_cache_hits"] += 1
                candidate = itunes_cache[itunes_key]
                if candidate is None or is_valid_artwork_url(candidate):
                    final_url = candidate
                    if final_url is not None:
                        source = "itunes"
            else:
                stats["itunes_cache_misses"] += 1
                artists = row.get("artists") or []
                artist = str(artists[0]).strip() if isinstance(artists, list) and artists else ""
                title = str(row.get("title") or "").strip()
                if title and itunes_key not in failed_itunes:
                    term = f"{artist} {title}".strip()
                    query = urllib.parse.urlencode({"term": term, "entity": "song", "limit": 1})
                    try:
                        stats["itunes_requests"] += 1
                        payload = paced_fetch(f"{ITUNES_SEARCH_URL}?{query}")
                        candidate = select_itunes_artwork(payload)
                        itunes_cache[itunes_key] = candidate
                        dirty = True
                        if candidate:
                            final_url = candidate
                            source = "itunes"
                        else:
                            stats["itunes_no_result"] += 1
                    except Exception as exc:  # noqa: BLE001
                        failed_itunes.add(itunes_key)
                        stats["itunes_errors"] += 1
                        stats["errors"] += 1
                        LOGGER.warning("iTunes %s: ошибка запроса: %s", itunes_key, exc)
                else:
                    itunes_cache[itunes_key] = None
                    dirty = True
                    stats["itunes_no_result"] += 1

        row["artwork_url"] = final_url
        if final_url is not None:
            if source == "deezer":
                stats["assigned_deezer"] += 1
            elif source == "itunes":
                stats["assigned_itunes"] += 1
            domains[artwork_domain(final_url)] += 1
            schemes[urllib.parse.urlsplit(final_url).scheme] += 1
        else:
            stats["no_artwork"] += 1

        if stats["processed_rows"] % 100 == 0:
            LOGGER.info(
                "Обработано %d/%d: deezer=%d itunes=%d null=%d preserved=%d errors=%d",
                stats["processed_rows"],
                len(selected),
                stats["assigned_deezer"],
                stats["assigned_itunes"],
                stats["no_artwork"],
                stats["preserved_existing"],
                stats["errors"],
            )

    stats["domains"] = dict(sorted(domains.items()))
    stats["schemes"] = dict(sorted(schemes.items()))
    if dry_run:
        dirty = False
    return stats, dirty


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--catalog", type=Path, default=DEFAULT_CATALOG, help="Входной/выходной catalog.jsonl")
    parser.add_argument(
        "--deezer-meta",
        type=Path,
        default=DEFAULT_DEEZER_META,
        help="JSONL с deezer_meta (isrc -> album_id)",
    )
    parser.add_argument("--out", type=Path, default=None, help="Куда писать catalog.jsonl (по умолчанию = --catalog)")
    parser.add_argument("--cache", type=Path, default=DEFAULT_CACHE, help="Файл кеша обложек")
    parser.add_argument("--sleep", type=float, default=0.3, help="Пауза между сетевыми запросами, сек")
    parser.add_argument("--limit", type=int, default=None, help="Обработать только первые N записей каталога")
    parser.add_argument("--dry-run", action="store_true", help="Не записывать каталог и кеш")
    parser.add_argument(
        "--stats-json",
        "--json",
        dest="stats_json",
        action="store_true",
        help="Напечатать статистику JSON в stdout",
    )
    parser.add_argument("-v", "--verbose", action="store_true", help="Подробные логи")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    logging.basicConfig(
        level=logging.DEBUG if args.verbose else logging.INFO,
        format="%(asctime)s %(levelname)s %(name)s: %(message)s",
        stream=sys.stderr,
    )
    if args.limit is not None and args.limit < 0:
        LOGGER.error("--limit не может быть отрицательным: %d", args.limit)
        return 2
    if args.sleep < 0:
        LOGGER.error("--sleep не может быть отрицательным: %s", args.sleep)
        return 2
    if not args.catalog.is_file():
        LOGGER.error("Не найден каталог: %s", args.catalog)
        return 2
    if not args.deezer_meta.is_file():
        LOGGER.error("Не найден deezer_meta: %s", args.deezer_meta)
        return 2
    out_path = args.out if args.out is not None else args.catalog
    try:
        records = load_catalog(args.catalog)
        isrc_to_album = load_deezer_meta(args.deezer_meta)
        cache = load_cache(args.cache)
        stats, dirty = enrich_catalog(
            records,
            isrc_to_album,
            cache,
            fetch_fn=fetch_json,
            sleep_fn=time.sleep,
            sleep_seconds=args.sleep,
            limit=args.limit,
            dry_run=args.dry_run,
        )
        stats["unique_albums_in_meta"] = len(set(isrc_to_album.values()))
        stats["cache_deezer_entries"] = len(cache.get("deezer", {}))
        stats["cache_itunes_entries"] = len(cache.get("itunes", {}))
        if args.stats_json:
            print(json.dumps(stats, ensure_ascii=False, indent=2))
        if args.dry_run:
            LOGGER.info("Dry-run: каталог и кеш не записаны; статистика: %s", stats)
            return 0
        if dirty:
            write_cache_atomic(args.cache, cache)
        write_catalog_atomic(out_path, records)
    except (ValueError, OSError, KeyError, TypeError) as exc:
        LOGGER.error("Ошибка обогащения обложками: %s", exc)
        return 1
    LOGGER.info(
        "Готово: deezer=%d itunes=%d null=%d preserved=%d errors=%d",
        stats["assigned_deezer"],
        stats["assigned_itunes"],
        stats["no_artwork"],
        stats["preserved_existing"],
        stats["errors"],
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
