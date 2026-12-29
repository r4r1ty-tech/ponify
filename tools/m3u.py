#!/usr/bin/env python3
"""Генератор локальных M3U8-плейлистов Spotik из снимка манифеста и скана папки.

Плейлисты:
  * liked_newest.m3u8 — liked, added_at по убыванию (свежие сверху);
  * liked_oldest.m3u8 — liked, added_at по возрастанию;
  * top_2026.m3u8 — треки с top_rank по возрастанию top_rank;
  * missing.m3u8 — ожидаемые пути отсутствующих активных треков;
  * wanted.json — список отсутствующих активных треков для fetcher.

В плейлисты попадают только активные (deleted=false) треки, файлы которых
реально есть в --library. Пути — относительные POSIX-пути от каталога m3u.
Запись атомарная (tmp + fsync + os.replace), UTF-8 без BOM, LF.
"""

from __future__ import annotations

import argparse
import json
import logging
import os
import sys
import tempfile
import unicodedata
from pathlib import Path
from typing import Any

LOGGER = logging.getLogger("spotik.m3u")

DEFAULT_SNAPSHOT = Path(__file__).resolve().parent.parent / "manifest-snapshot.jsonl"


def normalize_rel_path(path: Any) -> str:
    """Проверить и нормализовать относительный POSIX-путь из манифеста.

    Соответствует серверному ValidPath (плюс запрет ведущего '#'): непустой
    UTF-8 <=1024 байт, без '\\', NUL и управляющих (ord<0x20, 0x7f), без
    ведущего '/', без хвостового '/', сегменты непустые, не '.', не '..',
    каждый <=255 байт. Возвращает NFC-нормализованную строку.
    """
    if not isinstance(path, str) or not path:
        raise ValueError(f"Пустой или отсутствующий путь манифеста: {path!r}")
    normalized = unicodedata.normalize("NFC", path)
    if len(normalized.encode("utf-8")) > 1024:
        raise ValueError(f"Путь длиннее 1024 байт: {path!r}")
    for char in normalized:
        code = ord(char)
        if code < 0x20 or code == 0x7F:
            raise ValueError(f"Управляющий символ в пути: {path!r}")
    if "\\" in normalized:
        raise ValueError(f"Обратный слэш в пути: {path!r}")
    if normalized.startswith("/") or normalized.endswith("/"):
        raise ValueError(f"Некорректные ведущий/хвостовой слэш: {path!r}")
    if normalized.startswith("#"):
        raise ValueError(f"Путь не должен начинаться с '#': {path!r}")
    segments = normalized.split("/")
    if not segments or any(segment in {"", ".", ".."} for segment in segments):
        raise ValueError(f"Пустой сегмент или traversal в пути: {path!r}")
    for segment in segments:
        if len(segment.encode("utf-8")) > 255:
            raise ValueError(f"Сегмент пути длиннее 255 байт: {path!r}")
    return "/".join(segments)


def load_snapshot(path: Path) -> list[dict[str, Any]]:
    """Прочитать manifest-snapshot.jsonl."""
    records: list[dict[str, Any]] = []
    with path.open("r", encoding="utf-8") as handle:
        for line_no, line in enumerate(handle, start=1):
            stripped = line.strip()
            if not stripped:
                continue
            try:
                records.append(json.loads(stripped))
            except json.JSONDecodeError as exc:
                raise ValueError(f"Некорректный JSON в {path}:{line_no}: {exc}") from exc
    LOGGER.info("Загружено треков снимка: %d", len(records))
    return records


def scan_library(library: Path) -> dict[str, Path]:
    """Просканировать папку библиотеки: NFC-относительный POSIX-путь -> абсолютный путь."""
    files: dict[str, Path] = {}
    root = library.resolve()

    def on_walk_error(exc: OSError) -> None:
        LOGGER.warning("Ошибка обхода библиотеки %s: %s", getattr(exc, "filename", root), exc)

    for dirpath, dirnames, filenames in os.walk(root, followlinks=False, onerror=on_walk_error):
        dirnames.sort()
        filenames.sort()
        base = Path(dirpath)
        for filename in filenames:
            full = base / filename
            if not full.is_file():
                continue
            rel = full.relative_to(root).as_posix()
            rel_nfc = unicodedata.normalize("NFC", rel)
            files[rel_nfc] = full
    LOGGER.info("Найдено файлов в библиотеке %s: %d", root, len(files))
    return files


def track_contexts(track: dict[str, Any]) -> set[str]:
    """Собрать контексты трека из поля contexts и алиасов."""
    result = set(track.get("contexts") or [])
    for alias in track.get("aliases") or []:
        if isinstance(alias, dict):
            result.update(alias.get("contexts") or [])
    return result


def duration_seconds(track: dict[str, Any]) -> int:
    """Длительность для #EXTINF в секундах (округление до ближайшей)."""
    raw = track.get("duration_ms")
    try:
        ms = int(raw)
    except (TypeError, ValueError):
        ms = 0
    if ms <= 0:
        return 0
    return (ms + 500) // 1000


def clean_text(value: Any) -> str:
    """Убрать переводы строк из текста для одной строки EXTINF."""
    return " ".join(str(value or "").replace("\r", " ").replace("\n", " ").split())


def extinf_line(track: dict[str, Any]) -> str:
    """Строка #EXTINF:<сек>,<artist> - <title>."""
    artists = [clean_text(artist) for artist in (track.get("artists") or []) if clean_text(artist)]
    artist_text = ", ".join(artists) if artists else "Unknown Artist"
    title_text = clean_text(track.get("title")) or "Untitled"
    return f"#EXTINF:{duration_seconds(track)},{artist_text} - {title_text}"


def relative_output_path(target: Path, out_dir: Path) -> str:
    """Относительный POSIX-путь от каталога m3u до целевого файла.

    Компоненты пути берутся в фактическом виде файловой системы (без NFC/NFD
    перекодирования), чтобы строка m3u указывала на реально существующий файл.
    Если путь начинается с '#', он префиксуется './', чтобы m3u-плеер не принял
    строку за комментарий/директиву.
    """
    rel = os.path.relpath(target, out_dir)
    result = Path(rel).as_posix()
    if result.startswith("#"):
        result = "./" + result
    return result


def render_m3u(
    tracks: list[dict[str, Any]],
    files: dict[str, Path],
    out_dir: Path,
) -> str:
    """Отрендерить содержимое m3u8 (с дедупликацией относительных путей)."""
    lines = ["#EXTM3U"]
    seen: set[str] = set()
    for track in tracks:
        try:
            rel_key = normalize_rel_path(track.get("path"))
        except ValueError as exc:
            LOGGER.warning("Пропуск трека %s в плейлисте: %s", track.get("id"), exc)
            continue
        target = files.get(rel_key)
        if target is None:
            continue
        output_path = relative_output_path(target, out_dir)
        if output_path in seen:
            LOGGER.warning("Дубликат пути %s (%s) пропущен в плейлисте", output_path, track.get("id"))
            continue
        seen.add(output_path)
        lines.append(extinf_line(track))
        lines.append(output_path)
    return "\n".join(lines) + "\n"


def atomic_write_text(path: Path, text: str) -> None:
    """Атомарно записать UTF-8 без BOM (tmp + fsync + os.replace)."""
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


def generate_playlists(
    snapshot: list[dict[str, Any]],
    library: Path,
    out_dir: Path,
) -> dict[str, Any]:
    """Сгенерировать все плейлисты и wanted.json; вернуть статистику."""
    root = library.resolve()
    out_resolved = out_dir.resolve()
    out_resolved.mkdir(parents=True, exist_ok=True)
    files = scan_library(root)

    active: list[dict[str, Any]] = []
    existing: list[dict[str, Any]] = []
    missing: list[tuple[dict[str, Any], str]] = []
    unresolved: list[tuple[dict[str, Any], str]] = []
    deleted_count = 0

    for track in snapshot:
        if not isinstance(track, dict):
            LOGGER.warning("Пропущена некорректная запись снимка: %r", track)
            continue
        if bool(track.get("deleted", False)):
            deleted_count += 1
            continue
        active.append(track)
        raw_path = track.get("path")
        if not raw_path:
            LOGGER.warning("Активный трек %s без path: пропуск (unresolved)", track.get("id"))
            unresolved.append((track, "missing_path"))
            continue
        try:
            rel_key = normalize_rel_path(raw_path)
        except ValueError as exc:
            LOGGER.warning(
                "Активный трек %s с некорректным path %r: %s",
                track.get("id"),
                raw_path,
                exc,
            )
            unresolved.append((track, "invalid_path"))
            continue
        if rel_key in files:
            existing.append(track)
        else:
            missing.append((track, rel_key))

    liked = [track for track in existing if "liked" in track_contexts(track)]
    liked_newest = sorted(
        sorted(liked, key=lambda t: str(t.get("id") or "")),
        key=lambda t: str(t.get("added_at") or ""),
        reverse=True,
    )
    liked_oldest = sorted(
        liked,
        key=lambda t: (str(t.get("added_at") or ""), str(t.get("id") or "")),
    )

    top_tracks = [
        track
        for track in existing
        if track.get("top_rank") is not None or "top2026" in track_contexts(track)
    ]
    top_sorted = sorted(
        top_tracks,
        key=lambda t: (
            t.get("top_rank") if isinstance(t.get("top_rank"), int) else 10**9,
            str(t.get("id") or ""),
        ),
    )

    missing_sorted = sorted(missing, key=lambda item: str(item[0].get("id") or ""))
    unresolved_sorted = sorted(unresolved, key=lambda item: str(item[0].get("id") or ""))

    playlists = {
        "liked_newest.m3u8": liked_newest,
        "liked_oldest.m3u8": liked_oldest,
        "top_2026.m3u8": top_sorted,
    }
    for filename, tracks in playlists.items():
        content = render_m3u(tracks, files, out_resolved)
        atomic_write_text(out_resolved / filename, content)
        LOGGER.info("Записан %s: %d треков", filename, len(tracks))

    missing_lines = ["#EXTM3U"]
    seen_missing_paths: set[str] = set()
    for track, rel_key in missing_sorted:
        output_path = relative_output_path(root / Path(rel_key), out_resolved)
        if output_path in seen_missing_paths:
            LOGGER.warning("Дубликат отсутствующего пути %s пропущен", output_path)
            continue
        seen_missing_paths.add(output_path)
        missing_lines.append(extinf_line(track))
        missing_lines.append(output_path)
    atomic_write_text(out_resolved / "missing.m3u8", "\n".join(missing_lines) + "\n")

    wanted_entries: list[tuple[dict[str, Any], str | None, str]] = []
    for track, rel_key in missing_sorted:
        wanted_entries.append((track, rel_key, "missing_file"))
    for track, reason in unresolved_sorted:
        wanted_entries.append((track, None, reason))
    wanted_entries.sort(key=lambda item: str(item[0].get("id") or ""))

    wanted_tracks: list[dict[str, Any]] = []
    seen_wanted_ids: set[str] = set()
    for track, rel_path, reason in wanted_entries:
        track_id = track.get("id")
        key = str(track_id or "")
        if key and key in seen_wanted_ids:
            LOGGER.warning("Дубликат трека %s в wanted.json пропущен", key)
            continue
        if key:
            seen_wanted_ids.add(key)
        wanted_tracks.append(
            {
                "id": track_id,
                "isrc": track.get("isrc"),
                "title": track.get("title"),
                "artists": list(track.get("artists") or []),
                "album": track.get("album"),
                "path": rel_path,
                "reason": reason,
                "added_at": track.get("added_at"),
                "contexts": list(track.get("contexts") or []),
                "top_rank": track.get("top_rank"),
            }
        )
    wanted_payload = {
        "version": 1,
        "count": len(wanted_tracks),
        "tracks": wanted_tracks,
    }
    atomic_write_text(
        out_resolved / "wanted.json",
        json.dumps(wanted_payload, ensure_ascii=False, indent=2) + "\n",
    )

    stats = {
        "snapshot_total": len(snapshot),
        "active": len(active),
        "deleted": deleted_count,
        "existing_files": len(files),
        "found_active": len(existing),
        "missing": len(missing_sorted),
        "unresolved": len(unresolved_sorted),
        "wanted": len(wanted_tracks),
        "liked_newest": len(liked_newest),
        "liked_oldest": len(liked_oldest),
        "top_2026": len(top_sorted),
        "out_dir": str(out_resolved),
    }
    LOGGER.info("Итоговая статистика M3U: %s", stats)
    return stats


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--snapshot", type=Path, default=DEFAULT_SNAPSHOT, help="manifest-snapshot.jsonl")
    parser.add_argument("--library", type=Path, required=True, help="Корень локальной библиотеки аудио")
    parser.add_argument("--out-dir", type=Path, default=None, help="Куда писать m3u8/wanted.json (по умолчанию --library)")
    parser.add_argument("--dry-run", action="store_true", help="Только показать статистику, не писать файлы")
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
    if not args.snapshot.is_file():
        LOGGER.error("Не найден снимок манифеста: %s", args.snapshot)
        return 2
    if not args.library.is_dir():
        LOGGER.error("Не найдена папка библиотеки: %s", args.library)
        return 2
    out_dir = args.out_dir or args.library
    try:
        snapshot = load_snapshot(args.snapshot)
        if args.dry_run:
            files = scan_library(args.library.resolve())
            active_count = 0
            found = 0
            unresolved_count = 0
            for track in snapshot:
                if not isinstance(track, dict) or bool(track.get("deleted", False)):
                    continue
                active_count += 1
                try:
                    rel_key = normalize_rel_path(track.get("path"))
                except ValueError:
                    unresolved_count += 1
                    continue
                if rel_key in files:
                    found += 1
            stats = {
                "snapshot_total": len(snapshot),
                "active": active_count,
                "deleted": len(snapshot) - active_count,
                "found_active": found,
                "missing": active_count - found - unresolved_count,
                "unresolved": unresolved_count,
            }
            if args.stats_json:
                print(json.dumps(stats, ensure_ascii=False, indent=2))
            LOGGER.info("Dry-run: %s", stats)
            return 0
        stats = generate_playlists(snapshot, args.library, out_dir)
    except (ValueError, OSError) as exc:
        LOGGER.error("Ошибка генерации M3U: %s", exc)
        return 1
    if args.stats_json:
        print(json.dumps(stats, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
