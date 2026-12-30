#!/usr/bin/env python3
"""Сборка album-completion.jsonl (протокол v2) из каталога и метаданных Deezer.

Для каждого полного альбома (правило >50% треков в каталоге, многотрековые,
album_completion=true, без аномалий Deezer total_tracks=1 по умолчанию) скрипт:
  * пишет update-патчи существующим трекам каталога
    ({album_completion, album_artist});
  * создаёт add-записи для недостающих треков (track_id = trk_<ISRC>, если
    известен, иначе детерминированный trk_<ULID 26 Crockford>);
  * одинаковый объект album_completion кладётся на все треки альбома.

Только стандартная библиотека Python 3.11+. Результат пишется атомарно
(tmp + fsync + os.replace). Логи — в stderr.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import logging
import os
import re
import sys
import tempfile
import unicodedata
from collections import defaultdict
from pathlib import Path
from typing import Any, Iterable

LOGGER = logging.getLogger("ponify.build_album_completion")

REPO_ROOT = Path(__file__).resolve().parent.parent
DEFAULT_CATALOG = REPO_ROOT / "catalog.jsonl"
DEFAULT_SOURCES = REPO_ROOT / "sources" / "sources.jsonl"
DEFAULT_COVERAGE = REPO_ROOT / "sources" / "coverage.json"
DEFAULT_DEEZER = REPO_ROOT / "sources" / "work" / "deezer_albums_v2.json"
DEFAULT_OUT = REPO_ROOT / "album-completion.jsonl"

ISRC_RE = re.compile(r"^[A-Z0-9]{12}$")
ULID_TRACK_RE = re.compile(r"^trk_[0-9A-HJKMNP-TV-Z]{26}$")
TRACK_ID_RE = re.compile(r"^trk_[A-Za-z0-9_-]{1,64}$")
CROCKFORD_ALPHABET = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
SECRET_KEY_PARTS = ("cookie", "token", "authorization", "password", "secret", "session", "arl")
# Историческая соль из эпохи Spotik: сохранена, чтобы детерминированные
# trk_<ULID> уже сгенерированного album-completion.jsonl не менялись.
ALBUM_MISSING_SALT = "spotik-album-missing"


def nfc(value: str) -> str:
    """Нормализовать строку в Unicode NFC."""
    return unicodedata.normalize("NFC", value)


def normalize_title_key(title: str) -> str:
    """Ключ сравнения заголовков: NFC + casefold + trim."""
    return nfc(title).casefold().strip()


def crockford_ulid_from_digest(digest: bytes) -> str:
    """Закодировать первые 16 байт sha256 в 26 символов Crockford base32."""
    if len(digest) < 16:
        raise ValueError("digest too short for ULID")
    number = int.from_bytes(digest[:16], "big")
    chars: list[str] = []
    for _ in range(26):
        chars.append(CROCKFORD_ALPHABET[number & 31])
        number >>= 5
    return "".join(reversed(chars))


def format_duration_s(duration_s: Any) -> str:
    """Стабильное строковое представление duration_s для хэша ULID."""
    if duration_s is None:
        return ""
    if isinstance(duration_s, bool):
        raise ValueError(f"Некорректная длительность missing-трека: {duration_s!r}")
    if isinstance(duration_s, int):
        return str(duration_s)
    if isinstance(duration_s, float):
        if not duration_s.is_integer():
            return repr(duration_s)
        return str(int(duration_s))
    text = str(duration_s).strip()
    return text


def missing_track_id(
    album_artist: str | None,
    album: str,
    title: str,
    duration_s: Any,
    occurrence_index: int,
) -> str:
    """Детерминированный trk_<ULID> для недостающего трека без ISRC.

    sha256("spotik-album-missing\\0" + album_artist + "\\0" + album + "\\0" +
           title_nfc_lower + "\\0" + duration_s + "\\0" + occurrence_index),
    где album_artist при null кодируется пустой строкой.
    """
    payload = (
        f"{ALBUM_MISSING_SALT}\0"
        f"{album_artist or ''}\0"
        f"{nfc(album)}\0"
        f"{nfc(title).lower()}\0"
        f"{format_duration_s(duration_s)}\0"
        f"{occurrence_index}"
    )
    digest = hashlib.sha256(payload.encode("utf-8")).digest()
    return "trk_" + crockford_ulid_from_digest(digest)


def _check_secret_keys(value: Any, path: str = "recipe", depth: int = 0) -> None:
    """Запретить секретные ключи в source/alt_sources (как на сервере)."""
    if depth > 8:
        raise ValueError(f"{path}: рецепт вложен слишком глубоко")
    if isinstance(value, dict):
        for key, item in value.items():
            lower = str(key).lower()
            for bad in SECRET_KEY_PARTS:
                if lower == bad or bad in lower:
                    raise ValueError(f"{path}: секретный ключ {key!r} запрещён")
            if not isinstance(key, str) or not key:
                raise ValueError(f"{path}: ключ рецепта должен быть непустой строкой")
            _check_secret_keys(item, f"{path}.{key}", depth + 1)
    elif isinstance(value, list):
        for index, item in enumerate(value):
            _check_secret_keys(item, f"{path}[{index}]", depth + 1)


def _validate_recipe(value: Any, path: str) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise ValueError(f"{path}: рецепт должен быть объектом")
    recipe_type = value.get("type")
    if not isinstance(recipe_type, str) or not recipe_type or len(recipe_type) > 64:
        raise ValueError(f"{path}: требуется непустое строковое поле type")
    _check_secret_keys(value, path)
    return value


def _canonical_json(value: Any) -> str:
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def load_json_file(path: Path) -> Any:
    """Прочитать JSON-файл с понятной ошибкой."""
    try:
        with path.open("r", encoding="utf-8") as handle:
            return json.load(handle)
    except json.JSONDecodeError as exc:
        raise ValueError(f"Некорректный JSON в {path}: {exc}") from exc


def load_jsonl_file(path: Path) -> list[dict[str, Any]]:
    """Прочитать JSONL-файл."""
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
                raise ValueError(f"{path}:{line_no}: ожидался JSON-объект")
            rows.append(row)
    return rows


def load_overrides(path: Path | None) -> dict[tuple[str, str], str | None]:
    """Загрузить overrides канонического album_artist.

    Форматы:
      {"overrides": [{"album_artist": "A", "album": "B", "canonical_album_artist": "C"}]}
      [{"album_artist": "A", "album": "B", "canonical_album_artist": null}]
      {"A\\u001fB": "C"} (ключ album_artist + \\x1f + album)
    """
    if path is None:
        return {}
    data = load_json_file(path)
    entries: list[tuple[str, str, str | None]] = []
    if isinstance(data, dict) and "overrides" in data:
        data = data["overrides"]
    if isinstance(data, list):
        for index, item in enumerate(data):
            if not isinstance(item, dict):
                raise ValueError(f"{path}: overrides[{index}] должен быть объектом")
            album = item.get("album")
            artist = item.get("album_artist")
            if "canonical_album_artist" in item:
                value = item.get("canonical_album_artist")
            elif "album_artist_override" in item:
                value = item.get("album_artist_override")
            elif "override" in item:
                value = item.get("override")
            else:
                raise ValueError(
                    f"{path}: overrides[{index}] требует canonical_album_artist"
                )
            if not isinstance(album, str) or not album:
                raise ValueError(f"{path}: overrides[{index}].album обязателен")
            if not isinstance(artist, str) or not artist:
                raise ValueError(f"{path}: overrides[{index}].album_artist обязателен")
            entries.append((artist, album, value))
        result: dict[tuple[str, str], str | None] = {}
        for artist, album, value in entries:
            if value is not None:
                if not isinstance(value, str) or not value:
                    raise ValueError(f"{path}: canonical_album_artist должен быть строкой или null")
                value = nfc(value)
            result[(artist, album)] = value
        return result
    if isinstance(data, dict):
        result = {}
        for raw_key, value in data.items():
            if "\x1f" in raw_key:
                artist, album = raw_key.split("\x1f", 1)
            elif "|" in raw_key:
                artist, album = raw_key.split("|", 1)
            else:
                raise ValueError(
                    f"{path}: ключ {raw_key!r} должен иметь вид 'album_artist\\x1falbum'"
                )
            if value is not None:
                if not isinstance(value, str) or not value:
                    raise ValueError(f"{path}: значение override должно быть строкой или null")
                value = nfc(value)
            result[(artist, album)] = value
        return result
    raise ValueError(f"{path}: ожидался объект или массив overrides")


def load_missing_file(path: Path | None) -> dict[tuple[str, str, str, int], dict[str, Any]]:
    """Загрузить метаданные/рецепты недостающих треков.

    Формат: {"tracks": [...]} либо [...] с объектами:
      album_artist, album, title (обязательные для сопоставления),
      occurrence_index (опционально, по умолчанию 0), isrc, artists,
      duration_s/duration_ms, track_no, disc_no, ids, source, alt_sources.
    """
    if path is None:
        return {}
    data = load_json_file(path)
    if isinstance(data, dict) and "tracks" in data:
        data = data["tracks"]
    if not isinstance(data, list):
        raise ValueError(f"{path}: ожидался список tracks или объект с ключом tracks")
    result: dict[tuple[str, str, str, int], dict[str, Any]] = {}
    for index, item in enumerate(data):
        if not isinstance(item, dict):
            raise ValueError(f"{path}: tracks[{index}] должен быть объектом")
        for required in ("album_artist", "album", "title"):
            if not isinstance(item.get(required), str) or not item.get(required, "").strip():
                raise ValueError(f"{path}: tracks[{index}].{required} обязателен")
        occurrence = item.get("occurrence_index", 0)
        if not isinstance(occurrence, int) or isinstance(occurrence, bool) or occurrence < 0:
            raise ValueError(f"{path}: tracks[{index}].occurrence_index должен быть >= 0")
        if "source" in item and item["source"] is not None:
            _validate_recipe(item["source"], f"{path}: tracks[{index}].source")
        if "alt_sources" in item and item["alt_sources"] is not None:
            if not isinstance(item["alt_sources"], list):
                raise ValueError(f"{path}: tracks[{index}].alt_sources должен быть массивом")
            for recipe_index, recipe in enumerate(item["alt_sources"]):
                _validate_recipe(
                    recipe, f"{path}: tracks[{index}].alt_sources[{recipe_index}]"
                )
        if "artists" in item and item["artists"] is not None:
            if not isinstance(item["artists"], list) or not all(
                isinstance(a, str) and a for a in item["artists"]
            ):
                raise ValueError(f"{path}: tracks[{index}].artists должен быть массивом строк")
        if "ids" in item and item["ids"] is not None:
            if not isinstance(item["ids"], dict):
                raise ValueError(f"{path}: tracks[{index}].ids должен быть объектом")
        key = (
            item["album_artist"],
            item["album"],
            normalize_title_key(item["title"]),
            occurrence,
        )
        if key in result:
            raise ValueError(f"{path}: дублирующаяся запись tracks[{index}] для {key}")
        result[key] = item
    return result


def _parse_album_selector_object(value: Any, source: str) -> tuple[str, str]:
    if isinstance(value, dict):
        artist = value.get("album_artist")
        album = value.get("album")
    elif isinstance(value, str):
        for sep in ("\x1f", "\t", "|"):
            if sep in value:
                artist, album = value.split(sep, 1)
                break
        else:
            raise ValueError(
                f"{source}: строка {value!r} должна иметь вид 'album_artist|album'"
            )
    else:
        raise ValueError(f"{source}: элемент должен быть объектом или строкой")
    if not isinstance(artist, str) or not artist or not isinstance(album, str) or not album:
        raise ValueError(f"{source}: требуются непустые album_artist и album")
    return artist, album


def load_albums_file(path: Path | None) -> list[tuple[str, str]]:
    """Загрузить список альбомов (JSON-массив/объект albums или JSONL)."""
    if path is None:
        return []
    text = path.read_text(encoding="utf-8")
    stripped = text.strip()
    if not stripped:
        return []
    keys: list[tuple[str, str]] = []
    parsed_all = False
    try:
        data = json.loads(stripped)
        parsed_all = True
    except json.JSONDecodeError:
        data = None
    if parsed_all:
        if isinstance(data, dict) and "albums" in data:
            data = data["albums"]
        if not isinstance(data, list):
            raise ValueError(f"{path}: ожидался JSON-массив альбомов или объект albums")
        for index, item in enumerate(data):
            keys.append(_parse_album_selector_object(item, f"{path}[{index}]"))
        return keys
    for line_no, line in enumerate(text.splitlines(), start=1):
        line = line.strip()
        if not line:
            continue
        try:
            item = json.loads(line)
        except json.JSONDecodeError as exc:
            raise ValueError(f"{path}:{line_no}: некорректный JSON: {exc}") from exc
        keys.append(_parse_album_selector_object(item, f"{path}:{line_no}"))
    return keys


def match_album_selector(selector: str, eligible: list[tuple[str, str]]) -> list[tuple[str, str]]:
    """Сопоставить --album: 'Artist|Album', 'Artist\\tAlbum' или точное имя альбома."""
    for sep in ("\x1f", "\t", "|"):
        if sep in selector:
            artist, album = selector.split(sep, 1)
            return [
                key
                for key in eligible
                if key[0] == artist.strip() and key[1] == album.strip()
            ]
    return [key for key in eligible if key[1] == selector]


def _make_album_completion(
    album: str,
    album_artist: str | None,
    expected_track_ids: list[str],
) -> dict[str, Any]:
    ids = sorted(set(expected_track_ids))
    return {
        "album": album,
        "album_artist": album_artist,
        "complete": True,
        "expected_total": len(ids),
        "expected_track_ids": ids,
    }


def _prepare_missing_track(
    *,
    album: str,
    canonical_album_artist: str | None,
    missing: dict[str, Any],
    occurrence_index: int,
    enrichment_track: dict[str, Any] | None,
    overrides_entry: dict[str, Any] | None,
    with_search_recipes: bool,
) -> tuple[str, dict[str, Any], dict[str, Any]]:
    """Подготовить (track_id, add_fields, info) для missing-трека."""
    raw_title = str(missing.get("title") or "")
    title = nfc(raw_title)
    if not title.strip():
        raise ValueError(f"пустой title у недостающего трека альбома {album!r}")
    if overrides_entry and isinstance(overrides_entry.get("title"), str):
        title = nfc(overrides_entry["title"])
        if not title.strip():
            raise ValueError(f"пустой title в missing-file для {album!r}: {raw_title!r}")
    duration_s = missing.get("duration_s")
    track_no = missing.get("position")
    disc_no = missing.get("disk")
    deezer_id: str | None = None
    deezer_duration: Any = None
    if enrichment_track:
        if enrichment_track.get("id") is not None:
            deezer_id = str(enrichment_track["id"])
        deezer_duration = enrichment_track.get("duration")
        if track_no is None and enrichment_track.get("track_position") is not None:
            track_no = enrichment_track["track_position"]
        if disc_no is None and enrichment_track.get("disk_number") is not None:
            disc_no = enrichment_track["disk_number"]
    if duration_s is None:
        duration_s = deezer_duration
    if overrides_entry and overrides_entry.get("duration_s") is not None:
        duration_s = overrides_entry["duration_s"]
    if overrides_entry and overrides_entry.get("track_no") is not None:
        track_no = overrides_entry["track_no"]
    if overrides_entry and overrides_entry.get("disc_no") is not None:
        disc_no = overrides_entry["disc_no"]

    if overrides_entry and overrides_entry.get("duration_ms") is not None:
        duration_ms = overrides_entry["duration_ms"]
        if not isinstance(duration_ms, int) or isinstance(duration_ms, bool):
            raise ValueError(f"duration_ms должен быть целым для {title!r}")
        if duration_ms < 0 or duration_ms > 86_400_000:
            raise ValueError(f"duration_ms вне диапазона для {title!r}: {duration_ms}")
    elif duration_s is not None:
        if isinstance(duration_s, bool) or not isinstance(duration_s, (int, float)):
            raise ValueError(f"Некорректная duration_s для {title!r}: {duration_s!r}")
        if duration_s < 0 or duration_s > 86_400:
            raise ValueError(f"duration_s вне диапазона для {title!r}: {duration_s}")
        duration_ms = int(round(float(duration_s) * 1000))
    else:
        duration_ms = None

    isrc_raw = overrides_entry.get("isrc") if overrides_entry else None
    isrc: str | None = None
    if isrc_raw is not None:
        if not isinstance(isrc_raw, str):
            raise ValueError(f"isrc должен быть строкой для {title!r}")
        isrc = isrc_raw.strip().upper()
        if not ISRC_RE.match(isrc):
            raise ValueError(f"Некорректный ISRC для {title!r}: {isrc_raw!r}")

    if isrc:
        track_id = "trk_" + isrc
    else:
        track_id = missing_track_id(
            canonical_album_artist, album, title, duration_s, occurrence_index
        )
        if not ULID_TRACK_RE.match(track_id):
            raise ValueError(f"Не удалось построить ULID track_id: {track_id}")

    if overrides_entry and overrides_entry.get("artists") is not None:
        artists = [nfc(str(a)) for a in overrides_entry["artists"]]
    elif canonical_album_artist is not None:
        artists = [canonical_album_artist]
    else:
        artists = []

    ids: dict[str, str] = {}
    if deezer_id is not None:
        ids["deezer_id"] = deezer_id
    if overrides_entry and overrides_entry.get("ids") is not None:
        for key, value in overrides_entry["ids"].items():
            if value is None:
                continue
            if not isinstance(key, str) or not key or len(key) > 64:
                raise ValueError(f"Некорректный ключ ids для {title!r}: {key!r}")
            if not isinstance(value, str) or len(value) > 512:
                raise ValueError(f"Некорректное значение ids[{key!r}] для {title!r}")
            ids[key] = value

    fields: dict[str, Any] = {}
    if isrc:
        fields["isrc"] = isrc
    fields["title"] = title
    fields["artists"] = artists
    fields["album"] = album
    if canonical_album_artist is not None:
        fields["album_artist"] = canonical_album_artist
    if duration_ms is not None:
        fields["duration_ms"] = duration_ms
    if track_no is not None:
        fields["track_no"] = track_no
    if disc_no is not None:
        fields["disc_no"] = disc_no
    fields["contexts"] = ["album_complete"]
    if ids:
        fields["ids"] = ids

    source = overrides_entry.get("source") if overrides_entry else None
    if source is not None:
        fields["source"] = _validate_recipe(source, f"missing source {track_id}")
    alt_sources: list[dict[str, Any]] = []
    if overrides_entry and overrides_entry.get("alt_sources"):
        for index, recipe in enumerate(overrides_entry["alt_sources"]):
            alt_sources.append(_validate_recipe(recipe, f"missing alt_sources[{index}]"))
    if with_search_recipes:
        artist_for_query = canonical_album_artist or (artists[0] if artists else "")
        query = f"{artist_for_query} {title}".strip()
        alt_sources.extend(
            [
                {"type": "youtube", "query": query, "quality": "opus_128"},
                {"type": "soulseek", "query": query, "quality": "flac"},
            ]
        )
    if alt_sources:
        deduped: dict[str, dict[str, Any]] = {}
        for recipe in alt_sources:
            deduped[_canonical_json(recipe)] = recipe
        fields["alt_sources"] = [deduped[k] for k in sorted(deduped)]
    return track_id, fields, {"title": title, "duration_s": duration_s}


def build_album_completion(
    *,
    catalog_records: list[dict[str, Any]],
    source_records: list[dict[str, Any]],
    coverage: dict[str, Any],
    deezer_albums: dict[str, Any] | None,
    overrides: dict[tuple[str, str], str | None] | None = None,
    missing_meta: dict[tuple[str, str, str, int], dict[str, Any]] | None = None,
    include_anomalies: bool = False,
    strict: bool = False,
    with_search_recipes: bool = False,
    album_filters: Iterable[tuple[str, str]] | None = None,
    album_selectors: Iterable[str] | None = None,
) -> tuple[list[dict[str, Any]], dict[str, Any]]:
    """Построить строки album-completion.jsonl и статистику."""
    overrides = overrides or {}
    missing_meta = missing_meta or {}
    deezer_albums = deezer_albums or {}

    catalog_by_id: dict[str, dict[str, Any]] = {}
    for row in catalog_records:
        track_id = row.get("id")
        if not isinstance(track_id, str) or not TRACK_ID_RE.match(track_id):
            raise ValueError(f"Некорректный id в каталоге: {track_id!r}")
        if track_id in catalog_by_id:
            raise ValueError(f"Дублирующийся id в каталоге: {track_id}")
        catalog_by_id[track_id] = row

    album_tracks: dict[tuple[str, str], list[str]] = defaultdict(list)
    album_meta: dict[tuple[str, str], dict[str, Any]] = {}
    for row in source_records:
        ad = row.get("album_download")
        if not isinstance(ad, dict):
            continue
        key = (str(ad.get("album_artist") or ""), str(ad.get("album") or ""))
        track_id = row.get("id")
        if isinstance(track_id, str) and track_id in catalog_by_id:
            if track_id not in album_tracks[key]:
                album_tracks[key].append(track_id)
        meta_entry = {
            "album": ad.get("album"),
            "album_artist": ad.get("album_artist"),
            "album_completion": bool(ad.get("album_completion")),
            "single_track_album": bool(ad.get("single_track_album")),
            "deezer_album_id": ad.get("deezer_album_id"),
            "total_tracks": ad.get("total_tracks"),
            "missing_tracks": ad.get("missing_tracks") or [],
            "deezer_total_tracks_anomaly": bool(ad.get("deezer_total_tracks_anomaly")),
        }
        if key not in album_meta:
            album_meta[key] = meta_entry

    albums_section = coverage.get("albums")
    if not isinstance(albums_section, dict):
        raise ValueError("coverage.json: отсутствует объект albums")
    over_list = albums_section.get("over_50pct_list")
    if not isinstance(over_list, list):
        raise ValueError("coverage.json: albums.over_50pct_list должен быть массивом")

    stats: dict[str, Any] = {
        "catalog_records": len(catalog_records),
        "source_records": len(source_records),
        "albums_in_coverage_list": len(over_list),
        "albums": 0,
        "albums_selected": 0,
        "albums_excluded_singles": 0,
        "albums_excluded_anomalies": 0,
        "anomalies_excluded": 0,
        "anomalies_included": 0,
        "singles_excluded": 0,
        "records": 0,
        "adds": 0,
        "updates": 0,
        "warnings": [],
        "expected_total_mismatches": 0,
    }

    eligible: list[dict[str, Any]] = []
    for entry in over_list:
        if not isinstance(entry, dict):
            continue
        if entry.get("single_track_album"):
            stats["albums_excluded_singles"] += 1
            stats["singles_excluded"] += 1
            continue
        artist = entry.get("album_artist")
        album = entry.get("album")
        if not isinstance(artist, str) or not isinstance(album, str):
            continue
        key = (artist, album)
        meta = album_meta.get(key)
        if meta is None:
            LOGGER.warning("Нет album_download в sources для альбома %r / %r — пропуск", artist, album)
            continue
        if not meta["album_completion"]:
            continue
        total = entry.get("total_tracks")
        if total is None:
            total = meta.get("total_tracks")
        anomaly = bool(meta.get("deezer_total_tracks_anomaly")) or total == 1
        if anomaly and not include_anomalies:
            stats["albums_excluded_anomalies"] += 1
            stats["anomalies_excluded"] += 1
            continue
        eligible.append(
            {
                "key": key,
                "entry": entry,
                "meta": meta,
                "anomaly": anomaly,
                "total": total,
            }
        )

    eligible_keys = [item["key"] for item in eligible]
    selected = eligible
    if album_filters:
        filter_keys = list(album_filters)
        missing_filters = [k for k in filter_keys if k not in eligible_keys]
        if missing_filters:
            raise ValueError(f"Альбомы из --albums-file не найдены среди полных: {missing_filters}")
        allowed = set(filter_keys)
        selected = [item for item in selected if item["key"] in allowed]
    if album_selectors:
        all_keys = [item["key"] for item in eligible]
        allowed: set[tuple[str, str]] = set()
        for selector in album_selectors:
            matched = match_album_selector(selector, all_keys)
            if not matched:
                raise ValueError(f"--album {selector!r}: альбом не найден среди полных")
            allowed.update(matched)
        selected = [item for item in selected if item["key"] in allowed]

    stats["albums"] = len(selected)
    stats["albums_selected"] = len(selected)
    if include_anomalies:
        stats["anomalies_included"] = sum(1 for item in selected if item["anomaly"])
    else:
        stats["anomalies_included"] = 0

    rows_by_track: dict[str, dict[str, Any]] = {}
    warnings: list[dict[str, Any]] = []

    for item in selected:
        key = item["key"]
        entry = item["entry"]
        meta = item["meta"]
        anomaly = item["anomaly"]
        original_artist = key[0]
        album = nfc(key[1])
        if key in overrides:
            canonical_artist = overrides[key]
        else:
            meta_artist = meta.get("album_artist")
            canonical_artist = nfc(meta_artist) if isinstance(meta_artist, str) else None
        if canonical_artist is not None:
            canonical_artist = nfc(canonical_artist)
            if not canonical_artist:
                raise ValueError(f"Пустой canonical album_artist для альбома {album!r}")

        track_ids = list(album_tracks.get(key, []))
        if not track_ids:
            raise ValueError(
                f"Для альбома {original_artist!r} / {album!r} не найдено треков каталога в sources.jsonl"
            )
        missing_list: list[dict[str, Any]] = []
        if not anomaly:
            raw_missing = entry.get("missing_tracks")
            if raw_missing is None:
                raw_missing = meta.get("missing_tracks") or []
            if not isinstance(raw_missing, list):
                raise ValueError(f"missing_tracks должен быть массивом для {album!r}")
            missing_list = raw_missing

        deezer_album_entry: dict[str, Any] | None = None
        deezer_album_id = meta.get("deezer_album_id", entry.get("deezer_album_id"))
        if deezer_album_id is not None:
            candidate = deezer_albums.get(str(deezer_album_id))
            if isinstance(candidate, dict) and "error" not in candidate:
                deezer_album_entry = candidate
        deezer_tracks: list[dict[str, Any]] = []
        if deezer_album_entry and isinstance(deezer_album_entry.get("tracks"), list):
            deezer_tracks = [t for t in deezer_album_entry["tracks"] if isinstance(t, dict)]

        prepared_missing: list[tuple[str, dict[str, Any]]] = []
        occurrence_counts: dict[tuple[str, str], int] = defaultdict(int)
        for raw_missing in missing_list:
            if not isinstance(raw_missing, dict):
                raise ValueError(f"Некорректная запись missing_tracks для {album!r}")
            title_key = normalize_title_key(str(raw_missing.get("title") or ""))
            duration_key = format_duration_s(raw_missing.get("duration_s"))
            occ_key = (title_key, duration_key)
            occurrence_index = occurrence_counts[occ_key]
            occurrence_counts[occ_key] += 1

            enrichment_track: dict[str, Any] | None = None
            if deezer_tracks:
                candidates = [
                    t for t in deezer_tracks if normalize_title_key(str(t.get("title") or "")) == title_key
                ]
                if candidates:
                    raw_dur = raw_missing.get("duration_s")

                    def _distance(track: dict[str, Any]) -> float:
                        value = track.get("duration")
                        if raw_dur is None or value is None:
                            return 0.0
                        try:
                            return abs(float(value) - float(raw_dur))
                        except (TypeError, ValueError):
                            return 0.0

                    enrichment_track = min(candidates, key=_distance)

            override_entry = None
            for artist_variant in (original_artist, canonical_artist or ""):
                meta_key = (
                    artist_variant,
                    key[1],
                    title_key,
                    occurrence_index,
                )
                if meta_key in missing_meta:
                    override_entry = missing_meta[meta_key]
                    break
            track_id, fields, _ = _prepare_missing_track(
                album=album,
                canonical_album_artist=canonical_artist,
                missing=raw_missing,
                occurrence_index=occurrence_index,
                enrichment_track=enrichment_track,
                overrides_entry=override_entry,
                with_search_recipes=with_search_recipes,
            )
            prepared_missing.append((track_id, fields))

        all_track_ids = sorted(set(track_ids) | {tid for tid, _ in prepared_missing})
        completion = _make_album_completion(album, canonical_artist, all_track_ids)
        expected_total = completion["expected_total"]

        if not anomaly:
            deezer_total = item.get("total")
            if deezer_total is not None and expected_total != deezer_total:
                warning = {
                    "album": album,
                    "album_artist": canonical_artist,
                    "expected_total": expected_total,
                    "deezer_total_tracks": deezer_total,
                    "reason": "expected_total_mismatch",
                }
                warnings.append(warning)
                LOGGER.warning(
                    "Расхождение expected_total=%d с total_tracks Deezer=%s: %s / %s",
                    expected_total,
                    deezer_total,
                    canonical_artist,
                    album,
                )

        # Update-патчи существующим трекам каталога.
        for track_id in sorted(track_ids):
            if track_id in rows_by_track:
                raise ValueError(f"Дублирующийся track_id в результате: {track_id}")
            update: dict[str, Any] = {"album_completion": completion}
            if canonical_artist is not None:
                update["album_artist"] = canonical_artist
            rows_by_track[track_id] = {
                "track_id": track_id,
                "set": {"update": update},
            }

        # Add-записи новым недостающим трекам.
        for track_id, fields in sorted(prepared_missing, key=lambda item: item[0]):
            if track_id in rows_by_track or track_id in catalog_by_id:
                raise ValueError(f"Дублирующийся track_id в результате: {track_id}")
            add_fields: dict[str, Any] = {}
            for field_name in (
                "isrc",
                "title",
                "artists",
                "album",
                "album_artist",
                "duration_ms",
                "track_no",
                "disc_no",
                "contexts",
                "ids",
            ):
                if field_name in fields and fields[field_name] is not None:
                    add_fields[field_name] = fields[field_name]
            add_fields["album_completion"] = completion
            if "source" in fields and fields["source"] is not None:
                add_fields["source"] = fields["source"]
            if "alt_sources" in fields and fields["alt_sources"]:
                add_fields["alt_sources"] = fields["alt_sources"]
            rows_by_track[track_id] = {
                "track_id": track_id,
                "set": {"add": add_fields},
            }

    stats["warnings"] = warnings
    stats["expected_total_mismatches"] = len(warnings)
    if strict and warnings:
        raise ValueError(
            f"--strict: {len(warnings)} предупреждений о расхождении expected_total с Deezer"
        )
    rows = [rows_by_track[track_id] for track_id in sorted(rows_by_track)]
    updates = sum(1 for row in rows if "update" in row["set"])
    adds = sum(1 for row in rows if "add" in row["set"])
    stats["records"] = len(rows)
    stats["updates"] = updates
    stats["adds"] = adds
    LOGGER.info(
        "Сформировано записей: %d (update=%d, add=%d), альбомов=%d, предупреждений=%d",
        len(rows),
        updates,
        adds,
        len(selected),
        len(warnings),
    )
    return rows, stats


def serialize_rows(rows: Iterable[dict[str, Any]]) -> str:
    """Сериализовать записи в компактный JSONL (UTF-8, LF)."""
    return "".join(
        json.dumps(row, ensure_ascii=False, separators=(",", ":")) + "\n" for row in rows
    )


def atomic_write_text(path: Path, text: str) -> None:
    """Атомарно записать текст UTF-8 (tmp + fsync + os.replace)."""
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


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--catalog", type=Path, default=DEFAULT_CATALOG, help="catalog.jsonl")
    parser.add_argument("--sources", type=Path, default=DEFAULT_SOURCES, help="sources/sources.jsonl")
    parser.add_argument("--coverage", type=Path, default=DEFAULT_COVERAGE, help="sources/coverage.json")
    parser.add_argument("--out", type=Path, default=DEFAULT_OUT, help="Выходной JSONL (по умолчанию album-completion.jsonl)")
    parser.add_argument("--albums-file", type=Path, default=None, help="Файл со списком альбомов (JSON/JSONL)")
    parser.add_argument("--album", action="append", default=[], help="Альбом: 'Artist|Album' или точное имя (можно несколько)")
    parser.add_argument("--include-anomalies", action="store_true", help="Включить 8 аномалий Deezer (total_tracks=1)")
    parser.add_argument("--strict", action="store_true", help="Считать предупреждения о расхождении expected_total ошибкой")
    parser.add_argument("--album-artist-overrides", type=Path, default=None, help="JSON overrides канонического album_artist")
    parser.add_argument("--missing-file", type=Path, default=None, help="JSON с метаданными/рецептами недостающих треков")
    parser.add_argument("--with-search-recipes", action="store_true", help="Добавить alt_sources youtube+soulseek для missing")
    parser.add_argument("--dry-run", action="store_true", help="Не писать выходной файл")
    parser.add_argument("--stats-json", action="store_true", help="Напечатать статистику JSON в stdout")
    parser.add_argument("--json", dest="stats_json", action="store_true", help="Алиас --stats-json")
    parser.add_argument("--deezer-albums", type=Path, default=None, help="Опциональный deezer_albums_v2.json")
    parser.add_argument("-v", "--verbose", action="store_true", help="Подробные логи")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    logging.basicConfig(
        level=logging.DEBUG if args.verbose else logging.INFO,
        format="%(asctime)s %(levelname)s %(name)s: %(message)s",
        stream=sys.stderr,
    )
    for path, label in (
        (args.catalog, "catalog"),
        (args.sources, "sources"),
        (args.coverage, "coverage"),
    ):
        if not path.is_file():
            LOGGER.error("Не найден файл %s: %s", label, path)
            return 2
    for path, label in (
        (args.albums_file, "--albums-file"),
        (args.album_artist_overrides, "--album-artist-overrides"),
        (args.missing_file, "--missing-file"),
    ):
        if path is not None and not path.is_file():
            LOGGER.error("Не найден файл %s: %s", label, path)
            return 2
    deezer_path = args.deezer_albums
    if deezer_path is None:
        deezer_path = DEFAULT_DEEZER
    elif not deezer_path.is_file():
        LOGGER.error("Не найден файл --deezer-albums: %s", deezer_path)
        return 2

    try:
        catalog = load_jsonl_file(args.catalog)
        sources = load_jsonl_file(args.sources)
        coverage = load_json_file(args.coverage)
        if not isinstance(coverage, dict):
            raise ValueError("coverage.json должен быть объектом")
        deezer_albums: dict[str, Any] | None = None
        if deezer_path.is_file():
            loaded = load_json_file(deezer_path)
            if not isinstance(loaded, dict):
                raise ValueError("deezer_albums_v2.json должен быть объектом")
            deezer_albums = loaded
        else:
            LOGGER.info("deezer_albums_v2.json не найден (%s) — обогащение пропущено", deezer_path)
        overrides = load_overrides(args.album_artist_overrides)
        missing_meta = load_missing_file(args.missing_file)
        albums_file_keys = load_albums_file(args.albums_file)

        rows, stats = build_album_completion(
            catalog_records=catalog,
            source_records=sources,
            coverage=coverage,
            deezer_albums=deezer_albums,
            overrides=overrides,
            missing_meta=missing_meta,
            include_anomalies=args.include_anomalies,
            strict=args.strict,
            with_search_recipes=args.with_search_recipes,
            album_filters=albums_file_keys,
            album_selectors=args.album,
        )
        stats["output"] = str(args.out)
        stats["dry_run"] = bool(args.dry_run)
        if args.stats_json:
            print(json.dumps(stats, ensure_ascii=False, indent=2))
        if args.dry_run:
            LOGGER.info("Dry-run: файл %s не записан", args.out)
            return 0
        text = serialize_rows(rows)
        atomic_write_text(args.out, text)
        LOGGER.info("Записан %s (%d строк, %d байт)", args.out, len(rows), len(text.encode("utf-8")))
    except (ValueError, KeyError, TypeError, OSError) as exc:
        LOGGER.error("Ошибка сборки album-completion: %s", exc)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
