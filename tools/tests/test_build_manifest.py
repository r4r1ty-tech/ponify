"""Тесты build_manifest.py: санитизация путей, снимок, initial-ops."""

from __future__ import annotations

import json
import logging
import unicodedata
from pathlib import Path

import pytest

import build_manifest as bm

REAL_CATALOG = Path(__file__).resolve().parent.parent.parent / "catalog.jsonl"


def catalog_record(**overrides: object) -> dict[str, object]:
    record: dict[str, object] = {
        "id": "trk_USABC1234567",
        "isrc": "USABC1234567",
        "title": "Track Title",
        "artists": ["Artist"],
        "album": "Album",
        "release_date": "2020-01-01",
        "duration_ms": 123000,
        "label": "Label",
        "spotify_uri": "spotify:track:main",
        "spotify_track_id": "main",
        "added_at": "2026-01-01T00:00:00Z",
        "contexts": ["liked"],
        "aliases": [],
        "top_rank": None,
    }
    record.update(overrides)
    return record


def test_sanitize_component_slashes_controls_dots() -> None:
    assert "/" not in bm.sanitize_component("AC/DC")
    assert "\\" not in bm.sanitize_component("AC\\DC")
    assert bm.sanitize_component("AC/DC") == "AC_DC"
    assert bm.sanitize_component("AC\\DC") == "AC_DC"

    dirty = "a\x00b\nc\td\x1fe\x7ff\u200be"
    cleaned = bm.sanitize_component(dirty)
    assert all(unicodedata.category(ch) not in {"Cc", "Cf"} for ch in cleaned)
    assert "\n" not in cleaned and "\r" not in cleaned and "\x00" not in cleaned
    assert "_" in cleaned

    assert bm.sanitize_component("  ..  ") == "_"
    assert bm.sanitize_component(".") == "_"
    assert bm.sanitize_component("..") == "_"
    assert bm.sanitize_component("") == "_"
    assert bm.sanitize_component(None) == "_"
    assert bm.sanitize_component("Name... ") == "Name"
    assert bm.sanitize_component("a    b") == "a b"


def test_sanitize_component_unicode_nfc_and_byte_limit() -> None:
    decomposed = "Е" + "\u0308"  # Ё в NFD
    assert bm.sanitize_component(decomposed) == "Ё"
    assert unicodedata.is_normalized("NFC", bm.sanitize_component(decomposed))

    cyrillic = "Я" * 200  # 400 байт UTF-8
    cleaned = bm.sanitize_component(cyrillic)
    assert len(cleaned.encode("utf-8")) <= 255
    assert len(cleaned.encode("utf-8")) > 240
    assert cleaned == "Я" * 127  # 254 байта

    emoji = "😀" * 100  # 400 байт
    cleaned_emoji = bm.sanitize_component(emoji)
    assert len(cleaned_emoji.encode("utf-8")) <= 255
    assert cleaned_emoji == "😀" * 63


def test_build_track_path_format_and_limit() -> None:
    used: set[str] = set()
    record = catalog_record(title="Но уже", artists=["LILDRUGHILL"], album="glow", track_no=1)
    path = bm.build_track_path(record, used)
    assert path == "LILDRUGHILL/glow/01 - Но уже.flac"
    assert "\\" not in path and not path.startswith("/")
    assert unicodedata.is_normalized("NFC", path)

    long_title = "Т" * 300
    long_path = bm.build_track_path(
        catalog_record(title=long_title, artists=["A" * 300], album="B" * 300),
        used,
    )
    parts = long_path.split("/")
    assert len(parts) == 3
    assert all(len(part.encode("utf-8")) <= 255 for part in parts)
    assert parts[2].endswith(".flac")
    assert ".." not in parts


def test_build_track_path_sanitizes_dangerous_names() -> None:
    used: set[str] = set()
    record = catalog_record(
        title="../evil\x00/name\\test\n",
        artists=["../Artist"],
        album="AC/DC\\Live",
        track_no=3,
    )
    path = bm.build_track_path(record, used)
    assert path.startswith("_Artist/AC_DC_Live/03 - ")
    parts = path.split("/")
    assert len(parts) == 3
    assert all(part not in {".", ".."} for part in parts)
    assert "\\" not in path and "\x00" not in path and "\n" not in path
    assert path.count("/") == 2


def test_build_track_path_duplicates_casefold() -> None:
    used: set[str] = set()
    first = bm.build_track_path(catalog_record(title="Same"), used)
    second = bm.build_track_path(catalog_record(title="Same"), used)
    third = bm.build_track_path(catalog_record(title="same"), used)
    assert first == "Artist/Album/00 - Same.flac"
    assert second == "Artist/Album/00 - Same (2).flac"
    assert third == "Artist/Album/00 - same (3).flac"
    assert len({first.casefold(), second.casefold(), third.casefold()}) == 3

    # Длинное имя с суффиксом тоже укладывается в 255 байт.
    long_used: set[str] = set()
    long_record = catalog_record(title="Ж" * 400)
    long_first = bm.build_track_path(long_record, long_used)
    long_second = bm.build_track_path(long_record, long_used)
    assert long_first != long_second
    assert len(long_second.rsplit("/", 1)[-1].encode("utf-8")) <= 255
    assert long_second.endswith(" (2).flac")


def test_build_manifest_record_schema() -> None:
    used: set[str] = set()
    record = catalog_record(
        artists=["Artist One", "Artist Two"],
        aliases=[
            {
                "track_uri": "spotify:track:alt",
                "spotify_track_id": "alt",
                "title": "Track Title",
                "artists": ["Artist One"],
                "album": "Album",
                "duration_ms": 123000,
                "context": "top2026",
            }
        ],
        contexts=["liked", "top2026"],
        top_rank=7,
    )
    manifest = bm.build_manifest_record(record, used)
    expected_keys = [
        "id",
        "isrc",
        "title",
        "artists",
        "album",
        "album_artist",
        "release_date",
        "duration_ms",
        "track_no",
        "disc_no",
        "label",
        "path",
        "format",
        "size_bytes",
        "sha256",
        "source",
        "alt_sources",
        "ids",
        "aliases",
        "added_at",
        "contexts",
        "top_rank",
        "artwork_url",
        "lyrics",
        "synced_lyrics",
        "deleted",
        "deleted_at",
        "updated_at",
        "updated_by",
    ]
    assert list(manifest.keys()) == expected_keys
    assert manifest["album_artist"] is None
    assert manifest["track_no"] is None and manifest["disc_no"] is None
    assert manifest["format"] is None and manifest["size_bytes"] is None
    assert manifest["sha256"] is None and manifest["source"] is None
    assert manifest["alt_sources"] == []
    assert manifest["ids"] == {
        "spotify_track_id": "main",
        "spotify_uri": "spotify:track:main",
        "deezer_id": None,
        "musicbrainz_recording_id": None,
    }
    assert manifest["aliases"] == [
        {
            "spotify_uri": "spotify:track:alt",
            "spotify_track_id": "alt",
            "title": "Track Title",
            "artists": ["Artist One"],
            "album": "Album",
            "duration_ms": 123000,
            "contexts": ["top2026"],
            "top_rank": None,
        }
    ]
    assert manifest["artwork_url"] is None and manifest["lyrics"] is None
    assert manifest["synced_lyrics"] is None
    assert manifest["deleted"] is False
    assert manifest["deleted_at"] is None
    assert manifest["updated_by"] == "seed"
    assert manifest["added_at"] == "2026-01-01T00:00:00Z"
    assert manifest["top_rank"] == 7
    assert manifest["label"] == "Label"


def test_build_add_payload_strips_service_and_none_fields() -> None:
    used: set[str] = set()
    record = catalog_record(
        artists=["Artist"],
        aliases=[
            {
                "track_uri": "spotify:track:alt",
                "spotify_track_id": "alt",
                "title": "Track Title",
                "artists": ["Artist"],
                "album": "Album",
                "duration_ms": 123000,
                "context": "liked",
            }
        ],
        contexts=["liked"],
        top_rank=None,
    )
    manifest = bm.build_manifest_record(record, used)
    payload = bm.build_add_payload(manifest)
    for banned in ("id", "deleted", "deleted_at", "updated_at", "updated_by"):
        assert banned not in payload
    # Все None-поля верхнего уровня и вложенных структур вычищены.
    assert all(value is not None for value in payload.values())
    for field in ("format", "size_bytes", "sha256", "source", "track_no", "disc_no", "top_rank", "artwork_url", "lyrics", "synced_lyrics"):
        assert field not in payload
    assert payload["ids"] == {
        "spotify_track_id": "main",
        "spotify_uri": "spotify:track:main",
    }
    assert "album_artist" not in payload
    alias = payload["aliases"][0]
    assert alias == {
        "spotify_uri": "spotify:track:alt",
        "spotify_track_id": "alt",
        "title": "Track Title",
        "artists": ["Artist"],
        "album": "Album",
        "duration_ms": 123000,
        "contexts": ["liked"],
    }
    assert "top_rank" not in alias

    # top_rank, если задан, сохраняется.
    ranked = bm.build_add_payload(bm.build_manifest_record(catalog_record(top_rank=5), set()))
    assert ranked["top_rank"] == 5
    # Формат/размер/хеш, если заданы, не теряются.
    filled = bm.build_manifest_record(
        catalog_record(format="flac", size_bytes=123, sha256="a" * 64), set()
    )
    filled_payload = bm.build_add_payload(filled)
    assert filled_payload["format"] == "flac"
    assert filled_payload["size_bytes"] == 123
    assert filled_payload["sha256"] == "a" * 64
    # artwork_url, lyrics и synced_lyrics переносятся, если non-null, и вычищаются из add при null.
    enriched = bm.build_manifest_record(
        catalog_record(
            artwork_url="https://cdn-images.dzcdn.net/images/cover/x/500x500.jpg",
            lyrics="line1\nline2",
            synced_lyrics="[00:01.00] line1\n[00:02.00] line2",
        ),
        set(),
    )
    enriched_payload = bm.build_add_payload(enriched)
    assert enriched_payload["artwork_url"] == "https://cdn-images.dzcdn.net/images/cover/x/500x500.jpg"
    assert enriched_payload["lyrics"] == "line1\nline2"
    assert enriched_payload["synced_lyrics"] == "[00:01.00] line1\n[00:02.00] line2"


def test_build_filename_bounds_and_ext_sanitization() -> None:
    assert bm.sanitize_extension("vorbis") == ".ogg"
    assert bm.sanitize_extension(".VORBIS") == ".ogg"
    assert bm.sanitize_extension("opus") == ".opus"
    assert bm.sanitize_extension("MPEG") == ".mp3"
    assert bm.sanitize_extension("../../Evil\x00/EXE") == ".evilexe"
    assert len(bm.sanitize_extension("a" * 100).encode("utf-8")) <= 17
    assert bm.sanitize_extension("") == ".flac"

    # Очень длинное расширение и маленький max_bytes не зацикливают функцию.
    long_name = bm.build_filename("01", "Заголовок", "." + "x" * 1000, max_bytes=255)
    assert len(long_name.encode("utf-8")) <= 255
    assert long_name.startswith("01 - ")
    assert long_name.endswith(".xxxxxxxxxxxxxxxx")  # 16 символов расширения

    tiny = bm.build_filename("01", "Трек", ".flac", max_bytes=10)
    assert len(tiny.encode("utf-8")) <= 10
    assert tiny.startswith("01 - ")
    minimal = bm.build_filename("01", "Трек", ".flac", max_bytes=1)
    assert len(minimal.encode("utf-8")) <= 1
    with pytest.raises(ValueError):
        bm.build_filename("01", "Трек", ".flac", max_bytes=0)

    # Расширение из поля format: vorbis -> .ogg, мусор санитизируется.
    used: set[str] = set()
    path = bm.build_track_path(catalog_record(format="vorbis"), used)
    assert path.endswith(".ogg")
    weird = bm.build_track_path(catalog_record(format="../FLAC\x00/.."), used)
    assert weird.endswith(".flac")
    assert "\\" not in weird and "\x00" not in weird and weird.count("/") == 2


def test_uniquify_filename_long_suffix_fits_limit() -> None:
    base = bm.build_filename("01", "Очень длинный заголовок " * 20, ".flac")
    result = bm.uniquify_filename(base, 10**100)
    assert len(result.encode("utf-8")) <= 255
    assert result.endswith(".flac")
    result2 = bm.uniquify_filename(base, 2, max_bytes=20)
    assert len(result2.encode("utf-8")) <= 20
    with pytest.raises(ValueError):
        bm.uniquify_filename(base, 2, max_bytes=0)


def test_cli_limit_dry_run_and_deterministic_ops(tmp_path: Path) -> None:
    catalog_path = tmp_path / "catalog.jsonl"
    records = [catalog_record(isrc=f"AAA{i:010d}", id=f"trk_AAA{i:010d}", title=f"T{i}") for i in range(4)]
    catalog_path.write_text(
        "".join(json.dumps(r, ensure_ascii=False) + "\n" for r in records),
        encoding="utf-8",
    )

    dry_dir = tmp_path / "dry"
    assert bm.main(["--catalog", str(catalog_path), "--out-dir", str(dry_dir), "--limit", "2", "--dry-run"]) == 0
    assert not dry_dir.exists()

    out_dir = tmp_path / "out"
    assert bm.main(["--catalog", str(catalog_path), "--out-dir", str(out_dir), "--limit", "2"]) == 0
    snapshot_path = out_dir / "manifest-snapshot.jsonl"
    ops_path = out_dir / "initial-ops.json"
    assert snapshot_path.is_file() and ops_path.is_file()
    snapshot = [json.loads(line) for line in snapshot_path.read_text(encoding="utf-8").splitlines()]
    assert len(snapshot) == 2
    ops_payload = json.loads(ops_path.read_text(encoding="utf-8"))
    ops = ops_payload["ops"]
    assert len(ops) == 2
    assert [op["device_id"] for op in ops] == ["seed", "seed"]
    assert [op["op_id"] for op in ops] == ["seed-add-AAA0000000000", "seed-add-AAA0000000001"]
    assert [op["track_id"] for op in ops] == ["trk_AAA0000000000", "trk_AAA0000000001"]
    assert [op["ts"] for op in ops] == [
        "2026-12-29T00:00:00.000Z",
        "2026-12-29T00:00:00.001Z",
    ]
    add = ops[0]["set"]["add"]
    assert "id" not in add and "updated_at" not in add and "updated_by" not in add
    assert "deleted" not in add and "deleted_at" not in add
    for key, value in add.items():
        assert value is not None, f"null в add payload: {key}"
        if isinstance(value, dict):
            assert all(inner is not None for inner in value.values()), key
    assert add["path"] == snapshot[0]["path"]
    assert "format" not in add and "size_bytes" not in add and "sha256" not in add
    assert "source" not in add and "track_no" not in add and "disc_no" not in add

    first_snapshot = snapshot_path.read_bytes()
    first_ops = ops_path.read_bytes()
    assert bm.main(["--catalog", str(catalog_path), "--out-dir", str(out_dir), "--limit", "2"]) == 0
    assert snapshot_path.read_bytes() == first_snapshot
    assert ops_path.read_bytes() == first_ops
    assert not any(p.name.endswith(".tmp") for p in out_dir.iterdir())
    chunk_files = sorted(out_dir.glob("initial-ops-*.json"))
    assert [p.name for p in chunk_files] == ["initial-ops-000.json"]
    chunk_ops = json.loads(chunk_files[0].read_text(encoding="utf-8"))["ops"]
    assert len(chunk_ops) == 2
    assert len(chunk_files[0].read_bytes()) <= bm.MAX_BATCH_BYTES


def test_cli_negative_limit_and_missing_catalog(tmp_path: Path) -> None:
    missing = tmp_path / "missing.jsonl"
    assert bm.main(["--catalog", str(missing), "--out-dir", str(tmp_path)]) == 2
    catalog_path = tmp_path / "c.jsonl"
    catalog_path.write_text("", encoding="utf-8")
    assert bm.main(["--catalog", str(catalog_path), "--out-dir", str(tmp_path), "--limit", "-1"]) == 2
    assert bm.main(["--catalog", str(catalog_path), "--out-dir", str(tmp_path), "--chunk-size", "0"]) == 2


@pytest.mark.skipif(not REAL_CATALOG.is_file(), reason="catalog.jsonl недоступен")
def test_real_catalog_manifest_paths_unique_and_safe(tmp_path: Path) -> None:
    catalog = bm.load_catalog(REAL_CATALOG)
    manifest = bm.build_manifest_records(catalog)
    assert len(manifest) == 1745
    assert [r["id"] for r in manifest] == sorted(r["id"] for r in manifest)
    for row in manifest:
        assert row["album_artist"] is None
        uris = [alias["spotify_uri"] for alias in row["aliases"]]
        assert uris == sorted(uris)
        assert row["contexts"] == sorted(set(row["contexts"]))
    paths = [record["path"] for record in manifest]
    assert len(set(paths)) == 1745
    for path in paths:
        assert not path.startswith("/") and "\\" not in path
        parts = path.split("/")
        assert len(parts) == 3
        assert all(part not in {"", ".", ".."} for part in parts)
        assert all(len(part.encode("utf-8")) <= 255 for part in parts)
        assert unicodedata.is_normalized("NFC", path)
        assert all(part and part[0] != "." for part in parts)
    # Синхронизация алиасов и ids со схемой server/internal/protocol/catalog.go.
    alias_rows = 0
    catalog_by_id = {row["id"]: row for row in catalog}
    for manifest_row in manifest:
        catalog_row = catalog_by_id[manifest_row["id"]]
        assert manifest_row["ids"]["spotify_track_id"] == catalog_row["spotify_track_id"]
        assert manifest_row["ids"]["spotify_uri"] == catalog_row["spotify_uri"]
        expected_aliases = [
            {
                "spotify_uri": alias["track_uri"],
                "spotify_track_id": alias["spotify_track_id"],
                "title": alias["title"],
                "artists": list(alias["artists"]),
                "album": alias["album"],
                "duration_ms": alias["duration_ms"],
                "contexts": [alias["context"]] if alias.get("context") else [],
                "top_rank": None,
            }
            for alias in catalog_row["aliases"]
        ]
        expected_aliases.sort(key=lambda item: item["spotify_uri"])
        assert manifest_row["aliases"] == expected_aliases
        alias_rows += len(manifest_row["aliases"])
    assert alias_rows == 168
    ops = bm.build_initial_ops(manifest)
    assert len(ops) == 1745
    assert len({op["op_id"] for op in ops}) == 1745
    assert len({op["ts"] for op in ops}) == 1745
    for op in ops:
        add = op["set"]["add"]
        assert "deleted" not in add and "deleted_at" not in add
        assert "album_artist" not in add
        assert all(value is not None for value in add.values())
        assert set(add["ids"]) == {"spotify_track_id", "spotify_uri"}
    batches = bm.batch_ops(ops)
    # Число чанков зависит от объёма опциональных artwork_url/lyrics в каталоге.
    assert batches and sum(len(batch) for batch in batches) == 1745
    assert all(0 < len(batch) <= 500 for batch in batches)
    for batch in batches:
        encoded = bm.serialize_ops_batch(batch).encode("utf-8")
        assert len(encoded) <= 1048576


def test_manifest_canonical_order_and_alias_sorting() -> None:
    records = [
        catalog_record(
            id="trk_ZZZ",
            isrc="ZZZ000000001",
            aliases=[
                {"track_uri": "spotify:track:z", "spotify_track_id": "z", "title": "Z", "artists": ["A"], "album": "A", "duration_ms": 1, "context": "liked"},
                {"track_uri": "spotify:track:a", "spotify_track_id": "a", "title": "A", "artists": ["A"], "album": "A", "duration_ms": 1, "context": "top2026"},
            ],
            contexts=["top2026", "liked", "liked"],
        ),
        catalog_record(id="trk_AAA", isrc="AAA000000001"),
    ]
    manifest = bm.build_manifest_records(records)
    assert [r["id"] for r in manifest] == ["trk_AAA", "trk_ZZZ"]
    assert [a["spotify_uri"] for a in manifest[1]["aliases"]] == [
        "spotify:track:a",
        "spotify:track:z",
    ]
    assert manifest[1]["contexts"] == ["liked", "top2026"]
    ops = bm.build_initial_ops(manifest)
    assert [op["track_id"] for op in ops] == ["trk_AAA", "trk_ZZZ"]
    assert [op["ts"] for op in ops] == [
        "2026-12-29T00:00:00.000Z",
        "2026-12-29T00:00:00.001Z",
    ]


def test_chunks_split_by_size_and_stale_cleanup(tmp_path: Path) -> None:
    catalog = [catalog_record(isrc=f"AAA{i:010d}", id=f"trk_AAA{i:010d}", title=f"T{i}") for i in range(5)]
    manifest = bm.build_manifest_records(catalog)
    ops = bm.build_initial_ops(manifest)
    (tmp_path / "initial-ops-999.json").write_text("stale", encoding="utf-8")
    bm.write_outputs(tmp_path, manifest, ops, chunk_size=2)
    chunk_files = sorted(tmp_path.glob("initial-ops-*.json"))
    assert [p.name for p in chunk_files] == [
        "initial-ops-000.json",
        "initial-ops-001.json",
        "initial-ops-002.json",
    ]
    sizes = [len(json.loads(p.read_text(encoding="utf-8"))["ops"]) for p in chunk_files]
    assert sizes == [2, 2, 1]
    assert all(len(p.read_bytes()) <= bm.MAX_BATCH_BYTES for p in chunk_files)

    # Разбиение по байтам: даже один маленький байтовый лимит делит на чанки.
    tiny_batches = bm.batch_ops(ops, chunk_size=500, max_bytes=1200)
    assert sum(len(batch) for batch in tiny_batches) == 5
    assert all(len(bm.serialize_ops_batch(batch).encode("utf-8")) <= 1200 for batch in tiny_batches)
    with pytest.raises(ValueError):
        bm.batch_ops(ops, chunk_size=1, max_bytes=10)
    with pytest.raises(ValueError):
        bm.batch_ops(ops, chunk_size=0)


@pytest.mark.skipif(not REAL_CATALOG.is_file(), reason="catalog.jsonl недоступен")
def test_real_catalog_snapshot_matches_catalog_fields(tmp_path: Path) -> None:
    catalog = bm.load_catalog(REAL_CATALOG)
    manifest = bm.build_manifest_records(catalog)
    by_id = {row["id"]: row for row in catalog}
    assert len(manifest) == len(by_id) == 1745
    for row in manifest:
        src = by_id[row["id"]]
        assert row["id"] == src["id"]
        assert row["isrc"] == src["isrc"]
        assert row["title"] == src["title"]
        assert row["artists"] == src["artists"]
        assert row["album"] == src["album"]
        assert row["album_artist"] is None
        assert row["release_date"] == src["release_date"]
        assert row["duration_ms"] == src["duration_ms"]
        assert row["label"] == src["label"]
        assert row["added_at"] == src["added_at"]
        assert row["top_rank"] == src["top_rank"]
        assert row["contexts"] == sorted(set(src["contexts"]))
        assert row["ids"]["spotify_track_id"] == src["spotify_track_id"]
        assert row["ids"]["spotify_uri"] == src["spotify_uri"]
        assert row["artwork_url"] == src.get("artwork_url")
        assert row["lyrics"] == src.get("lyrics")
        assert row["synced_lyrics"] == src.get("synced_lyrics")
    ops = bm.build_initial_ops(manifest)
    bm.write_outputs(tmp_path, manifest, ops)
    chunks = sorted(tmp_path.glob("initial-ops-*.json"))
    assert chunks
    total = 0
    for chunk in chunks:
        raw = chunk.read_bytes()
        assert len(raw) <= 1048576
        batch = json.loads(raw.decode("utf-8"))["ops"]
        assert 0 < len(batch) <= 500
        total += len(batch)
    assert total == 1745


def test_convert_aliases_merges_duplicate_spotify_uri() -> None:
    record = catalog_record(
        aliases=[
            {
                "track_uri": "spotify:track:dup",
                "spotify_track_id": "dup1",
                "title": "Old",
                "artists": ["Artist A", "Artist B"],
                "album": "Old Album",
                "duration_ms": 111000,
                "context": "liked",
            },
            {
                "track_uri": "spotify:track:dup",
                "spotify_track_id": "dup2",
                "title": "New",
                "artists": [],
                "album": "",
                "duration_ms": 0,
                "context": "top2026",
            },
            {
                "track_uri": "spotify:track:aaa",
                "spotify_track_id": "aaa",
                "title": "First",
                "artists": ["Artist A"],
                "album": "Album",
                "duration_ms": 5000,
                "context": "liked",
            },
        ]
    )
    aliases = bm.convert_aliases(record)
    assert [a["spotify_uri"] for a in aliases] == ["spotify:track:aaa", "spotify:track:dup"]
    dup = aliases[1]
    assert dup == {
        "spotify_uri": "spotify:track:dup",
        "spotify_track_id": "dup2",
        "title": "New",
        "artists": ["Artist A", "Artist B"],
        "album": "",
        "duration_ms": 0,
        "contexts": ["liked", "top2026"],
        "top_rank": None,
    }


def test_chunk_size_capped_by_server_limit(
    tmp_path: Path,
    caplog: pytest.LogCaptureFixture,
) -> None:
    catalog_path = tmp_path / "catalog.jsonl"
    records = [catalog_record(isrc=f"AAA{i:010d}", id=f"trk_AAA{i:010d}", title=f"T{i}") for i in range(3)]
    catalog_path.write_text(
        "".join(json.dumps(r, ensure_ascii=False) + "\n" for r in records),
        encoding="utf-8",
    )
    for bad_size in (501, 1000):
        out_dir = tmp_path / f"out-{bad_size}"
        with caplog.at_level(logging.ERROR, logger="ponify.build_manifest"):
            assert bm.main(["--catalog", str(catalog_path), "--out-dir", str(out_dir), "--chunk-size", str(bad_size)]) == 2
        assert not out_dir.exists()
        assert "превышает серверный лимит 500" in caplog.text
    assert bm.main(["--catalog", str(catalog_path), "--out-dir", str(tmp_path / "ok-500"), "--chunk-size", "500"]) == 0
    chunk = json.loads((tmp_path / "ok-500" / "initial-ops-000.json").read_text(encoding="utf-8"))
    assert len(chunk["ops"]) == 3

    manifest = bm.build_manifest_records(records)
    ops = bm.build_initial_ops(manifest)
    assert len(bm.batch_ops(ops, chunk_size=500)) == 1
    with pytest.raises(ValueError, match="превышает серверный лимит 500"):
        bm.batch_ops(ops, chunk_size=501)
    with pytest.raises(ValueError, match="превышает серверный лимит 500"):
        bm.batch_ops(ops, chunk_size=1000)


# --- --sources: sources.jsonl -> source/alt_sources ---


def youtube_candidate(video_id: str = "vid00000001", **overrides: object) -> dict[str, object]:
    candidate: dict[str, object] = {
        "type": "youtube",
        "provider": "youtube",
        "video_id": video_id,
        "url": f"https://www.youtube.com/watch?v={video_id}",
        "query": "Artist Track Title",
        "verified": True,
        "found": True,
        "search_only": False,
        "quality": "opus_128_160",
        "trust": 0.45,
    }
    candidate.update(overrides)
    return candidate


def torrent_candidate(infohash: str = "A" * 40, **overrides: object) -> dict[str, object]:
    candidate: dict[str, object] = {
        "type": "torrent",
        "provider": "apibay",
        "infohash": infohash,
        "magnet": f"magnet:?xt=urn:btih:{infohash}&dn=Artist%20-%20Track&tr=udp://tracker.example:80",
        "files": ["Artist - Album/01 - Track.mp3"],
        "quality": "mp3_320",
        "found": True,
        "search_only": False,
        "seeders": 5,
        "trust": 0.72,
        "note": "лишнее поле",
    }
    candidate.update(overrides)
    return candidate


def soulseek_candidate(query: str = "Artist Track Title", **overrides: object) -> dict[str, object]:
    candidate: dict[str, object] = {
        "type": "soulseek",
        "provider": "soulseek",
        "query": query,
        "quality": "flac (искать FLAC; при отсутствии — mp3_320)",
        "found": False,
        "search_only": True,
        "trust": 0.32,
        "note": "поиск вручную",
    }
    candidate.update(overrides)
    return candidate


def source_row(track_id: str = "trk_USABC1234567", **overrides: object) -> dict[str, object]:
    row: dict[str, object] = {
        "id": track_id,
        "isrc": "USABC1234567",
        "title": "Track Title",
        "artists": ["Artist"],
        "album": "Album",
        "best_candidate": None,
        "candidates": [],
    }
    row.update(overrides)
    return row


def collect_recipe_keys(value: object) -> list[str]:
    keys: list[str] = []
    if isinstance(value, dict):
        for key, item in value.items():
            keys.append(str(key))
            keys.extend(collect_recipe_keys(item))
    elif isinstance(value, list):
        for item in value:
            keys.extend(collect_recipe_keys(item))
    return keys


def assert_no_forbidden_keys(value: object) -> None:
    for key in collect_recipe_keys(value):
        lowered = key.lower()
        for bad in bm.SECRET_KEY_PARTS:
            assert bad not in lowered, f"запрещённый ключ {key!r}"


def test_map_sources_youtube_verified_source_and_soulseek_alt() -> None:
    stats = bm.new_sources_stats()
    row = source_row(
        best_candidate=youtube_candidate(),
        candidates=[
            youtube_candidate(),
            soulseek_candidate(),
            {"type": "deezer", "found": True, "quality": "flac (только с ARL/Premium)"},
        ],
    )
    source, alt_sources = bm.map_track_sources(row, stats=stats)
    assert source == {
        "type": "youtube",
        "video_id": "vid00000001",
        "url": "https://www.youtube.com/watch?v=vid00000001",
        "query": "Artist Track Title",
        "quality": "opus_128",
    }
    assert alt_sources == [
        {"type": "soulseek", "query": "Artist Track Title", "quality": "flac"}
    ]
    # rutracker/deezer/лишние trust/note/seeders в рецепт не попадают.
    assert "provider" not in source and "trust" not in source and "note" not in source
    assert stats["source_from_best"] == 1 and stats["source_from_fallback"] == 0


def test_map_sources_torrent_best_canonicalizes_and_adds_alts() -> None:
    hash_a = "A" * 40
    hash_b = "B" * 40
    stats = bm.new_sources_stats()
    row = source_row(
        best_candidate=torrent_candidate(hash_a, quality="mp3_320"),
        candidates=[
            torrent_candidate(hash_a, quality="mp3_320"),
            torrent_candidate(hash_b, quality="mp3_vbr0", files=["02 - Other.flac"]),
            youtube_candidate(),
            soulseek_candidate(),
        ],
    )
    source, alt_sources = bm.map_track_sources(row, stats=stats)
    assert source == {
        "type": "torrent",
        "infohash": hash_a.lower(),
        "magnet": f"magnet:?xt=urn:btih:{hash_a.lower()}",
        "files": ["Artist - Album/01 - Track.mp3"],
        "quality": "mp3_320",
    }
    # magnet канонизирован до xt без dn/tr; порядок alt — по каноническому JSON.
    assert "dn=" not in source["magnet"] and "tr=" not in source["magnet"]
    assert alt_sources == sorted(alt_sources, key=bm.canonical_json)
    types = [recipe["type"] for recipe in alt_sources]
    assert types.count("soulseek") == 1
    assert types.count("youtube") == 1
    assert types.count("torrent") == 1
    torrent_alt = next(recipe for recipe in alt_sources if recipe["type"] == "torrent")
    assert torrent_alt == {
        "type": "torrent",
        "infohash": hash_b.lower(),
        "magnet": f"magnet:?xt=urn:btih:{hash_b.lower()}",
        "files": ["02 - Other.flac"],
        "quality": "mp3_vbr0",
    }
    youtube_alt = next(recipe for recipe in alt_sources if recipe["type"] == "youtube")
    assert youtube_alt["quality"] == "opus_128"
    # Выбранный source не дублируется в alt_sources.
    assert all(bm.canonical_json(recipe) != bm.canonical_json(source) for recipe in alt_sources)


def test_map_sources_rutracker_best_falls_back_to_verified_youtube() -> None:
    stats = bm.new_sources_stats()
    row = source_row(
        best_candidate={
            "type": "rutracker",
            "found": True,
            "search_only": False,
            "needs_account": True,
            "quality": "flac (поиск по раздачам; нужен аккаунт+VPN)",
            "url": "https://rutracker.org/forum/viewtopic.php?t=1",
        },
        candidates=[
            {"type": "rutracker", "found": True, "quality": "flac"},
            youtube_candidate(video_id="fallback001"),
            soulseek_candidate("Artist Track Title"),
        ],
    )
    source, alt_sources = bm.map_track_sources(row, stats=stats)
    assert source is not None and source["type"] == "youtube"
    assert source["video_id"] == "fallback001"
    assert source["quality"] == "opus_128"
    assert alt_sources == [
        {"type": "soulseek", "query": "Artist Track Title", "quality": "flac"}
    ]
    assert stats["source_from_best"] == 0 and stats["source_from_fallback"] == 1


def test_map_sources_null_best_unresolved_variants() -> None:
    stats = bm.new_sources_stats()
    # null best + только неподтверждённый youtube + soulseek -> source нет, alt soulseek.
    unverified = youtube_candidate(
        video_id="unverified1",
        verified=False,
        found=False,
        search_only=True,
        confidence="low",
    )
    row = source_row(
        best_candidate=None,
        candidates=[unverified, soulseek_candidate("Fallback Query")],
    )
    source, alt_sources = bm.map_track_sources(row, stats=stats)
    assert source is None
    assert alt_sources == [
        {"type": "soulseek", "query": "Fallback Query", "quality": "flac"}
    ]

    # null best + verified youtube -> fallback youtube.
    row_yt = source_row(best_candidate=None, candidates=[youtube_candidate("verified001")])
    source_yt, alt_yt = bm.map_track_sources(row_yt, stats=stats)
    assert source_yt is not None and source_yt["video_id"] == "verified001"
    assert alt_yt == [
        {"type": "soulseek", "query": "Artist Track Title", "quality": "flac"}
    ]

    # Нет кандидатов и нет метаданных -> source None, alt [].
    row_empty = source_row(best_candidate=None, candidates=[], artists=[], title="")
    source_empty, alt_empty = bm.map_track_sources(row_empty, stats=stats)
    assert source_empty is None and alt_empty == []


def test_map_sources_forbidden_keys_dropped_without_error() -> None:
    stats = bm.new_sources_stats()
    poisoned_youtube = youtube_candidate(
        video_id="cleanvid001",
        Cookie="secret-cookie-value",
        ARL="secret-arl-value",
        token="secret-token-value",
        Authorization="Bearer secret-auth",
        password="secret-password",
        client_secret="secret-client",
        session_id="secret-session",
        nested={"SessionCookie": "secret-nested", "items": [{"myToken": "secret-list"}]},
    )
    poisoned_torrent = torrent_candidate(
        "C" * 40,
        **{"info_hash_extra": "x", "Cookie": "secret-torrent-cookie"},
    )
    poisoned_soulseek = soulseek_candidate(
        "Artist Track Title",
        session="secret-soulseek-session",
        Arl="secret-soulseek-arl",
    )
    row = source_row(
        best_candidate=poisoned_youtube,
        candidates=[poisoned_youtube, poisoned_torrent, poisoned_soulseek],
    )
    source, alt_sources = bm.map_track_sources(row, stats=stats)
    assert source is not None and source["type"] == "youtube"
    # poisoned_youtube (9 ключей, best+candidate дедуп) + torrent (1) + soulseek (2)
    assert stats["forbidden_keys_dropped"] == 12
    combined = [source, *alt_sources]
    assert_no_forbidden_keys(combined)
    dumped = json.dumps(combined, ensure_ascii=False)
    for marker in (
        "secret-cookie-value",
        "secret-arl-value",
        "secret-token-value",
        "Secret",
        "cookie",
        "session",
        "arl",
        "token",
    ):
        assert marker.lower() not in dumped.lower()


def test_map_sources_alt_dedup_sort_and_determinism() -> None:
    hash_a, hash_b, hash_c = "A" * 40, "B" * 40, "C" * 40
    candidates = [
        torrent_candidate(hash_a),
        torrent_candidate(hash_b, quality="flac"),
        torrent_candidate(hash_b, quality="flac"),
        torrent_candidate(hash_c, quality="mp3_192"),
        youtube_candidate("vid00000001", query="q1"),
        youtube_candidate("vid00000001", query="q2", url="https://youtu.be/vid00000001"),
        youtube_candidate("vid00000002", query="q3"),
        soulseek_candidate("Zeta Query"),
        soulseek_candidate("Alpha Query"),
    ]
    row = source_row(best_candidate=candidates[0], candidates=candidates)
    stats = bm.new_sources_stats()
    source, alt_sources = bm.map_track_sources(row, stats=stats)
    assert source is not None and source["infohash"] == hash_a.lower()

    keys = [bm.canonical_json(recipe) for recipe in alt_sources]
    assert keys == sorted(keys)
    assert len(keys) == len(set(keys))
    yt = [recipe for recipe in alt_sources if recipe["type"] == "youtube"]
    # Дубли youtube режутся по video_id (первый кандидат побеждает).
    assert [recipe["video_id"] for recipe in yt] == ["vid00000001", "vid00000002"]
    assert yt[0]["query"] == "q1"
    # soulseek-рецепт один: query выбирается детерминированно (первый по каноническому JSON).
    ss = [recipe for recipe in alt_sources if recipe["type"] == "soulseek"]
    assert ss == [{"type": "soulseek", "query": "Alpha Query", "quality": "flac"}]
    torrent_alts = [recipe for recipe in alt_sources if recipe["type"] == "torrent"]
    assert {recipe["infohash"] for recipe in torrent_alts} == {hash_b.lower(), hash_c.lower()}

    # Детерминизм и независимость alt-порядка от перестановки candidates.
    source2, alt2 = bm.map_track_sources(row, stats=bm.new_sources_stats())
    assert source2 == source and alt2 == alt_sources
    reversed_row = source_row(best_candidate=candidates[0], candidates=list(reversed(candidates)))
    source3, alt3 = bm.map_track_sources(reversed_row, stats=bm.new_sources_stats())
    assert source3 == source and alt3 == alt_sources


def test_quality_normalization_and_infohash_helpers() -> None:
    assert bm.normalize_youtube_quality("opus_128_160") == "opus_128"
    assert bm.normalize_youtube_quality("OPUS_128_160 ") == "opus_128"
    assert bm.normalize_youtube_quality("opus 128 160") == "opus_128"
    assert bm.normalize_youtube_quality("opus_128k") == "opus_128"
    assert bm.normalize_youtube_quality("opus_160") == "opus_160"
    assert bm.normalize_youtube_quality("opus_1024") == "opus_1024"
    assert bm.normalize_youtube_quality("opus_2048") == "opus"
    assert bm.normalize_youtube_quality("opus_0") == "opus"
    assert bm.normalize_youtube_quality("mp3_320") == "mp3_320"
    assert bm.normalize_youtube_quality("aac_128") == "aac_128"
    assert bm.normalize_youtube_quality("aac") == "aac"
    assert bm.normalize_youtube_quality("mp3_vbr0") == "mp3"
    assert bm.normalize_youtube_quality("192K") == "192K"
    assert bm.normalize_youtube_quality("128") == "128K"
    assert bm.normalize_youtube_quality("0") == "0"
    assert bm.normalize_youtube_quality("999") == "999"
    assert bm.normalize_youtube_quality("-1") is None
    assert bm.normalize_youtube_quality("opus_-1") is None
    assert bm.normalize_youtube_quality("flac") is None
    assert bm.normalize_youtube_quality("flac_16_44100") is None
    assert bm.normalize_youtube_quality("unknown (проверить)") is None
    assert bm.normalize_youtube_quality(None) is None

    assert bm.normalize_torrent_quality("mp3_320") == "mp3_320"
    assert bm.normalize_torrent_quality("mp3_vbr0") == "mp3_vbr0"
    assert bm.normalize_torrent_quality("flac_16_44100") == "flac_16_44100"
    assert bm.normalize_torrent_quality("FLAC") == "flac"
    assert bm.normalize_torrent_quality("flac (поиск по раздачам)") == "flac"
    assert bm.normalize_torrent_quality("unknown (проверить после входа)") is None

    hex_hash = "a" * 40
    base32_hash = __import__("base64").b32encode(bytes.fromhex(hex_hash)).decode("ascii")
    assert bm.normalize_infohash(hex_hash.upper()) == hex_hash
    assert bm.normalize_infohash(base32_hash) == hex_hash
    assert bm.normalize_infohash("not-a-hash") is None
    assert bm.magnet_infohash(f"magnet:?xt=urn:btih:{hex_hash.upper()}&dn=x") == hex_hash
    assert bm.magnet_infohash("https://example.org/a.torrent") is None
    assert bm.canonical_http_url("https://user:pass@example.org/a.torrent?token=x#f") == (
        "https://example.org/a.torrent"
    )
    assert bm.canonical_http_url("http://example.org:abc/x") is None
    assert bm.canonical_http_url("http://[bad/x") is None
    assert bm.canonical_http_url("https://example.org:8080/a?x=1") == (
        "https://example.org:8080/a"
    )
    assert bm.canonical_http_url("ftp://example.org/a") is None


def test_cli_sources_outputs_stats_and_default_unchanged(
    tmp_path: Path,
    capsys: pytest.CaptureFixture[str],
) -> None:
    catalog_path = tmp_path / "catalog.jsonl"
    catalog_rows = [
        catalog_record(isrc="AAA000000001", id="trk_AAA000000001", title="YT Track"),
        catalog_record(isrc="AAA000000002", id="trk_AAA000000002", title="Torrent Track"),
        catalog_record(isrc="AAA000000003", id="trk_AAA000000003", title="No Source"),
    ]
    catalog_path.write_text(
        "".join(json.dumps(r, ensure_ascii=False) + "\n" for r in catalog_rows),
        encoding="utf-8",
    )
    sources_path = tmp_path / "sources.jsonl"
    sources_rows = [
        source_row(
            "trk_AAA000000001",
            title="YT Track",
            best_candidate=youtube_candidate("ytvid000001"),
            candidates=[youtube_candidate("ytvid000001"), soulseek_candidate("Artist YT Track")],
        ),
        source_row(
            "trk_AAA000000002",
            title="Torrent Track",
            best_candidate=torrent_candidate("D" * 40),
            candidates=[torrent_candidate("D" * 40), soulseek_candidate("Artist Torrent Track")],
        ),
        source_row(
            "trk_AAA000000003",
            title="No Source",
            best_candidate={"type": "rutracker", "found": True, "quality": "flac"},
            candidates=[
                {"type": "rutracker", "found": True, "quality": "flac"},
                soulseek_candidate("Artist No Source"),
            ],
        ),
    ]
    sources_path.write_text(
        "".join(json.dumps(r, ensure_ascii=False) + "\n" for r in sources_rows),
        encoding="utf-8",
    )

    # Без --sources вывод прежний: source null, alt_sources [], в add source отсутствует.
    out_default = tmp_path / "out-default"
    assert bm.main(["--catalog", str(catalog_path), "--out-dir", str(out_default)]) == 0
    default_snapshot = [
        json.loads(line)
        for line in (out_default / "manifest-snapshot.jsonl").read_text(encoding="utf-8").splitlines()
    ]
    assert all(row["source"] is None and row["alt_sources"] == [] for row in default_snapshot)
    default_ops = json.loads((out_default / "initial-ops.json").read_text(encoding="utf-8"))["ops"]
    assert all("source" not in op["set"]["add"] for op in default_ops)
    assert all(op["set"]["add"]["alt_sources"] == [] for op in default_ops)

    out_sources = tmp_path / "out-sources"
    capsys.readouterr()
    assert (
        bm.main(
            [
                "--catalog",
                str(catalog_path),
                "--sources",
                str(sources_path),
                "--out-dir",
                str(out_sources),
                "--stats-json",
            ]
        )
        == 0
    )
    stats = json.loads(capsys.readouterr().out)
    assert stats["manifest_records"] == 3
    sources_stats = stats["sources"]
    assert sources_stats["source_types"] == {"torrent": 1, "youtube": 1}
    assert sources_stats["sources_without_source"] == 1
    assert sources_stats["sources_without_any_recipe"] == 0
    assert sources_stats["alt_sources_total"] == 3
    assert sources_stats["alt_sources_tracks"] == 3
    assert sources_stats["alt_sources_types"] == {"soulseek": 3}
    assert sources_stats["source_from_best"] == 2
    assert sources_stats["source_from_fallback"] == 0
    assert sources_stats["forbidden_keys_dropped"] == 0
    assert sources_stats["matched_tracks"] == 3

    snapshot = [
        json.loads(line)
        for line in (out_sources / "manifest-snapshot.jsonl").read_text(encoding="utf-8").splitlines()
    ]
    by_id = {row["id"]: row for row in snapshot}
    assert by_id["trk_AAA000000001"]["source"]["video_id"] == "ytvid000001"
    assert by_id["trk_AAA000000002"]["source"]["type"] == "torrent"
    assert by_id["trk_AAA000000003"]["source"] is None
    for row in snapshot:
        assert row["alt_sources"] == sorted(row["alt_sources"], key=bm.canonical_json)

    ops = json.loads((out_sources / "initial-ops.json").read_text(encoding="utf-8"))["ops"]
    for op in ops:
        add = op["set"]["add"]
        record = by_id[op["track_id"]]
        if record["source"] is None:
            assert "source" not in add
        else:
            assert add["source"] == record["source"]
        assert add["alt_sources"] == record["alt_sources"]
    chunks = sorted(out_sources.glob("initial-ops-*.json"))
    assert chunks and all(len(chunk.read_bytes()) <= bm.MAX_BATCH_BYTES for chunk in chunks)
    chunk_ops = [op for chunk in chunks for op in json.loads(chunk.read_text(encoding="utf-8"))["ops"]]
    assert chunk_ops == ops

    # Повторный запуск детерминирован.
    first_snapshot = (out_sources / "manifest-snapshot.jsonl").read_bytes()
    first_ops = (out_sources / "initial-ops.json").read_bytes()
    assert (
        bm.main(
            [
                "--catalog",
                str(catalog_path),
                "--sources",
                str(sources_path),
                "--out-dir",
                str(out_sources),
            ]
        )
        == 0
    )
    assert (out_sources / "manifest-snapshot.jsonl").read_bytes() == first_snapshot
    assert (out_sources / "initial-ops.json").read_bytes() == first_ops

    # --limit: статистика sources согласована с включёнными records.
    out_limit = tmp_path / "out-limit1"
    capsys.readouterr()
    assert (
        bm.main(
            [
                "--catalog",
                str(catalog_path),
                "--sources",
                str(sources_path),
                "--out-dir",
                str(out_limit),
                "--limit",
                "1",
                "--stats-json",
            ]
        )
        == 0
    )
    limited_stats = json.loads(capsys.readouterr().out)
    assert limited_stats["manifest_records"] == 1
    limited_sources = limited_stats["sources"]
    assert limited_sources["input_rows"] == 1
    assert limited_sources["matched_tracks"] == 1
    assert limited_sources["unmatched_tracks"] == 0
    assert limited_sources["source_types"] == {"youtube": 1}
    assert limited_sources["source_from_best"] == 1
    assert limited_sources["source_from_fallback"] == 0
    assert limited_sources["sources_without_source"] == 0
    assert limited_sources["alt_sources_total"] == 1
    assert limited_sources["alt_sources_tracks"] == 1
    assert limited_sources["alt_sources_types"] == {"soulseek": 1}
    limited_snapshot = [
        json.loads(line)
        for line in (out_limit / "manifest-snapshot.jsonl").read_text(encoding="utf-8").splitlines()
    ]
    assert [row["id"] for row in limited_snapshot] == ["trk_AAA000000001"]

    # Нет файла источников -> код 2; дубли id в sources -> код 1.
    assert (
        bm.main(
            [
                "--catalog",
                str(catalog_path),
                "--sources",
                str(tmp_path / "missing.jsonl"),
                "--out-dir",
                str(tmp_path / "nope"),
            ]
        )
        == 2
    )
    dup_path = tmp_path / "dup-sources.jsonl"
    dup_path.write_text(
        json.dumps(sources_rows[0]) + "\n" + json.dumps(sources_rows[0]) + "\n",
        encoding="utf-8",
    )
    assert (
        bm.main(
            [
                "--catalog",
                str(catalog_path),
                "--sources",
                str(dup_path),
                "--out-dir",
                str(tmp_path / "dup-out"),
            ]
        )
        == 1
    )


def test_build_track_sources_allowed_ids_limits_mapping_stats() -> None:
    rows = [
        source_row(
            "trk_FALLBACK1",
            best_candidate={"type": "rutracker", "found": True, "quality": "flac"},
            candidates=[
                {"type": "rutracker", "found": True, "quality": "flac"},
                youtube_candidate("abcdefghijk"),
                soulseek_candidate("Query"),
            ],
        ),
        source_row(
            "trk_OTHER001",
            best_candidate=youtube_candidate("abcdefghij2"),
            candidates=[youtube_candidate("abcdefghij2")],
        ),
    ]
    mapping, stats = bm.build_track_sources(rows, allowed_ids={"trk_FALLBACK1"})
    assert list(mapping) == ["trk_FALLBACK1"]
    assert stats["input_rows"] == 1
    assert stats["source_from_best"] == 0
    assert stats["source_from_fallback"] == 1
    assert mapping["trk_FALLBACK1"][0]["type"] == "youtube"

    mapping_empty, stats_empty = bm.build_track_sources(rows, allowed_ids=set())
    assert mapping_empty == {}
    assert stats_empty["input_rows"] == 0
    assert stats_empty["source_from_best"] == 0
    assert stats_empty["source_from_fallback"] == 0
    # Дубли id проверяются и вне выборки.
    with pytest.raises(ValueError, match="Дублирующийся id"):
        bm.build_track_sources([rows[1], rows[1]], allowed_ids={"trk_FALLBACK1"})


def test_alt_sources_limits_count_and_bytes_exact_truncation() -> None:
    # Лимит количества: 70 кандидатов (best torrent + 69 других torrent + soulseek)
    # -> в alt_sources помещается 64 записи, 6 отбрасывается.
    torrents = [
        torrent_candidate(f"{index:040x}", files=[f"track-{index}.mp3"])
        for index in range(70)
    ]
    row_count = source_row(
        best_candidate=torrents[0],
        candidates=[*torrents, soulseek_candidate("Limit Query")],
    )
    stats = bm.new_sources_stats()
    source, alts = bm.map_track_sources(row_count, stats=stats)
    assert source is not None and source["infohash"] == f"{0:040x}"
    assert len(alts) == bm.MAX_ALT_SOURCES == 64
    assert len(alts) == len({bm.canonical_json(recipe) for recipe in alts})
    assert alts == sorted(alts, key=bm.canonical_json)
    assert stats["alt_sources_truncated"] == 6
    assert stats["recipes_too_large"] == 0
    assert sum(len(bm.canonical_json(recipe).encode("utf-8")) for recipe in alts) <= (
        bm.MAX_ALT_SOURCES_BYTES
    )
    # Сортировка по каноническому JSON: 69 torrent-кандидатов ("files"...) идут
    # раньше soulseek ("quality"...), поэтому в 64 записи попали только torrent.
    assert all(recipe["type"] == "torrent" for recipe in alts)

    # Лимит байт alt_sources (65536): два крупных, но допустимых torrent-рецепта
    # (~33 КБ каждый) не помещаются вместе; второй отбрасывается.
    big_a = torrent_candidate("1" * 40, files=["a" * 33000])
    big_b = torrent_candidate("2" * 40, files=["b" * 33000])
    yt_source = youtube_candidate("abcdefghijk")
    row_bytes = source_row(
        best_candidate=yt_source,
        candidates=[big_a, big_b, soulseek_candidate("Bytes Query")],
    )
    stats_bytes = bm.new_sources_stats()
    source_bytes, alts_bytes = bm.map_track_sources(row_bytes, stats=stats_bytes)
    assert source_bytes is not None and source_bytes["type"] == "youtube"
    assert stats_bytes["recipes_too_large"] == 0
    assert stats_bytes["alt_sources_truncated"] == 1
    assert len(alts_bytes) == 2
    assert {recipe["type"] for recipe in alts_bytes} == {"torrent", "soulseek"}
    sizes = [len(bm.canonical_json(recipe).encode("utf-8")) for recipe in alts_bytes]
    assert all(size <= bm.MAX_RECIPE_BYTES for size in sizes)
    assert sum(sizes) <= bm.MAX_ALT_SOURCES_BYTES
    assert sum(sizes) > bm.MAX_ALT_SOURCES_BYTES - 33000


def test_best_candidate_soulseek_and_http_sources() -> None:
    stats = bm.new_sources_stats()
    row_soulseek = source_row(
        best_candidate=soulseek_candidate("Best Soulseek Query"),
        candidates=[
            soulseek_candidate("Best Soulseek Query"),
            youtube_candidate("abcdefghijk"),
        ],
        artists=[],
        title="",
    )
    source, alts = bm.map_track_sources(row_soulseek, stats=stats)
    assert source == {
        "type": "soulseek",
        "query": "Best Soulseek Query",
        "quality": "flac",
    }
    assert [recipe["type"] for recipe in alts] == ["youtube"]
    assert stats["source_from_best"] == 1 and stats["source_from_fallback"] == 0

    raw_http = {
        "type": "http",
        "url": "https://user:pass@example.org/music/track.flac?token=secret#frag",
    }
    assert bm.build_http_recipe(raw_http) == {
        "type": "http",
        "url": "https://example.org/music/track.flac",
    }
    assert bm.build_http_recipe({"type": "http", "url": "http://example.org:abc/x"}) is None
    assert bm.build_http_recipe({"type": "http", "url": "ftp://example.org/x"}) is None
    assert bm.build_http_recipe({"type": "youtube", "url": "https://example.org/x"}) is None

    stats_http = bm.new_sources_stats()
    row_http = source_row(
        best_candidate=raw_http,
        candidates=[{"type": "http", "url": "https://example.org/other.flac"}],
    )
    source_http, alts_http = bm.map_track_sources(row_http, stats=stats_http)
    assert source_http == {
        "type": "http",
        "url": "https://example.org/music/track.flac",
    }
    # http-кандидаты в alt_sources не добавляются, soulseek — добавляется.
    assert alts_http == [
        {"type": "soulseek", "query": "Artist Track Title", "quality": "flac"}
    ]
    assert stats_http["source_from_best"] == 1


def test_torrent_found_false_and_youtube_search_only_rejected() -> None:
    assert bm.build_torrent_recipe(torrent_candidate("A" * 40, found=False)) is None
    assert (
        bm.build_torrent_recipe(
            torrent_candidate("A" * 40, found=True, search_only=True)
        )
        is None
    )
    assert (
        bm.build_youtube_recipe(
            youtube_candidate("abcdefghijk", verified=True, found=True, search_only=True)
        )
        is None
    )
    # map: невалидный search_only youtube не становится source, fallback на валидный.
    search_only_yt = youtube_candidate(
        "searchonly1",
        verified=True,
        found=True,
        search_only=True,
    )
    valid_yt = youtube_candidate("validvid001")
    stats = bm.new_sources_stats()
    source, alts = bm.map_track_sources(
        source_row(best_candidate=search_only_yt, candidates=[search_only_yt, valid_yt]),
        stats=stats,
    )
    assert source is not None and source["video_id"] == "validvid001"
    assert stats["source_from_best"] == 0 and stats["source_from_fallback"] == 1
    assert alts == [
        {"type": "soulseek", "query": "Artist Track Title", "quality": "flac"}
    ]
    # map: torrent с found=false не выбирается даже как fallback.
    not_found_torrent = torrent_candidate("C" * 40, found=False)
    stats_t = bm.new_sources_stats()
    source_t, alts_t = bm.map_track_sources(
        source_row(
            best_candidate=not_found_torrent,
            candidates=[not_found_torrent, soulseek_candidate("No Torrent")],
        ),
        stats=stats_t,
    )
    assert source_t is None
    assert alts_t == [{"type": "soulseek", "query": "No Torrent", "quality": "flac"}]
    assert stats_t["source_from_best"] == 0 and stats_t["source_from_fallback"] == 0


def test_strip_forbidden_keys_nested_exact_count() -> None:
    stats = bm.new_sources_stats()
    raw = {
        "Cookie": "c",
        "keep": 1,
        "nested": {
            "token": "t",
            "keep": "v",
            "deep": [
                {"Arl": "a"},
                {"client_secret": "s", "keep2": 2},
            ],
        },
        "list": [
            {"session_id": "sid"},
            {"Authorization": "h"},
            "plain",
            {"keep": None},
        ],
        "myPasswordField": "p",
    }
    cleaned = bm.strip_forbidden_keys(raw, stats)
    # Cookie, token, Arl, client_secret, session_id, Authorization, myPasswordField
    assert stats["forbidden_keys_dropped"] == 7
    assert cleaned == {
        "keep": 1,
        "nested": {
            "keep": "v",
            "deep": [
                {},
                {"keep2": 2},
            ],
        },
        "list": [
            {},
            {},
            "plain",
            {"keep": None},
        ],
    }
    assert_no_forbidden_keys(cleaned)
    # Повторный вызов на уже очищенном объекте ничего не удаляет.
    stats_again = bm.new_sources_stats()
    assert bm.strip_forbidden_keys(cleaned, stats_again) == cleaned
    assert stats_again["forbidden_keys_dropped"] == 0


def test_forbidden_keys_dedup_best_and_candidates_exact_count() -> None:
    candidate = youtube_candidate("abcdefghijk", token="secret-token-value")
    row = source_row(
        best_candidate=candidate,
        candidates=[candidate, dict(candidate)],
    )
    stats = bm.new_sources_stats()
    source, _ = bm.map_track_sources(row, stats=stats)
    assert source is not None and source["type"] == "youtube"
    assert stats["forbidden_keys_dropped"] == 1
    assert "secret-token-value" not in json.dumps(source, ensure_ascii=False)


def test_youtube_recipe_sanitizes_video_id_url_and_query() -> None:
    dirty = youtube_candidate(
        "A_b-C123456",
        url="https://user:pass@youtube.com/watch?v=A_b-C123456&token=secret#frag",
        query="Artist Title ?token=secret&cookie=x",
    )
    recipe = bm.build_youtube_recipe(dirty)
    assert recipe == {
        "type": "youtube",
        "video_id": "A_b-C123456",
        "url": "https://www.youtube.com/watch?v=A_b-C123456",
        "quality": "opus_128",
    }
    dumped = json.dumps(recipe, ensure_ascii=False).lower()
    assert "token" not in dumped and "cookie" not in dumped and "secret" not in dumped

    # Чистый query сохраняется (в т.ч. слова, похожие на секретные подстроки);
    # URL/URL-параметры/секретные присваивания опускаются.
    clean = bm.build_youtube_recipe(youtube_candidate("abcdefghijk", query="Artist - Title"))
    assert clean["query"] == "Artist - Title"
    carl = bm.build_youtube_recipe(
        youtube_candidate("abcdefghijk", query="Carl Session")
    )
    assert carl["query"] == "Carl Session"
    for bad_query in (
        "https://youtube.com/watch?v=x",
        "www.example.org/x",
        "Artist ?token=secret",
        "Artist token=secret",
        "Artist &cookie=x",
        "Artist arl=abc",
        "Artist cookie: x",
        "token=secret&x=1",
    ):
        dropped = bm.build_youtube_recipe(
            youtube_candidate("abcdefghijk", query=bad_query)
        )
        assert "query" not in dropped, bad_query

    # Невалидный video_id отклоняется целиком, даже при валидном verified/found.
    for bad_video_id in ("short", "toolong123456", "abcdefghij$", "abcdefghij/", ""):
        assert (
            bm.build_youtube_recipe(youtube_candidate(bad_video_id)) is None
        ), bad_video_id


def test_source_recipe_over_64kib_is_rejected_with_fallback() -> None:
    big_torrent = torrent_candidate("E" * 40, files=["x" * 70000])
    small_torrent = torrent_candidate("F" * 40, files=["small.mp3"])
    stats = bm.new_sources_stats()
    source, alts = bm.map_track_sources(
        source_row(
            best_candidate=big_torrent,
            candidates=[big_torrent, small_torrent, soulseek_candidate("Over64")],
        ),
        stats=stats,
    )
    assert source is not None and source["infohash"] == "f" * 40
    assert bm.recipe_fits_server_limit(source)
    assert stats["source_from_best"] == 0
    assert stats["source_from_fallback"] == 1
    assert stats["recipes_too_large"] == 1
    assert stats["alt_sources_truncated"] == 0
    assert all(recipe["type"] != "torrent" for recipe in alts)
    assert alts == [{"type": "soulseek", "query": "Over64", "quality": "flac"}]

    # Единственный кандидат больше 64 КиБ -> source=None, в alt его тоже нет.
    stats_only = bm.new_sources_stats()
    source_only, alts_only = bm.map_track_sources(
        source_row(
            best_candidate=big_torrent,
            candidates=[big_torrent, soulseek_candidate("Only Big")],
        ),
        stats=stats_only,
    )
    assert source_only is None
    assert stats_only["recipes_too_large"] == 1
    assert alts_only == [{"type": "soulseek", "query": "Only Big", "quality": "flac"}]


REAL_SOURCES = Path(__file__).resolve().parent.parent.parent / "sources" / "sources.jsonl"


@pytest.mark.skipif(
    not (REAL_CATALOG.is_file() and REAL_SOURCES.is_file()),
    reason="catalog.jsonl или sources/sources.jsonl недоступен",
)
def test_real_sources_manifest_counts_quality_and_safety(tmp_path: Path) -> None:
    catalog = bm.load_catalog(REAL_CATALOG)
    source_rows = bm.load_sources(REAL_SOURCES)
    mapping, mapping_stats = bm.build_track_sources(
        source_rows,
        catalog_by_id={str(row["id"]): row for row in catalog},
    )
    records = bm.build_manifest_records(catalog, track_sources=mapping)
    assert len(records) == 1745
    report = bm.summarize_sources(records, mapping, mapping_stats)
    assert report["input_rows"] == 1745
    assert report["matched_tracks"] == 1745 and report["unmatched_tracks"] == 0
    # Точные счётчики youtube/torrent/http/null намеренно не захардкожены:
    # sources.jsonl развивается (merge lossless-находок). Проверяем устойчивые
    # факты и инварианты: 1745 строк, source только youtube/torrent/http/null,
    # согласованность сумм, отсутствие запрещённых ключей/битых рецептов,
    # сортировку и уникальность alt_sources (ниже по каждой записи).
    assert set(report["source_types"]) <= {"torrent", "youtube", "http"}
    assert sum(report["source_types"].values()) + report["sources_without_source"] == 1745
    assert report["sources_without_source"] >= 0
    assert report["sources_without_any_recipe"] == 0
    assert report["source_from_best"] + report["source_from_fallback"] == 1745 - report["sources_without_source"]
    assert report["alt_sources_tracks"] == 1745
    assert report["alt_sources_total"] >= 1745
    assert set(report["alt_sources_types"]) <= {"soulseek", "torrent", "youtube"}
    assert report["forbidden_keys_dropped"] == 0
    assert report["recipes_too_large"] == 0
    assert report["alt_sources_truncated"] == 0

    allowed_youtube_quality = {"opus_128"}
    allowed_torrent_quality = {"mp3_320", "mp3_vbr0", "mp3_192", "mp3_160", "mp3_128", "flac", "alac"}
    source_torrents = source_youtubes = source_https = 0
    for record in records:
        source = record["source"]
        alts = record["alt_sources"]
        assert isinstance(alts, list) and alts
        assert alts == sorted(alts, key=bm.canonical_json)
        alt_keys = [bm.canonical_json(recipe) for recipe in alts]
        assert len(alt_keys) == len(set(alt_keys))
        assert_no_forbidden_keys(source)
        assert_no_forbidden_keys(alts)
        recipes = ([source] if source is not None else []) + alts
        for recipe in recipes:
            kind = recipe["type"]
            assert kind in {"torrent", "youtube", "http", "soulseek"}
            assert set(recipe) <= set(bm.RECIPE_FIELDS[kind])
            if kind == "http":
                url = recipe.get("url")
                assert isinstance(url, str) and url.startswith(("http://", "https://"))
                assert recipe == {"type": "http", "url": url}
            elif kind == "youtube":
                assert recipe.get("quality") in allowed_youtube_quality
                video_id = recipe.get("video_id")
                assert isinstance(video_id, str) and bm.YOUTUBE_VIDEO_ID_RE.fullmatch(video_id)
                assert recipe.get("url") == f"https://www.youtube.com/watch?v={video_id}"
            elif kind == "torrent":
                assert recipe.get("quality") in allowed_torrent_quality
                infohash = recipe["infohash"]
                assert len(infohash) == 40 and infohash == infohash.lower()
                if "magnet" in recipe:
                    assert recipe["magnet"] == f"magnet:?xt=urn:btih:{infohash}"
                assert recipe.get("files")
            elif kind == "soulseek":
                assert recipe.get("quality") == "flac"
                assert recipe.get("query")
        if source is not None:
            assert all(bm.canonical_json(recipe) != bm.canonical_json(source) for recipe in alts)
            if source["type"] == "torrent":
                source_torrents += 1
            elif source["type"] == "youtube":
                source_youtubes += 1
            elif source["type"] == "http":
                source_https += 1
    assert source_torrents == report["source_types"].get("torrent", 0)
    assert source_youtubes == report["source_types"].get("youtube", 0)
    assert source_https == report["source_types"].get("http", 0)

    ops = bm.build_initial_ops(records)
    assert len(ops) == 1745
    ops_by_id = {op["track_id"]: op["set"]["add"] for op in ops}
    for record in records:
        add = ops_by_id[record["id"]]
        if record["source"] is None:
            assert "source" not in add
        else:
            assert add["source"] == record["source"]
        assert add["alt_sources"] == record["alt_sources"]
        assert_no_forbidden_keys(add.get("source"))
        assert_no_forbidden_keys(add.get("alt_sources"))

    bm.write_outputs(tmp_path, records, ops)
    snapshot_path = tmp_path / "manifest-snapshot.jsonl"
    snapshot = [json.loads(line) for line in snapshot_path.read_text(encoding="utf-8").splitlines()]
    assert len(snapshot) == 1745
    assert [row["id"] for row in snapshot] == sorted(row["id"] for row in snapshot)
    chunks = sorted(tmp_path.glob("initial-ops-*.json"))
    assert chunks
    total_chunk_ops = 0
    for chunk in chunks:
        raw = chunk.read_bytes()
        assert len(raw) <= bm.MAX_BATCH_BYTES
        batch = json.loads(raw.decode("utf-8"))["ops"]
        assert 0 < len(batch) <= bm.MAX_OPS_PER_BATCH
        total_chunk_ops += len(batch)
    assert total_chunk_ops == 1745
    # Число/размеры чанков зависят от опциональных artwork_url/lyrics в каталоге.
    chunk_counts = [len(json.loads(c.read_text(encoding="utf-8"))["ops"]) for c in chunks]
    assert all(0 < count <= 500 for count in chunk_counts)
    assert sum(chunk_counts) == 1745
