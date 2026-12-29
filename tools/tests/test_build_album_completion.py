"""Тесты tools/build_album_completion.py (v2 album_completion)."""

from __future__ import annotations

import json
import re
from pathlib import Path

import pytest

import build_album_completion as bac

REPO_ROOT = Path(__file__).resolve().parent.parent.parent
REAL_CATALOG = REPO_ROOT / "catalog.jsonl"
REAL_SOURCES = REPO_ROOT / "sources" / "sources.jsonl"
REAL_COVERAGE = REPO_ROOT / "sources" / "coverage.json"
REAL_DEEZER = REPO_ROOT / "sources" / "work" / "deezer_albums_v2.json"
REAL_OUTPUT = REPO_ROOT / "album-completion.jsonl"
ULID_TRACK_RE = re.compile(r"^trk_[0-9A-HJKMNP-TV-Z]{26}$")


def isrc(n: int) -> str:
    return f"USAAA{n:07d}"


def catalog_row(track_id: str, title: str, artists: list[str], album: str, duration_ms: int = 120000) -> dict:
    code = track_id.removeprefix("trk_")
    return {
        "id": track_id,
        "isrc": code,
        "title": title,
        "artists": artists,
        "album": album,
        "release_date": "2024-01-01",
        "duration_ms": duration_ms,
        "label": "Label",
        "spotify_uri": f"spotify:track:{code}",
        "spotify_track_id": code,
        "added_at": "2026-01-01T00:00:00Z",
        "contexts": ["liked"],
        "aliases": [],
        "top_rank": None,
    }


def source_row(
    track_id: str,
    *,
    album: str,
    album_artist: str,
    total_tracks: int,
    catalog_tracks: int,
    album_completion: bool = True,
    single_track_album: bool = False,
    anomaly: bool = False,
    deezer_album_id: int | None = 1,
    missing_tracks: list[dict] | None = None,
) -> dict:
    ad = {
        "flag": album_completion,
        "album": album,
        "album_artist": album_artist,
        "catalog_tracks": catalog_tracks,
        "total_tracks": total_tracks,
        "catalog_share": 1.0,
        "single_track_album": single_track_album,
        "deezer_total_tracks_anomaly": anomaly,
        "album_completion": album_completion,
        "reason": "catalog_share_gt_50pct" if album_completion else "catalog_share_le_50pct",
        "deezer_album_id": deezer_album_id,
        "missing_tracks": missing_tracks or [],
    }
    return {"id": track_id, "album_download": ad}


def coverage_entry(
    album: str,
    album_artist: str,
    *,
    total_tracks: int,
    catalog_tracks: int,
    single_track_album: bool = False,
    missing_tracks: list[dict] | None = None,
) -> dict:
    return {
        "album": album,
        "album_artist": album_artist,
        "catalog_tracks": catalog_tracks,
        "total_tracks": total_tracks,
        "catalog_share": 0.75,
        "single_track_album": single_track_album,
        "files": [],
        "missing_tracks": missing_tracks or [],
        "torrent_releases": [],
    }


def write_fixture(
    tmp_path: Path,
    *,
    catalog: list[dict],
    sources: list[dict],
    coverage_albums: list[dict],
    deezer: dict | None = None,
) -> dict[str, Path]:
    paths = {
        "catalog": tmp_path / "catalog.jsonl",
        "sources": tmp_path / "sources.jsonl",
        "coverage": tmp_path / "coverage.json",
        "deezer": tmp_path / "deezer_albums_v2.json",
        "out": tmp_path / "album-completion.jsonl",
    }
    paths["catalog"].write_text(
        "".join(json.dumps(r, ensure_ascii=False) + "\n" for r in catalog), encoding="utf-8"
    )
    paths["sources"].write_text(
        "".join(json.dumps(r, ensure_ascii=False) + "\n" for r in sources), encoding="utf-8"
    )
    paths["coverage"].write_text(
        json.dumps({"albums": {"over_50pct_list": coverage_albums}}, ensure_ascii=False),
        encoding="utf-8",
    )
    paths["deezer"].write_text(
        json.dumps(deezer if deezer is not None else {}, ensure_ascii=False), encoding="utf-8"
    )
    return paths


def base_cli(paths: dict[str, Path], *extra: str) -> list[str]:
    args = [
        "--catalog",
        str(paths["catalog"]),
        "--sources",
        str(paths["sources"]),
        "--coverage",
        str(paths["coverage"]),
        "--out",
        str(paths["out"]),
    ]
    args += ["--deezer-albums", str(paths["deezer"])]
    return args + list(extra)


def run_main(paths: dict[str, Path], capsys: pytest.CaptureFixture[str], *extra: str) -> tuple[int, str]:
    code = bac.main(base_cli(paths, *extra))
    return code, capsys.readouterr().out


def test_missing_track_id_deterministic_and_format() -> None:
    a = bac.missing_track_id("Artist", "Album", "Title", 120, 0)
    b = bac.missing_track_id("Artist", "Album", "Title", 120, 0)
    assert a == b
    assert len(a) == 30 and ULID_TRACK_RE.match(a)
    assert bac.missing_track_id("Artist", "Album", "Title", 120, 1) != a
    assert bac.missing_track_id("Artist", "Album", "Title", 121, 0) != a
    assert bac.missing_track_id("Artist 2", "Album", "Title", 120, 0) != a
    assert bac.missing_track_id(None, "Album", "Title", 120, 0) != a
    # NFC + lowercase title keys are stable.
    decomposed = "E\u0301tude"
    composed = "\u00c9tude"
    assert bac.missing_track_id("A", "B", decomposed, 10, 0) == bac.missing_track_id("A", "B", composed, 10, 0)
    # Formula matches the documented sha256 input.
    import hashlib

    payload = "\0".join(["spotik-album-missing", "A", "B", "title", "120", "0"])
    expected = "trk_" + bac.crockford_ulid_from_digest(hashlib.sha256(payload.encode()).digest())
    assert bac.missing_track_id("A", "B", "Title", 120, 0) == expected


def test_expected_ids_sorted_unique() -> None:
    ac = bac._make_album_completion("Album", "Artist", ["trk_B", "trk_A", "trk_B"])
    assert ac == {
        "album": "Album",
        "album_artist": "Artist",
        "complete": True,
        "expected_total": 2,
        "expected_track_ids": ["trk_A", "trk_B"],
    }
    assert list(ac.keys()) == ["album", "album_artist", "complete", "expected_total", "expected_track_ids"]


def test_synthetic_album_update_add_enrichment_and_sorting(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    id1, id2 = "trk_" + isrc(1), "trk_" + isrc(2)
    catalog = [
        catalog_row(id1, "Cat One", ["Artist A"], "Album One"),
        catalog_row(id2, "Cat Two", ["Artist A"], "Album One"),
        catalog_row("trk_" + isrc(3), "Single", ["Solo"], "Track Single"),
    ]
    missing = [
        {"position": None, "disk": None, "title": "Miss One", "duration_s": 100},
        {"position": None, "disk": None, "title": "Miss Two", "duration_s": 200},
    ]
    sources = [
        source_row(id1, album="Album One", album_artist="Artist A", total_tracks=4, catalog_tracks=2, missing_tracks=missing, deezer_album_id=10),
        source_row(id2, album="Album One", album_artist="Artist A", total_tracks=4, catalog_tracks=2, missing_tracks=missing, deezer_album_id=10),
        source_row("trk_" + isrc(3), album="Track Single", album_artist="Solo", total_tracks=1, catalog_tracks=1, album_completion=False, single_track_album=True),
    ]
    coverage_albums = [
        coverage_entry("Album One", "Artist A", total_tracks=4, catalog_tracks=2, missing_tracks=missing),
        coverage_entry("Track Single", "Solo", total_tracks=1, catalog_tracks=1, single_track_album=True),
    ]
    deezer = {
        "10": {
            "id": 10,
            "title": "Album One",
            "artist": "Artist A",
            "nb_tracks": 4,
            "tracks": [
                {"id": 111, "title": "Miss One", "duration": 100, "track_position": 3, "disk_number": 1},
                {"id": 222, "title": "Miss Two", "duration": 200, "track_position": 4, "disk_number": 1},
            ],
        }
    }
    paths = write_fixture(
        tmp_path, catalog=catalog, sources=sources, coverage_albums=coverage_albums, deezer=deezer
    )
    code, out = run_main(paths, capsys, "--stats-json")
    assert code == 0
    stats = json.loads(out)
    assert stats["albums_selected"] == 1
    assert stats["singles_excluded"] == 1
    assert stats["anomalies_excluded"] == 0
    assert stats["records"] == 4
    assert stats["updates"] == 2
    assert stats["adds"] == 2
    assert stats["warnings"] == []

    rows = [json.loads(line) for line in paths["out"].read_text(encoding="utf-8").splitlines()]
    assert [r["track_id"] for r in rows] == sorted(r["track_id"] for r in rows)
    by_id = {r["track_id"]: r for r in rows}
    assert {id1, id2} <= set(by_id)
    updates = [r for r in rows if "update" in r["set"]]
    adds = [r for r in rows if "add" in r["set"]]
    assert len(updates) == 2 and len(adds) == 2
    assert {r["track_id"] for r in updates} == {id1, id2}
    assert set(by_id) == {id1, id2} | {r["track_id"] for r in adds}
    assert len(by_id) == 4
    complete = updates[0]["set"]["update"]["album_completion"]
    assert list(complete.keys()) == ["album", "album_artist", "complete", "expected_total", "expected_track_ids"]
    assert complete["album"] == "Album One"
    assert complete["album_artist"] == "Artist A"
    assert complete["complete"] is True
    assert complete["expected_total"] == 4
    assert complete["expected_track_ids"] == sorted(complete["expected_track_ids"])
    assert len(set(complete["expected_track_ids"])) == 4
    for row in updates:
        upd = row["set"]["update"]
        assert set(upd) == {"album_completion", "album_artist"}
        assert upd["album_artist"] == "Artist A"
        assert upd["album_completion"] == complete
        assert "contexts" not in upd and "path" not in upd and "sha256" not in upd

    miss_one = bac.missing_track_id("Artist A", "Album One", "Miss One", 100, 0)
    miss_two = bac.missing_track_id("Artist A", "Album One", "Miss Two", 200, 0)
    assert ULID_TRACK_RE.match(miss_one) and ULID_TRACK_RE.match(miss_two)
    assert {r["track_id"] for r in adds} == {miss_one, miss_two}
    first = by_id[miss_one]["set"]["add"]
    assert first["title"] == "Miss One"
    assert first["artists"] == ["Artist A"]
    assert first["album"] == "Album One"
    assert first["album_artist"] == "Artist A"
    assert first["duration_ms"] == 100000
    assert first["track_no"] == 3
    assert first["disc_no"] == 1
    assert first["contexts"] == ["album_complete"]
    assert first["ids"] == {"deezer_id": "111"}
    assert first["album_completion"] == complete
    assert "source" not in first and "alt_sources" not in first
    assert "isrc" not in first
    assert all(value is not None for value in first.values())
    assert complete["expected_track_ids"] == sorted([id1, id2, miss_one, miss_two])


def test_anomalies_flag_and_strict_and_filters(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    ids = ["trk_" + isrc(10 + i) for i in range(5)]
    catalog = [catalog_row(tid, f"T{i}", ["A"], "Anomaly" if i < 2 else "Mismatch") for i, tid in enumerate(ids)]
    missing = [{"title": "M1", "duration_s": 10}, {"title": "M2", "duration_s": 20}]
    sources = [
        source_row(ids[0], album="Anomaly", album_artist="A", total_tracks=1, catalog_tracks=2, anomaly=True, deezer_album_id=20),
        source_row(ids[1], album="Anomaly", album_artist="A", total_tracks=1, catalog_tracks=2, anomaly=True, deezer_album_id=20),
        source_row(ids[2], album="Mismatch", album_artist="A", total_tracks=3, catalog_tracks=3, missing_tracks=missing, deezer_album_id=21),
        source_row(ids[3], album="Mismatch", album_artist="A", total_tracks=3, catalog_tracks=3, missing_tracks=missing, deezer_album_id=21),
        source_row(ids[4], album="Mismatch", album_artist="A", total_tracks=3, catalog_tracks=3, missing_tracks=missing, deezer_album_id=21),
    ]
    coverage_albums = [
        coverage_entry("Anomaly", "A", total_tracks=1, catalog_tracks=2),
        coverage_entry("Mismatch", "A", total_tracks=3, catalog_tracks=3, missing_tracks=missing),
    ]
    paths = write_fixture(tmp_path, catalog=catalog, sources=sources, coverage_albums=coverage_albums)

    code, out = run_main(paths, capsys, "--stats-json")
    assert code == 0
    stats = json.loads(out)
    assert stats["albums_selected"] == 1
    assert stats["anomalies_excluded"] == 1
    assert stats["updates"] == 3 and stats["adds"] == 2
    assert stats["expected_total_mismatches"] == 1
    assert stats["warnings"][0]["album"] == "Mismatch"
    assert stats["warnings"][0]["expected_total"] == 5
    assert stats["warnings"][0]["deezer_total_tracks"] == 3

    # --strict rejects mismatch and does not write output.
    strict_out = tmp_path / "strict.jsonl"
    strict_paths = {**paths, "out": strict_out}
    assert bac.main(base_cli(strict_paths, "--strict")) == 1
    assert not strict_out.exists()
    assert bac.main(base_cli(strict_paths, "--strict", "--dry-run")) == 1

    # --include-anomalies includes both albums.
    paths_inc = tmp_path / "inc"
    paths_inc.mkdir()
    paths2 = write_fixture(
        paths_inc, catalog=catalog, sources=sources, coverage_albums=coverage_albums
    )
    code, out = run_main(paths2, capsys, "--stats-json", "--include-anomalies")
    assert code == 0
    stats = json.loads(out)
    assert stats["albums_selected"] == 2
    assert stats["anomalies_included"] == 1
    assert stats["updates"] == 5 and stats["adds"] == 2
    rows = [json.loads(line) for line in paths2["out"].read_text(encoding="utf-8").splitlines()]
    anomaly_updates = [
        r for r in rows if "update" in r["set"] and r["set"]["update"]["album_completion"]["album"] == "Anomaly"
    ]
    assert len(anomaly_updates) == 2
    for row in anomaly_updates:
        comp = row["set"]["update"]["album_completion"]
        assert comp["complete"] is True
        assert comp["expected_total"] == 2
        assert comp["expected_track_ids"] == sorted(ids[:2])

    # --album filter and unknown album error.
    code, out = run_main(paths, capsys, "--stats-json", "--dry-run", "--album", "Mismatch")
    assert code == 0
    assert json.loads(out)["albums_selected"] == 1
    code, out = run_main(paths, capsys, "--album", "A|Mismatch", "--dry-run", "--stats-json")
    assert code == 0 and json.loads(out)["albums_selected"] == 1
    code = bac.main(base_cli(paths, "--album", "NoSuchAlbum", "--dry-run"))
    assert code == 1

    # --albums-file (JSON objects and JSONL strings).
    albums_file = tmp_path / "albums.json"
    albums_file.write_text(json.dumps([{"album_artist": "A", "album": "Mismatch"}]), encoding="utf-8")
    code, out = run_main(paths, capsys, "--albums-file", str(albums_file), "--dry-run", "--stats-json")
    assert code == 0 and json.loads(out)["albums_selected"] == 1


def test_album_artist_overrides_null_and_missing_file_recipes_and_isrc(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    id1 = "trk_" + isrc(31)
    album = "Compilation"
    missing = [{"title": "Missing Song", "duration_s": 90}]
    catalog = [catalog_row(id1, "Cat", ["Artist X"], album)]
    sources = [
        source_row(id1, album=album, album_artist="Artist X", total_tracks=2, catalog_tracks=1, missing_tracks=missing, deezer_album_id=7)
    ]
    coverage_albums = [
        coverage_entry(album, "Artist X", total_tracks=2, catalog_tracks=1, missing_tracks=missing)
    ]
    deezer = {
        "7": {
            "id": 7,
            "title": album,
            "artist": "Artist X",
            "nb_tracks": 2,
            "tracks": [{"id": 777, "title": "Missing Song", "duration": 90, "track_position": None, "disk_number": None}],
        }
    }
    paths = write_fixture(
        tmp_path, catalog=catalog, sources=sources, coverage_albums=coverage_albums, deezer=deezer
    )
    overrides = tmp_path / "overrides.json"
    overrides.write_text(
        json.dumps(
            {"overrides": [{"album_artist": "Artist X", "album": album, "canonical_album_artist": "Various Artists"}]}
        ),
        encoding="utf-8",
    )
    missing_file = tmp_path / "missing.json"
    missing_file.write_text(
        json.dumps(
            {
                "tracks": [
                    {
                        "album_artist": "Artist X",
                        "album": album,
                        "title": "Missing Song",
                        "isrc": "  ab12cd34ef56 ",
                        "artists": ["Featured A", "Featured B"],
                        "source": {"type": "http", "url": "https://example.invalid/a.flac"},
                    }
                ]
            }
        ),
        encoding="utf-8",
    )
    code, out = run_main(
        paths,
        capsys,
        "--stats-json",
        "--album-artist-overrides",
        str(overrides),
        "--missing-file",
        str(missing_file),
        "--with-search-recipes",
    )
    assert code == 0
    rows = [json.loads(line) for line in paths["out"].read_text(encoding="utf-8").splitlines()]
    by_id = {r["track_id"]: r for r in rows}
    assert "trk_AB12CD34EF56" in by_id
    add = by_id["trk_AB12CD34EF56"]["set"]["add"]
    assert add["isrc"] == "AB12CD34EF56"
    assert add["title"] == "Missing Song"
    assert add["artists"] == ["Featured A", "Featured B"]
    assert add["album_artist"] == "Various Artists"
    assert add["duration_ms"] == 90000
    assert add["album_completion"]["album_artist"] == "Various Artists"
    assert add["album_completion"]["expected_track_ids"] == sorted([id1, "trk_AB12CD34EF56"])
    assert add["source"] == {"type": "http", "url": "https://example.invalid/a.flac"}
    types = {r["type"] for r in add["alt_sources"]}
    assert types == {"youtube", "soulseek"}
    yt = [r for r in add["alt_sources"] if r["type"] == "youtube"][0]
    sl = [r for r in add["alt_sources"] if r["type"] == "soulseek"][0]
    assert yt == {"type": "youtube", "query": "Various Artists Missing Song", "quality": "opus_128"}
    assert sl == {"type": "soulseek", "query": "Various Artists Missing Song", "quality": "flac"}
    upd = by_id[id1]["set"]["update"]
    assert upd["album_artist"] == "Various Artists"
    assert upd["album_completion"]["album_artist"] == "Various Artists"

    # Override to null: update omits album_artist, album_completion has null,
    # missing defaults to empty artists and no album_artist field.
    out_dir = tmp_path / "nullcase"
    out_dir.mkdir()
    paths_null = write_fixture(
        out_dir, catalog=catalog, sources=sources, coverage_albums=coverage_albums, deezer=deezer
    )
    overrides_null = tmp_path / "overrides_null.json"
    overrides_null.write_text(
        json.dumps([{"album_artist": "Artist X", "album": album, "canonical_album_artist": None}]),
        encoding="utf-8",
    )
    code, out = run_main(
        paths_null, capsys, "--stats-json", "--album-artist-overrides", str(overrides_null)
    )
    assert code == 0
    rows = [json.loads(line) for line in paths_null["out"].read_text(encoding="utf-8").splitlines()]
    updates = [r for r in rows if "update" in r["set"]]
    adds = [r for r in rows if "add" in r["set"]]
    assert updates[0]["set"]["update"] == {
        "album_completion": updates[0]["set"]["update"]["album_completion"]
    }
    assert "album_artist" not in updates[0]["set"]["update"]
    comp = updates[0]["set"]["update"]["album_completion"]
    assert "album_artist" in comp and comp["album_artist"] is None
    assert adds[0]["set"]["add"]["artists"] == []
    assert "album_artist" not in adds[0]["set"]["add"]
    assert adds[0]["set"]["add"]["album_completion"]["album_artist"] is None
    assert "alt_sources" not in adds[0]["set"]["add"]

    # Secret key in missing-file recipe is rejected with code 1.
    bad_missing = tmp_path / "bad_missing.json"
    bad_missing.write_text(
        json.dumps(
            {
                "tracks": [
                    {
                        "album_artist": "Artist X",
                        "album": album,
                        "title": "Missing Song",
                        "source": {"type": "http", "cookie": "secret"},
                    }
                ]
            }
        ),
        encoding="utf-8",
    )
    code = bac.main(base_cli(paths_null, "--missing-file", str(bad_missing), "--dry-run"))
    assert code == 1


def test_duplicate_title_occurrence_index_gives_distinct_ulids(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    id1 = "trk_" + isrc(41)
    missing = [
        {"title": "Same", "duration_s": 50},
        {"title": "Same", "duration_s": 50},
    ]
    catalog = [catalog_row(id1, "Cat", ["A"], "Dup")]
    sources = [
        source_row(id1, album="Dup", album_artist="A", total_tracks=3, catalog_tracks=1, missing_tracks=missing, deezer_album_id=None)
    ]
    coverage_albums = [
        coverage_entry("Dup", "A", total_tracks=3, catalog_tracks=1, missing_tracks=missing)
    ]
    paths = write_fixture(tmp_path, catalog=catalog, sources=sources, coverage_albums=coverage_albums)
    code, out = run_main(paths, capsys, "--stats-json")
    assert code == 0
    rows = [json.loads(line) for line in paths["out"].read_text(encoding="utf-8").splitlines()]
    adds = [r for r in rows if "add" in r["set"]]
    assert len(adds) == 2
    assert {r["track_id"] for r in adds} == {
        bac.missing_track_id("A", "Dup", "Same", 50, 0),
        bac.missing_track_id("A", "Dup", "Same", 50, 1),
    }


def test_dry_run_does_not_write_and_error_codes(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    id1 = "trk_" + isrc(51)
    catalog = [catalog_row(id1, "Cat", ["A"], "Album")]
    sources = [source_row(id1, album="Album", album_artist="A", total_tracks=1, catalog_tracks=1)]
    coverage_albums = [coverage_entry("Album", "A", total_tracks=1, catalog_tracks=1)]
    paths = write_fixture(tmp_path, catalog=catalog, sources=sources, coverage_albums=coverage_albums)
    code, out = run_main(paths, capsys, "--dry-run", "--stats-json")
    assert code == 0
    assert json.loads(out)["dry_run"] is True
    assert not paths["out"].exists()

    # Missing required input file -> code 2.
    missing_args = base_cli(paths)[:]
    idx = missing_args.index("--catalog")
    missing_args[idx + 1] = str(tmp_path / "nope.jsonl")
    assert bac.main(missing_args) == 2

    # Broken coverage JSON -> code 1.
    paths["coverage"].write_text("{broken", encoding="utf-8")
    assert bac.main(base_cli(paths, "--dry-run")) == 1


@pytest.mark.skipif(
    not (REAL_CATALOG.is_file() and REAL_SOURCES.is_file() and REAL_COVERAGE.is_file()),
    reason="реальные данные недоступны",
)
def test_real_data_stats_and_output(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    out_path = tmp_path / "album-completion.jsonl"
    args = [
        "--out",
        str(out_path),
        "--stats-json",
    ]
    if not REAL_DEEZER.is_file():
        # Default optional deezer file missing is fine (no enrichment).
        pass
    code = bac.main(args)
    assert code == 0
    stats = json.loads(capsys.readouterr().out)
    assert stats["albums_selected"] == 42
    assert stats["singles_excluded"] == 444
    assert stats["anomalies_excluded"] == 8
    assert stats["records"] == 416
    assert stats["updates"] == 292
    assert stats["adds"] == 124
    assert stats["expected_total_mismatches"] == 2
    rows = [json.loads(line) for line in out_path.read_text(encoding="utf-8").splitlines()]
    assert len(rows) == 416
    assert all(set(r["set"]) in ({"add"}, {"update"}) for r in rows)
    assert [r["track_id"] for r in rows] == sorted(r["track_id"] for r in rows)
    assert all(ULID_TRACK_RE.match(r["track_id"]) for r in rows if "add" in r["set"])
    if REAL_OUTPUT.is_file():
        assert out_path.read_bytes() == REAL_OUTPUT.read_bytes()

    # --include-anomalies: 50 albums, 316 updates, 124 adds.
    code = bac.main(
        [
            "--out",
            str(tmp_path / "with_anomalies.jsonl"),
            "--include-anomalies",
            "--stats-json",
        ]
    )
    assert code == 0
    stats2 = json.loads(capsys.readouterr().out)
    assert stats2["albums_selected"] == 50
    assert stats2["anomalies_included"] == 8
    assert stats2["updates"] == 316
    assert stats2["adds"] == 124
    assert stats2["records"] == 440

    # --strict fails on the two real expected_total mismatches.
    code = bac.main(["--out", str(tmp_path / "strict.jsonl"), "--strict", "--dry-run"])
    assert code == 1
    assert not (tmp_path / "strict.jsonl").exists()
