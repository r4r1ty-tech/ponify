"""Тесты m3u.py: порядок, относительные пути, deleted/missing, атомарность."""

from __future__ import annotations

import json
import logging
import unicodedata
from pathlib import Path

import pytest

import m3u


def track(
    track_id: str,
    path: str | None,
    *,
    title: str,
    added_at: str,
    contexts: list[str] | None = None,
    top_rank: int | None = None,
    duration_ms: int = 60000,
    artists: list[str] | None = None,
    deleted: bool = False,
) -> dict[str, object]:
    return {
        "id": track_id,
        "isrc": track_id.removeprefix("trk_"),
        "title": title,
        "artists": artists or ["Artist"],
        "album": "Album",
        "path": path,
        "duration_ms": duration_ms,
        "added_at": added_at,
        "contexts": contexts or ["liked"],
        "top_rank": top_rank,
        "deleted": deleted,
        "aliases": [],
    }


def make_fixture(tmp_path: Path) -> tuple[Path, Path]:
    library = tmp_path / "library"
    files = [
        "Artist/Old/01 - Old.flac",
        "Artist/New/02 - Новый.flac",
        "Artist/Mid/03 - Mid.flac",
        "Artist/Top/04 - Top Only.flac",
        "Artist/Deleted/05 - Deleted.flac",
    ]
    for rel in files:
        full = library / rel
        full.parent.mkdir(parents=True, exist_ok=True)
        full.write_bytes(b"fake-audio")

    snapshot = [
        track("trk_OLD", "Artist/Old/01 - Old.flac", title="Old", added_at="2024-01-01T00:00:00Z", duration_ms=61000),
        track(
            "trk_NEW",
            "Artist/New/02 - Новый.flac",
            title="Новый",
            added_at="2026-01-01T00:00:00Z",
            contexts=["liked", "top2026"],
            top_rank=2,
            duration_ms=125500,
            artists=["Artist", "Feat"],
        ),
        track("trk_MID", "Artist/Mid/03 - Mid.flac", title="Mid", added_at="2025-01-01T00:00:00Z", duration_ms=90000),
        track(
            "trk_TOP",
            "Artist/Top/04 - Top Only.flac",
            title="Top Only",
            added_at="1970-01-01T00:00:00Z",
            contexts=["top2026"],
            top_rank=1,
            duration_ms=100000,
        ),
        track(
            "trk_DEL",
            "Artist/Deleted/05 - Deleted.flac",
            title="Deleted",
            added_at="2026-06-01T00:00:00Z",
            deleted=True,
        ),
        track("trk_MISS", "Artist/Miss/06 - Miss.flac", title="Missing", added_at="2026-06-01T00:00:00Z", top_rank=3),
        track(
            "trk_MISSTOP",
            "Artist/Miss/07 - Miss Top.flac",
            title="Missing Top",
            added_at="1970-01-01T00:00:00Z",
            contexts=["top2026"],
            top_rank=4,
        ),
    ]
    snapshot_path = tmp_path / "manifest-snapshot.jsonl"
    snapshot_path.write_text(
        "".join(json.dumps(record, ensure_ascii=False) + "\n" for record in snapshot),
        encoding="utf-8",
    )
    return library, snapshot_path


def read_lines(path: Path) -> list[str]:
    raw = path.read_bytes()
    assert not raw.startswith(b"\xef\xbb\xbf")
    assert b"\r" not in raw
    text = raw.decode("utf-8")
    return text.splitlines()


def test_generate_playlists_order_and_filters(tmp_path: Path) -> None:
    library, snapshot_path = make_fixture(tmp_path)
    code = m3u.main(["--snapshot", str(snapshot_path), "--library", str(library)])
    assert code == 0

    newest = read_lines(library / "liked_newest.m3u8")
    assert newest[0] == "#EXTM3U"
    assert newest[1] == "#EXTINF:126,Artist, Feat - Новый"
    assert newest[2] == "Artist/New/02 - Новый.flac"
    assert newest[3] == "#EXTINF:90,Artist - Mid"
    assert newest[4] == "Artist/Mid/03 - Mid.flac"
    assert newest[5] == "#EXTINF:61,Artist - Old"
    assert newest[6] == "Artist/Old/01 - Old.flac"
    assert len(newest) == 7

    oldest = read_lines(library / "liked_oldest.m3u8")
    assert oldest[2] == "Artist/Old/01 - Old.flac"
    assert oldest[4] == "Artist/Mid/03 - Mid.flac"
    assert oldest[6] == "Artist/New/02 - Новый.flac"
    assert "Deleted.flac" not in "\n".join(oldest)
    assert "Miss.flac" not in "\n".join(oldest)

    top = read_lines(library / "top_2026.m3u8")
    assert top == [
        "#EXTM3U",
        "#EXTINF:100,Artist - Top Only",
        "Artist/Top/04 - Top Only.flac",
        "#EXTINF:126,Artist, Feat - Новый",
        "Artist/New/02 - Новый.flac",
    ]

    for playlist in ("liked_newest.m3u8", "liked_oldest.m3u8", "top_2026.m3u8"):
        lines = read_lines(library / playlist)
        path_lines = [line for line in lines if not line.startswith("#")]
        for line in path_lines:
            assert not line.startswith("/")
            assert "\\" not in line
            assert (library / line).is_file()

    missing_lines = read_lines(library / "missing.m3u8")
    assert missing_lines == [
        "#EXTM3U",
        "#EXTINF:60,Artist - Missing",
        "Artist/Miss/06 - Miss.flac",
        "#EXTINF:60,Artist - Missing Top",
        "Artist/Miss/07 - Miss Top.flac",
    ]

    wanted = json.loads((library / "wanted.json").read_text(encoding="utf-8"))
    assert wanted["version"] == 1
    assert wanted["count"] == 2
    assert [t["id"] for t in wanted["tracks"]] == ["trk_MISS", "trk_MISSTOP"]
    assert wanted["tracks"][0]["path"] == "Artist/Miss/06 - Miss.flac"
    assert wanted["tracks"][0]["contexts"] == ["liked"]
    assert "trk_DEL" not in [t["id"] for t in wanted["tracks"]]

    assert not any(p.name.endswith(".tmp") for p in library.iterdir())


def test_relative_paths_from_custom_out_dir(tmp_path: Path) -> None:
    library, snapshot_path = make_fixture(tmp_path)
    out_dir = tmp_path / "playlists"
    code = m3u.main(
        ["--snapshot", str(snapshot_path), "--library", str(library), "--out-dir", str(out_dir)]
    )
    assert code == 0
    lines = read_lines(out_dir / "liked_newest.m3u8")
    path_lines = [line for line in lines if not line.startswith("#")]
    assert path_lines, "ожидались треки в плейлисте"
    for line in path_lines:
        assert not line.startswith("/")
        assert "\\" not in line
        assert line.startswith("../library/")
        assert (out_dir / line).resolve().is_file()
    missing = read_lines(out_dir / "missing.m3u8")
    assert missing[2] == "../library/Artist/Miss/06 - Miss.flac"


def test_atomic_write_keeps_old_file_on_failure(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    target = tmp_path / "liked_newest.m3u8"
    target.write_text("OLD\n", encoding="utf-8")

    def failing_replace(src: object, dst: object) -> None:
        raise OSError("replace failed")

    monkeypatch.setattr(m3u.os, "replace", failing_replace)
    with pytest.raises(OSError):
        m3u.atomic_write_text(target, "NEW\n")
    assert target.read_text(encoding="utf-8") == "OLD\n"
    assert not any(p.name.endswith(".tmp") for p in tmp_path.iterdir())


def test_atomic_rewrite_replaces_existing(tmp_path: Path) -> None:
    library, snapshot_path = make_fixture(tmp_path)
    (library / "liked_newest.m3u8").write_text("STALE", encoding="utf-8")
    assert m3u.generate_playlists(m3u.load_snapshot(snapshot_path), library, library)["liked_newest"] == 3
    assert (library / "liked_newest.m3u8").read_text(encoding="utf-8").startswith("#EXTM3U\n")
    assert not any(p.name.endswith(".tmp") for p in library.iterdir())


def test_dry_run_writes_nothing(tmp_path: Path) -> None:
    library, snapshot_path = make_fixture(tmp_path)
    out_dir = tmp_path / "dry_out"
    code = m3u.main(
        [
            "--snapshot",
            str(snapshot_path),
            "--library",
            str(library),
            "--out-dir",
            str(out_dir),
            "--dry-run",
        ]
    )
    assert code == 0
    assert not out_dir.exists()


def test_normalize_rel_path_rejects_bad_paths(tmp_path: Path) -> None:
    assert m3u.normalize_rel_path("Artist/Album/01 - Track.flac") == "Artist/Album/01 - Track.flac"
    decomposed = "И\u0306" + "/track.flac"
    assert m3u.normalize_rel_path(decomposed) == unicodedata.normalize("NFC", decomposed)
    for bad in (
        "",
        None,
        "../x.flac",
        "a/../../x",
        "a/./b",
        "a/",
        "/abs/x.flac",
        "a//b.flac",
        "a\\b.flac",
        "..\\x",
        "#track.flac",
        "#",
        "a/\x00b.flac",
        "a/\x1fb.flac",
        "a/\x7fb.flac",
        "a\nb.flac",
        "a" * 256 + ".flac",
    ):
        with pytest.raises(ValueError):
            m3u.normalize_rel_path(bad)
    # Сегмент >255 байт и путь >1024 байт отклоняются.
    with pytest.raises(ValueError):
        m3u.normalize_rel_path("я" * 128 + "/x.flac")  # 256 байт в сегменте
    with pytest.raises(ValueError):
        m3u.normalize_rel_path("/".join(["seg123456"] * 120))


def test_relative_output_path_escapes_leading_hash(tmp_path: Path) -> None:
    target = tmp_path / "#track.flac"
    assert m3u.relative_output_path(target, tmp_path) == "./#track.flac"
    normal = tmp_path / "Artist" / "track.flac"
    assert m3u.relative_output_path(normal, tmp_path) == "Artist/track.flac"


def test_duplicate_added_at_tiebreak_by_id(tmp_path: Path) -> None:
    library = tmp_path / "lib"
    for track_id, rel in (("trk_B", "A/1.flac"), ("trk_A", "A/2.flac")):
        full = library / rel
        full.parent.mkdir(parents=True, exist_ok=True)
        full.write_bytes(b"x")
    snapshot = [
        track("trk_B", "A/1.flac", title="B", added_at="2026-01-01T00:00:00Z"),
        track("trk_A", "A/2.flac", title="A", added_at="2026-01-01T00:00:00Z"),
    ]
    m3u.generate_playlists(snapshot, library, library)
    newest_paths = [l for l in read_lines(library / "liked_newest.m3u8") if not l.startswith("#")]
    assert newest_paths == ["A/2.flac", "A/1.flac"]
    oldest_paths = [l for l in read_lines(library / "liked_oldest.m3u8") if not l.startswith("#")]
    assert oldest_paths == ["A/2.flac", "A/1.flac"]


def test_null_paths_and_deleted_null_do_not_crash(tmp_path: Path) -> None:
    library = tmp_path / "lib"
    ok_file = library / "A" / "ok.flac"
    ok_file.parent.mkdir(parents=True, exist_ok=True)
    ok_file.write_bytes(b"x")
    snapshot = [
        track("trk_DELNULL", None, title="Deleted", added_at="2026-01-01T00:00:00Z", deleted=True),
        track("trk_NOPATH1", None, title="No path 1", added_at="2026-01-01T00:00:00Z"),
        track(
            "trk_NOPATH2",
            None,
            title="No path 2",
            added_at="1970-01-01T00:00:00Z",
            contexts=["top2026"],
            top_rank=1,
        ),
        track("trk_BADCTRL", "A/\x07bad.flac", title="Ctrl", added_at="2026-01-01T00:00:00Z"),
        track("trk_BADHASH", "#bad.flac", title="Hash", added_at="2026-01-01T00:00:00Z"),
        track("trk_BADTRAV", "../outside.flac", title="Trav", added_at="2026-01-01T00:00:00Z"),
        track("trk_OK", "A/ok.flac", title="OK", added_at="2026-01-01T00:00:00Z"),
    ]
    stats = m3u.generate_playlists(snapshot, library, library)
    assert stats["deleted"] == 1
    assert stats["active"] == 6
    assert stats["found_active"] == 1
    assert stats["missing"] == 0
    assert stats["unresolved"] == 5
    assert stats["wanted"] == 5

    newest = [l for l in read_lines(library / "liked_newest.m3u8") if not l.startswith("#")]
    assert newest == ["A/ok.flac"]
    missing_lines = read_lines(library / "missing.m3u8")
    assert missing_lines == ["#EXTM3U"]

    wanted = json.loads((library / "wanted.json").read_text(encoding="utf-8"))
    assert wanted["count"] == 5
    ids = [t["id"] for t in wanted["tracks"]]
    assert "trk_DELNULL" not in ids
    reasons = {t["id"]: t["reason"] for t in wanted["tracks"]}
    assert reasons["trk_NOPATH1"] == "missing_path"
    assert reasons["trk_NOPATH2"] == "missing_path"
    assert reasons["trk_BADCTRL"] == "invalid_path"
    assert reasons["trk_BADHASH"] == "invalid_path"
    assert reasons["trk_BADTRAV"] == "invalid_path"
    for entry in wanted["tracks"]:
        if entry["id"] in {"trk_NOPATH1", "trk_NOPATH2", "trk_BADCTRL"}:
            assert entry["path"] is None


def test_empty_snapshot(tmp_path: Path) -> None:
    library = tmp_path / "lib"
    library.mkdir()
    stats = m3u.generate_playlists([], library, library)
    assert stats["snapshot_total"] == 0
    assert stats["wanted"] == 0
    for name in ("liked_newest.m3u8", "liked_oldest.m3u8", "top_2026.m3u8", "missing.m3u8"):
        assert (library / name).read_text(encoding="utf-8") == "#EXTM3U\n"
    wanted = json.loads((library / "wanted.json").read_text(encoding="utf-8"))
    assert wanted == {"version": 1, "count": 0, "tracks": []}


def test_duplicate_paths_deduplicated(tmp_path: Path) -> None:
    library = tmp_path / "lib"
    existing = library / "A" / "same.flac"
    existing.parent.mkdir(parents=True, exist_ok=True)
    existing.write_bytes(b"x")
    snapshot = [
        track("trk_B", "A/same.flac", title="B", added_at="2026-01-01T00:00:00Z"),
        track("trk_A", "A/same.flac", title="A", added_at="2025-01-01T00:00:00Z"),
        track("trk_M2", "A/miss.flac", title="Miss 2", added_at="2026-01-01T00:00:00Z"),
        track("trk_M1", "A/miss.flac", title="Miss 1", added_at="2025-01-01T00:00:00Z"),
    ]
    m3u.generate_playlists(snapshot, library, library)
    newest = read_lines(library / "liked_newest.m3u8")
    assert newest.count("A/same.flac") == 1
    assert newest.count("#EXTINF:60,Artist - B") == 1
    oldest = read_lines(library / "liked_oldest.m3u8")
    assert oldest.count("A/same.flac") == 1
    missing = read_lines(library / "missing.m3u8")
    assert missing.count("A/miss.flac") == 1
    wanted = json.loads((library / "wanted.json").read_text(encoding="utf-8"))
    assert [t["id"] for t in wanted["tracks"]] == ["trk_M1", "trk_M2"]


def test_scan_library_logs_walk_errors(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    caplog: pytest.LogCaptureFixture,
) -> None:
    caplog.set_level(logging.WARNING, logger="spotik.m3u")

    def fake_walk(root: str, *, followlinks: bool = False, onerror=None):
        assert followlinks is False
        assert onerror is not None
        onerror(PermissionError(13, "Permission denied", str(tmp_path / "locked")))
        return iter(())

    monkeypatch.setattr(m3u.os, "walk", fake_walk)
    assert m3u.scan_library(tmp_path) == {}
    assert "Ошибка обхода библиотеки" in caplog.text


def test_dry_run_with_null_path_does_not_crash(tmp_path: Path) -> None:
    library = tmp_path / "lib"
    library.mkdir()
    snapshot_path = tmp_path / "snap.jsonl"
    snapshot = [
        track("trk_NOPATH", None, title="No path", added_at="2026-01-01T00:00:00Z"),
        track("trk_DEL", None, title="Del", added_at="2026-01-01T00:00:00Z", deleted=True),
        track("trk_MISS", "A/miss.flac", title="Miss", added_at="2026-01-01T00:00:00Z"),
    ]
    snapshot_path.write_text(
        "".join(json.dumps(r, ensure_ascii=False) + "\n" for r in snapshot),
        encoding="utf-8",
    )
    code = m3u.main(
        [
            "--snapshot",
            str(snapshot_path),
            "--library",
            str(library),
            "--dry-run",
            "--stats-json",
        ]
    )
    assert code == 0


def test_nfd_filenames_use_actual_disk_path(tmp_path: Path) -> None:
    library = tmp_path / "lib"
    nfd_dir = unicodedata.normalize("NFD", "Альбом Й")
    nfd_artist = unicodedata.normalize("NFD", "Артист Ё")
    nfd_name = unicodedata.normalize("NFD", "Й - Трек.flac")
    nfc_dir = unicodedata.normalize("NFC", nfd_dir)
    nfc_artist = unicodedata.normalize("NFC", nfd_artist)
    nfc_name = unicodedata.normalize("NFC", nfd_name)
    assert nfd_dir != nfc_dir and nfd_name != nfc_name

    real_file = library / nfd_artist / nfd_dir / nfd_name
    real_file.parent.mkdir(parents=True, exist_ok=True)
    real_file.write_bytes(b"audio")

    snapshot = [
        track(
            "trk_NFD",
            f"{nfc_artist}/{nfc_dir}/{nfc_name}",
            title="Трек",
            added_at="2026-01-01T00:00:00Z",
        )
    ]
    stats = m3u.generate_playlists(snapshot, library, library)
    assert stats["found_active"] == 1
    assert stats["missing"] == 0

    lines = read_lines(library / "liked_newest.m3u8")
    path_line = lines[2]
    expected_real = f"{nfd_artist}/{nfd_dir}/{nfd_name}"
    assert path_line == expected_real
    assert path_line != f"{nfc_artist}/{nfc_dir}/{nfc_name}"
    assert (library / path_line).is_file()

    # Для отдельного --out-dir путь тоже относительный и ведёт на реальный NFD-файл.
    out_dir = tmp_path / "out"
    m3u.generate_playlists(snapshot, library, out_dir)
    custom_lines = read_lines(out_dir / "liked_newest.m3u8")
    custom_path = custom_lines[2]
    assert (out_dir / custom_path).resolve() == real_file.resolve()
    assert custom_path.endswith(expected_real)
