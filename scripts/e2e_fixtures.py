#!/usr/bin/env python3
"""Генератор герметичных фикстур для scripts/e2e.sh (только stdlib + ffmpeg/ffprobe).

Создаёт:
  * <tmp>/catalog-subset.jsonl — 20 liked-only + 5 top (liked+top2026) из catalog.jsonl;
  * <tmp>/library-A/... — 20 FLAC + 5 Opus (1 c, теги ISRC/title/artist/album);
  * <tmp>/fixtures-meta.json — метаданные выбранных треков и путей;
  * <tmp>/mock-http/downloaded-track.flac + <tmp>/fixture-http.json — HTTP-рецепт для fetcher;
  * <tmp>/fixtures/offline-add.flac + <tmp>/fixture-offline.json — локальный add для офлайн-outbox.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import logging
import re
import subprocess
import sys
import unicodedata
from pathlib import Path
from typing import Any

LOGGER = logging.getLogger("ponify.e2e.fixtures")


def log(msg: str, **fields: Any) -> None:
    extra = " ".join(f"{k}={v}" for k, v in fields.items())
    LOGGER.info("%s %s", msg, extra)


def sanitize_segment(value: Any, max_bytes: int = 120) -> str:
    text = unicodedata.normalize("NFC", str(value or ""))
    text = "".join("_" if (ord(ch) < 0x20 or ord(ch) == 0x7F or ch in '/\\:*?"<>|') else ch for ch in text)
    text = text.strip().rstrip(". ")
    if not text:
        text = "unknown"
    encoded = text.encode("utf-8")
    if len(encoded) > max_bytes:
        cut = encoded[:max_bytes]
        while cut:
            try:
                text = cut.decode("utf-8").rstrip(". ")
                break
            except UnicodeDecodeError:
                cut = cut[:-1]
        if not text:
            text = "unknown"
    return text


def clean_tag(value: Any, fallback: str) -> str:
    text = " ".join(str(value or "").replace("\r", " ").replace("\n", " ").split())
    return text or fallback


def compute_sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        while True:
            chunk = handle.read(1024 * 1024)
            if not chunk:
                break
            digest.update(chunk)
    return digest.hexdigest()


def probe_audio(path: Path) -> dict[str, Any]:
    command = [
        "ffprobe", "-v", "error", "-print_format", "json",
        "-show_format", "-show_streams", str(path),
    ]
    completed = subprocess.run(command, capture_output=True, text=True, timeout=60, check=False)
    if completed.returncode != 0:
        raise RuntimeError(f"ffprobe failed for {path}: {completed.stderr.strip()[:300]}")
    payload = json.loads(completed.stdout)
    streams = [s for s in payload.get("streams") or [] if s.get("codec_type") == "audio"]
    if not streams:
        raise RuntimeError(f"no audio stream in {path}")
    stream = streams[0]
    fmt = payload.get("format") or {}
    tags: dict[str, str] = {}
    for source in (fmt.get("tags"), stream.get("tags")):
        if isinstance(source, dict):
            for key, value in source.items():
                tags[str(key).lower()] = str(value)
    isrc = None
    for key, value in tags.items():
        if key.replace("-", "").replace("_", "") == "isrc":
            isrc = value.strip().upper()
    duration_raw = fmt.get("duration") or stream.get("duration")
    duration_ms = int(round(float(duration_raw) * 1000)) if duration_raw not in (None, "", "N/A") else 0
    codec = str(stream.get("codec_name") or "")
    return {
        "codec": codec,
        "format": "flac" if codec == "flac" else ("opus" if codec == "opus" else codec),
        "duration_ms": duration_ms,
        "isrc": isrc,
        "sha256": compute_sha256(path),
        "size_bytes": path.stat().st_size,
    }


def generate_audio(
    path: Path,
    *,
    fmt: str,
    isrc: str,
    title: str,
    artist: str,
    album: str,
    duration_s: float,
) -> dict[str, Any]:
    path.parent.mkdir(parents=True, exist_ok=True)
    if fmt == "flac":
        codec_args = ["-ar", "44100", "-c:a", "flac"]
    elif fmt == "opus":
        codec_args = ["-ar", "48000", "-c:a", "libopus", "-b:a", "32k"]
    else:
        raise ValueError(f"unsupported format {fmt}")
    command = [
        "ffmpeg", "-v", "error", "-y",
        "-f", "lavfi", "-i", f"sine=frequency=440:duration={duration_s:.3f}",
        "-ac", "1", *codec_args,
        "-metadata", f"ISRC={isrc}",
        "-metadata", f"title={clean_tag(title, 'Untitled')}",
        "-metadata", f"artist={clean_tag(artist, 'Unknown Artist')}",
        "-metadata", f"album={clean_tag(album, 'Unknown Album')}",
        str(path),
    ]
    started = subprocess.run(command, capture_output=True, text=True, timeout=120, check=False)
    if started.returncode != 0:
        raise RuntimeError(f"ffmpeg failed for {path}: {started.stderr.strip()[:400]}")
    info = probe_audio(path)
    if info["format"] != fmt:
        raise RuntimeError(f"{path}: ожидался формат {fmt}, получен {info['format']}")
    if info["isrc"] != isrc:
        raise RuntimeError(f"{path}: ISRC в тегах {info['isrc']!r} != {isrc!r}")
    log("audio generated", path=str(path), format=fmt, duration_ms=info["duration_ms"],
        size_bytes=info["size_bytes"], isrc=isrc)
    return info


def select_catalog(catalog_path: Path) -> tuple[list[dict[str, Any]], list[dict[str, Any]]]:
    rows = [json.loads(line) for line in catalog_path.read_text(encoding="utf-8").splitlines() if line.strip()]
    liked: list[dict[str, Any]] = []
    for row in rows:
        contexts = row.get("contexts") or []
        top_rank = row.get("top_rank")
        if contexts == ["liked"] and top_rank is None:
            liked.append(row)
        if len(liked) == 20:
            break
    top_pool = [
        row for row in rows
        if row.get("top_rank") is not None
        and "liked" in (row.get("contexts") or [])
        and "top2026" in (row.get("contexts") or [])
    ]
    top_pool.sort(key=lambda r: (int(r["top_rank"]), str(r["id"])))
    top = top_pool[:5]
    if len(liked) != 20 or len(top) != 5:
        raise RuntimeError(f"не удалось выбрать подмножество: liked={len(liked)}, top={len(top)}")
    seen: set[str] = set()
    for row in liked + top:
        isrc = str(row.get("isrc") or "")
        if not re.fullmatch(r"[A-Z0-9]{12}", isrc) or row.get("id") != "trk_" + isrc:
            raise RuntimeError(f"некорректная строка каталога: {row.get('id')!r}/{isrc!r}")
        if row["id"] in seen:
            raise RuntimeError(f"дубль track_id {row['id']}")
        seen.add(row["id"])
    return liked, top


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, required=True)
    parser.add_argument("--tmp", type=Path, required=True)
    args = parser.parse_args(argv)
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s",
                        stream=sys.stderr)
    root: Path = args.root
    tmp: Path = args.tmp
    catalog_path = root / "catalog.jsonl"
    if not catalog_path.is_file():
        LOGGER.error("не найден %s", catalog_path)
        return 2
    liked, top = select_catalog(catalog_path)
    selected = liked + top
    subset_path = tmp / "catalog-subset.jsonl"
    with subset_path.open("w", encoding="utf-8", newline="\n") as handle:
        for row in selected:
            handle.write(json.dumps(row, ensure_ascii=False) + "\n")
    log("catalog subset written", path=str(subset_path), total=len(selected), liked_only=len(liked), top=len(top))

    library_a = tmp / "library-A"
    tracks_meta: list[dict[str, Any]] = []
    for index, row in enumerate(selected):
        is_top = index >= len(liked)
        fmt = "opus" if is_top else "flac"
        title = str(row.get("title") or row["id"])
        artists = [str(a) for a in (row.get("artists") or []) if str(a)]
        artist = artists[0] if artists else "Unknown Artist"
        album = str(row.get("album") or "Unknown Album")
        rel = "/".join([
            sanitize_segment(artist),
            sanitize_segment(album),
            f"{index + 1:02d} - {sanitize_segment(title)}{'.opus' if fmt == 'opus' else '.flac'}",
        ])
        info = generate_audio(
            library_a / Path(*rel.split("/")),
            fmt=fmt,
            isrc=str(row["isrc"]),
            title=title,
            artist=", ".join(artists) if artists else artist,
            album=album,
            duration_s=1.0,
        )
        meta = {
            "track_id": row["id"],
            "isrc": row["isrc"],
            "title": row.get("title"),
            "artists": row.get("artists") or [],
            "album": row.get("album"),
            "added_at": row.get("added_at"),
            "contexts": row.get("contexts") or [],
            "top_rank": row.get("top_rank"),
            "aliases_count": len(row.get("aliases") or []),
            "format": fmt,
            "path": rel,
            "duration_ms": info["duration_ms"],
            "size_bytes": info["size_bytes"],
            "sha256": info["sha256"],
        }
        tracks_meta.append(meta)

    fixtures_meta = {
        "total": len(selected),
        "liked_only": len(liked),
        "top": len(top),
        "library_A": str(library_a),
        "tracks": tracks_meta,
    }
    (tmp / "fixtures-meta.json").write_text(
        json.dumps(fixtures_meta, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )

    # HTTP-рецепт для fetcher: новый трек, не из каталога.
    http_isrc = "TSTHTTP00001"
    http_file = tmp / "mock-http" / "downloaded-track.flac"
    http_info = generate_audio(
        http_file,
        fmt="flac",
        isrc=http_isrc,
        title="Downloaded Track",
        artist="E2E Artist",
        album="E2E Album",
        duration_s=1.2,
    )
    http_fields = {
        "track_id": "trk_" + http_isrc,
        "isrc": http_isrc,
        "title": "Downloaded Track",
        "artists": ["E2E Artist"],
        "album": "E2E Album",
        "album_artist": "E2E Artist",
        "duration_ms": http_info["duration_ms"],
        "format": "flac",
        "derived_path": "E2E Artist/E2E Album/Downloaded Track.flac",
        "size_bytes": http_info["size_bytes"],
        "sha256": http_info["sha256"],
        "mock_filename": "downloaded-track.flac",
    }
    (tmp / "fixture-http.json").write_text(
        json.dumps(http_fields, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )

    # Локальный файл не из каталога для офлайн-outbox (add).
    offline_isrc = "TSTOFF000001"
    offline_file = tmp / "fixtures" / "offline-add.flac"
    offline_info = generate_audio(
        offline_file,
        fmt="flac",
        isrc=offline_isrc,
        title="Offline Add",
        artist="Offline Artist",
        album="Offline Album",
        duration_s=1.0,
    )
    offline_fields = {
        "track_id": "trk_" + offline_isrc,
        "isrc": offline_isrc,
        "title": "Offline Add",
        "artists": ["Offline Artist"],
        "album": "Offline Album",
        "format": "flac",
        "path": "Offline Artist/Offline Album/Offline Add.flac",
        "duration_ms": offline_info["duration_ms"],
        "size_bytes": offline_info["size_bytes"],
        "sha256": offline_info["sha256"],
        "source_file": str(offline_file),
    }
    (tmp / "fixture-offline.json").write_text(
        json.dumps(offline_fields, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
    log("fixtures ready", tracks=len(tracks_meta), http_sha=http_fields["sha256"][:12],
        offline_sha=offline_fields["sha256"][:12])
    print(json.dumps({
        "ok": True,
        "tracks": len(tracks_meta),
        "liked_only": len(liked),
        "top": len(top),
        "subset": str(subset_path),
    }, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
