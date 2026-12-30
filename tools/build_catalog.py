#!/usr/bin/env python3
"""Сборка catalog.jsonl из экспортов Spotify CSV.

Скрипт детерминированно читает Liked_Songs.csv и Your_Top_Songs_2026.csv
(кодировка UTF-8 с BOM), нормализует ISRC в верхний регистр и объединяет
строки с одинаковым ISRC в одну запись с алиасами.

Исходные CSV не изменяются. Результат пишется атомарно (tmp + os.replace).
"""

from __future__ import annotations

import argparse
import csv
import json
import logging
import math
import os
import sys
import tempfile
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Iterable

LOGGER = logging.getLogger("ponify.build_catalog")

DEFAULT_LIKED = Path("/home/alex/Загрузки/Liked_Songs.csv")
DEFAULT_TOP = Path("/home/alex/Загрузки/Your_Top_Songs_2026.csv")
DEFAULT_OUT = Path(__file__).resolve().parent.parent / "catalog.jsonl"
REQUIRED_COLUMNS = (
    "Track URI",
    "ISRC",
    "Track Name",
    "Album Name",
    "Artist Name(s)",
    "Release Date",
    "Duration (ms)",
    "Record Label",
    "Added At",
)


@dataclass
class CatalogStats:
    liked_rows: int = 0
    top_rows: int = 0
    unique_tracks: int = 0
    alias_entries: int = 0
    liked_alias_entries: int = 0
    top_alias_entries: int = 0
    duplicate_groups_liked: int = 0
    duplicate_extra_rows_liked: int = 0
    top_ranked: int = 0
    new_from_top: int = 0
    lowercase_isrc_normalized: int = 0

    def as_dict(self) -> dict[str, int]:
        return {
            "liked_rows": self.liked_rows,
            "top_rows": self.top_rows,
            "unique_tracks": self.unique_tracks,
            "alias_entries": self.alias_entries,
            "liked_alias_entries": self.liked_alias_entries,
            "top_alias_entries": self.top_alias_entries,
            "duplicate_groups_liked": self.duplicate_groups_liked,
            "duplicate_extra_rows_liked": self.duplicate_extra_rows_liked,
            "top_ranked": self.top_ranked,
            "new_from_top": self.new_from_top,
            "lowercase_isrc_normalized": self.lowercase_isrc_normalized,
        }


def normalize_isrc(raw: str) -> tuple[str, bool]:
    """Вернуть (ISRC в верхнем регистре, был ли он в нижнем регистре)."""
    value = (raw or "").strip()
    if not value:
        raise ValueError("Пустой ISRC в строке CSV")
    normalized = value.upper()
    return normalized, value != normalized


def split_artists(raw: str) -> list[str]:
    """Разбить строку артистов Spotify (через ';') на список."""
    if not raw:
        return []
    return [part.strip() for part in raw.split(";") if part.strip()]


def parse_duration_ms(raw: str) -> int:
    """Преобразовать Duration (ms) в целое число миллисекунд 0..86400000.

    Отклоняет нечисловые значения, nan/inf (включая 1e999) и выход за диапазон.
    """
    value = (raw or "").strip()
    if not value:
        return 0
    try:
        number = float(value)
    except (TypeError, ValueError, OverflowError) as exc:
        raise ValueError(f"Некорректная длительность {raw!r}") from exc
    if not math.isfinite(number):
        raise ValueError(f"Длительность не является конечным числом: {raw!r}")
    # Проверяем границы до усечения: -0.5 и 86400000.9 должны отклоняться.
    if number < 0 or number > 86_400_000:
        raise ValueError(f"Длительность вне диапазона 0..86400000: {raw!r}")
    return int(number)


def spotify_track_id(uri: str) -> str:
    """Извлечь идентификатор трека из spotify:track:<id>."""
    return uri.rsplit(":", 1)[-1] if uri else ""


def make_alias(row: dict[str, str], *, context: str) -> dict[str, Any]:
    """Построить запись алиаса в схеме существующего catalog.jsonl."""
    uri = (row.get("Track URI") or "").strip()
    return {
        "track_uri": uri,
        "spotify_track_id": spotify_track_id(uri),
        "title": (row.get("Track Name") or "").strip(),
        "artists": split_artists(row.get("Artist Name(s)") or ""),
        "album": (row.get("Album Name") or "").strip(),
        "duration_ms": parse_duration_ms(row.get("Duration (ms)") or ""),
        "context": context,
    }


def make_main(row: dict[str, str], isrc: str, *, context: str, top_rank: int | None) -> dict[str, Any]:
    """Построить основную запись трека из строки CSV."""
    uri = (row.get("Track URI") or "").strip()
    return {
        "id": f"trk_{isrc}",
        "isrc": isrc,
        "title": (row.get("Track Name") or "").strip(),
        "artists": split_artists(row.get("Artist Name(s)") or ""),
        "album": (row.get("Album Name") or "").strip(),
        "release_date": (row.get("Release Date") or "").strip(),
        "duration_ms": parse_duration_ms(row.get("Duration (ms)") or ""),
        "label": (row.get("Record Label") or "").strip(),
        "spotify_uri": uri,
        "spotify_track_id": spotify_track_id(uri),
        "added_at": (row.get("Added At") or "").strip(),
        "contexts": [context],
        "aliases": [],
        "top_rank": top_rank,
    }


def read_csv_rows(path: Path, *, required_columns: Iterable[str] = REQUIRED_COLUMNS) -> list[dict[str, str]]:
    """Прочитать CSV Spotify (UTF-8 с возможным BOM) в список словарей.

    Проверяет наличие обязательных колонок; при их отсутствии поднимает ValueError.
    """
    LOGGER.debug("Чтение CSV: %s", path)
    with path.open("r", encoding="utf-8-sig", newline="") as handle:
        reader = csv.DictReader(handle)
        if reader.fieldnames is None:
            raise ValueError(f"CSV без заголовка: {path}")
        missing = [column for column in required_columns if column not in reader.fieldnames]
        if missing:
            raise ValueError(
                f"В CSV {path} отсутствуют обязательные колонки: {', '.join(missing)}"
            )
        rows = list(reader)
    LOGGER.debug("Прочитано строк из %s: %d", path.name, len(rows))
    return rows


def build_catalog(
    liked_rows: Iterable[dict[str, str]],
    top_rows: Iterable[dict[str, str]],
) -> tuple[list[dict[str, Any]], CatalogStats]:
    """Собрать список уникальных треков и статистику из строк CSV."""
    stats = CatalogStats()
    records: list[dict[str, Any]] = []
    by_isrc: dict[str, dict[str, Any]] = {}
    liked_counts: dict[str, int] = {}

    for row in liked_rows:
        stats.liked_rows += 1
        row_no = stats.liked_rows
        try:
            isrc, was_lower = normalize_isrc(row.get("ISRC") or "")
            if was_lower:
                stats.lowercase_isrc_normalized += 1
            liked_counts[isrc] = liked_counts.get(isrc, 0) + 1
            existing = by_isrc.get(isrc)
            if existing is None:
                record = make_main(row, isrc, context="liked", top_rank=None)
                by_isrc[isrc] = record
                records.append(record)
            else:
                existing["aliases"].append(make_alias(row, context="liked"))
        except (ValueError, TypeError, OverflowError) as exc:
            raise ValueError(f"Liked_Songs строка {row_no}: {exc}") from exc

    stats.duplicate_groups_liked = sum(1 for count in liked_counts.values() if count > 1)
    stats.duplicate_extra_rows_liked = sum(count - 1 for count in liked_counts.values() if count > 1)

    for rank, row in enumerate(top_rows, start=1):
        stats.top_rows += 1
        try:
            isrc, was_lower = normalize_isrc(row.get("ISRC") or "")
            if was_lower:
                stats.lowercase_isrc_normalized += 1
            existing = by_isrc.get(isrc)
            if existing is None:
                record = make_main(row, isrc, context="top2026", top_rank=rank)
                by_isrc[isrc] = record
                records.append(record)
                stats.new_from_top += 1
            else:
                existing["aliases"].append(make_alias(row, context="top2026"))
                contexts = existing["contexts"]
                if "top2026" not in contexts:
                    contexts.append("top2026")
                existing["top_rank"] = rank
        except (ValueError, TypeError, OverflowError) as exc:
            raise ValueError(f"Your_Top_Songs_2026 строка {rank}: {exc}") from exc

    stats.unique_tracks = len(records)
    stats.top_ranked = sum(1 for record in records if record["top_rank"] is not None)
    for record in records:
        for alias in record["aliases"]:
            stats.alias_entries += 1
            if alias["context"] == "liked":
                stats.liked_alias_entries += 1
            elif alias["context"] == "top2026":
                stats.top_alias_entries += 1

    LOGGER.info("Каталог собран: %s", stats.as_dict())
    return records, stats


def serialize_line(record: dict[str, Any]) -> str:
    """Сериализовать запись каталога в строку JSONL."""
    return json.dumps(record, ensure_ascii=False)


def write_jsonl_atomic(path: Path, records: Iterable[dict[str, Any]]) -> None:
    """Атомарно записать JSONL (UTF-8, LF, без BOM)."""
    path.parent.mkdir(parents=True, exist_ok=True)
    lines = [serialize_line(record) for record in records]
    payload = "".join(line + "\n" for line in lines)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=path.parent)
    tmp_path = Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(payload)
            handle.flush()
            os.fsync(handle.fileno())
        os.chmod(tmp_path, 0o644)
        os.replace(tmp_path, path)
    except BaseException:
        tmp_path.unlink(missing_ok=True)
        raise
    LOGGER.info("Записано %d записей в %s", len(lines), path)


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--liked", type=Path, default=DEFAULT_LIKED, help="CSV Liked Songs")
    parser.add_argument("--top", type=Path, default=DEFAULT_TOP, help="CSV Top Songs 2026")
    parser.add_argument("--out", type=Path, default=DEFAULT_OUT, help="Куда писать catalog.jsonl")
    parser.add_argument("--dry-run", action="store_true", help="Только посчитать статистику, не писать файл")
    parser.add_argument("--stats-json", action="store_true", help="Напечатать статистику JSON в stdout")
    parser.add_argument("-v", "--verbose", action="store_true", help="Подробные логи")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    logging.basicConfig(
        level=logging.DEBUG if args.verbose else logging.INFO,
        format="%(asctime)s %(levelname)s %(name)s: %(message)s",
        stream=sys.stderr,
    )
    if not args.liked.is_file():
        LOGGER.error("Не найден CSV лайков: %s", args.liked)
        return 2
    if not args.top.is_file():
        LOGGER.error("Не найден CSV топа: %s", args.top)
        return 2
    try:
        liked_rows = read_csv_rows(args.liked)
        top_rows = read_csv_rows(args.top)
        records, stats = build_catalog(liked_rows, top_rows)
        if args.stats_json:
            print(json.dumps(stats.as_dict(), ensure_ascii=False, indent=2))
        if args.dry_run:
            LOGGER.info("Dry-run: файл не записан")
            return 0
        write_jsonl_atomic(args.out, records)
    except (ValueError, OverflowError, OSError, csv.Error, KeyError) as exc:
        LOGGER.error("Ошибка сборки каталога: %s", exc)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
