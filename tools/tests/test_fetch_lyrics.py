"""Тесты fetch_lyrics.py на локальном мок-сервере LRCLIB/lyrics.ovh."""

from __future__ import annotations

import json
import subprocess
import sys
import threading
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Callable

import pytest

import fetch_lyrics as fl

SCRIPT_PATH = Path(__file__).resolve().parent.parent / "fetch_lyrics.py"


class MockState:
    """Состояние мок-сервера: responder(path, query) -> (status, payload)."""

    def __init__(self) -> None:
        self.requests: list[str] = []
        self.responder: Callable[[str, dict[str, list[str]]], tuple[int, Any]] = (
            lambda path, query: (404, {"error": "not found"})
        )


def make_handler(state: MockState) -> type[BaseHTTPRequestHandler]:
    class Handler(BaseHTTPRequestHandler):
        def do_GET(self) -> None:  # noqa: N802 - имя метода из stdlib
            split = urllib.parse.urlsplit(self.path)
            query = urllib.parse.parse_qs(split.query)
            state.requests.append(self.path)
            status, payload = state.responder(split.path, query)
            body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, format: str, *args: Any) -> None:  # noqa: A002
            return

    return Handler


@pytest.fixture()
def mock_server():
    state = MockState()
    server = ThreadingHTTPServer(("127.0.0.1", 0), make_handler(state))
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    host, port = server.server_address
    base = f"http://{host}:{port}"
    try:
        yield state, base
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)


def make_track(
    track_id: str,
    title: str,
    artists: list[str],
    *,
    album: str = "Album",
    duration_ms: int = 200000,
    isrc: str | None = None,
) -> dict[str, Any]:
    return {
        "id": track_id,
        "isrc": isrc or track_id.removeprefix("trk_"),
        "title": title,
        "artists": artists,
        "album": album,
        "release_date": "2020-01-01",
        "duration_ms": duration_ms,
        "label": "Label",
        "spotify_uri": f"spotify:track:{track_id}",
        "spotify_track_id": track_id,
        "added_at": "2026-01-01T00:00:00Z",
        "contexts": ["liked"],
        "aliases": [],
        "top_rank": None,
    }


def write_catalog(path: Path, tracks: list[dict[str, Any]]) -> None:
    path.write_text(
        "".join(json.dumps(track, ensure_ascii=False) + "\n" for track in tracks),
        encoding="utf-8",
    )


def read_jsonl(path: Path) -> list[dict[str, Any]]:
    if not path.exists():
        return []
    return [json.loads(line) for line in path.read_text(encoding="utf-8").splitlines() if line]


def lrclib_item(
    item_id: int,
    *,
    track_name: str,
    artist_name: str,
    duration: float,
    album_name: str = "Album",
    plain: str | None = "line one\nline two",
    synced: str | None = None,
    instrumental: bool = False,
) -> dict[str, Any]:
    return {
        "id": item_id,
        "trackName": track_name,
        "artistName": artist_name,
        "albumName": album_name,
        "duration": duration,
        "instrumental": instrumental,
        "plainLyrics": plain,
        "syncedLyrics": synced,
    }


def base_args(catalog: Path, out: Path, cache: Path, base: str) -> list[str]:
    return [
        "--catalog",
        str(catalog),
        "--out",
        str(out),
        "--cache",
        str(cache),
        "--lrclib-base",
        base,
        "--lyricsovh-base",
        base,
        "--sleep",
        "0",
        "--retry-backoff",
        "0",
        "--timeout",
        "5",
    ]


# --- Нормализация и выбор кандидата -------------------------------------------------


def test_normalize_title_strips_noise_suffixes() -> None:
    assert fl.normalize_title("Song (Remastered 2011)") == "song"
    assert fl.normalize_title("Song - feat. Guest") == "song"
    assert fl.normalize_title("Песня  (Live)") == "песня live"
    assert fl.normalize_title("Ёлка — Тест") == "елка тест"


def test_select_best_prefers_duration_and_plain_lyrics() -> None:
    track = make_track("trk_1", "Song", ["Artist"], album="Right Album", duration_ms=200000)
    candidates = [
        lrclib_item(
            1,
            track_name="Song",
            artist_name="Artist",
            duration=230.0,
            album_name="Right Album",
            plain="wrong duration",
        ),
        lrclib_item(
            2,
            track_name="Song",
            artist_name="Artist",
            duration=200.4,
            album_name="Other Album",
            plain="closest duration",
        ),
        lrclib_item(
            3,
            track_name="Song",
            artist_name="Artist",
            duration=200.1,
            album_name="Right Album",
            plain="same duration plain",
        ),
        lrclib_item(
            4,
            track_name="Song",
            artist_name="Artist",
            duration=200.2,
            album_name="Right Album",
            plain=None,
            synced="[00:01.00] synced only",
        ),
    ]
    best = fl.select_best_candidate(track, candidates)
    assert best is not None
    assert best.candidate["id"] == 3
    assert best.confidence == "high"
    assert best.album_match is True
    assert best.has_plain is True


def test_select_best_rejects_wrong_artist_and_title() -> None:
    track = make_track("trk_1", "Song", ["Artist"], duration_ms=200000)
    candidates = [
        lrclib_item(1, track_name="Song", artist_name="Other", duration=200.0),
        lrclib_item(2, track_name="Different", artist_name="Artist", duration=200.0),
        lrclib_item(3, track_name="Song", artist_name="Artist", duration=260.0),
    ]
    assert fl.select_best_candidate(track, candidates) is None


def test_artist_matching_handles_multiple_artists() -> None:
    matched, exact = fl.artists_match("Artist B, Artist A", ["Artist A"])
    assert matched is True
    assert exact is True
    matched, exact = fl.artists_match("Artist A feat. Guest", ["Artist A"])
    assert matched is True
    assert exact is True
    matched, _ = fl.artists_match("Completely Different", ["Artist A"])
    assert matched is False


def test_plain_from_synced_strips_timestamps() -> None:
    synced = "[00:01.00] Hello\n[00:02.50] World\n\n[00:03.00] Again"
    assert fl.plain_from_synced(synced) == "Hello\nWorld\nAgain"


# --- Интеграционные сценарии через CLI + мок-сервер --------------------------------


def test_fetch_full_flow_matching_fallback_instrumental_miss(
    mock_server, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    state, base = mock_server
    tracks = [
        make_track("trk_A", "Song (Remastered)", ["Artist"], album="Alb", duration_ms=200000),
        make_track("trk_B", "Fallback Song", ["Singer"], album="Alb2", duration_ms=150000),
        make_track("trk_C", "Quiet Track", ["Ambient"], album="Alb3", duration_ms=120000),
        make_track("trk_D", "Unknown", ["Nobody"], album="Alb4", duration_ms=180000),
    ]
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(catalog, tracks)
    out = tmp_path / "lyrics.jsonl"
    cache = tmp_path / "cache.json"

    def responder(path: str, query: dict[str, list[str]]) -> tuple[int, Any]:
        if path == "/api/search":
            name = query.get("track_name", [""])[0]
            artist = query.get("artist_name", [""])[0]
            if name == "Song (Remastered)" and artist == "Artist":
                return 200, [
                    lrclib_item(
                        10,
                        track_name="Song",
                        artist_name="Artist",
                        duration=200.0,
                        album_name="Alb",
                        plain="Lyrics A",
                        synced="[00:01.00] Lyrics A",
                    ),
                    lrclib_item(
                        11,
                        track_name="Song",
                        artist_name="Artist",
                        duration=230.0,
                        album_name="Alb",
                        plain="Wrong duration",
                    ),
                ]
            if name == "Quiet Track":
                return 200, [
                    lrclib_item(
                        12,
                        track_name="Quiet Track",
                        artist_name="Ambient",
                        duration=120.0,
                        plain=None,
                        synced=None,
                        instrumental=True,
                    )
                ]
            return 200, []
        if path == "/api/get":
            return 404, {"error": "not found"}
        if path == "/v1/Singer/Fallback%20Song":
            return 200, {"lyrics": "  fallback line 1  \r\nfallback line 2  \r\n\r\n"}
        return 404, {"error": "No lyrics found"}

    state.responder = responder
    code = fl.main(base_args(catalog, out, cache, base) + ["--stats-json"])
    captured = capsys.readouterr()
    assert code == 0
    stats = json.loads(captured.out)
    assert stats["total"] == 4
    assert stats["found"] == 2
    assert stats["by_source"] == {"lrclib": 1, "lyricsovh": 1}
    assert stats["high"] == 1
    assert stats["missing"] == 1
    assert stats["instrumental_missing"] == 1
    assert stats["errors"] == 0

    records = {record["id"]: record for record in read_jsonl(out)}
    assert set(records) == {"trk_A", "trk_B"}
    rec_a = records["trk_A"]
    assert rec_a["source"] == "lrclib"
    assert rec_a["source_id"] == 10
    assert rec_a["lyrics"] == "Lyrics A"
    assert rec_a["synced_lyrics"] == "[00:01.00] Lyrics A"
    assert rec_a["confidence"] == "high"
    assert rec_a["matched_duration_s"] == 200.0
    assert rec_a["isrc"] == "A"
    assert rec_a["artists"] == ["Artist"]

    rec_b = records["trk_B"]
    assert rec_b["source"] == "lyricsovh"
    assert rec_b["source_id"] is None
    assert rec_b["lyrics"] == "fallback line 1\nfallback line 2"
    assert rec_b["synced_lyrics"] is None
    assert rec_b["confidence"] == "low"
    assert rec_b["source_url"].endswith("/v1/Singer/Fallback%20Song")

    cache_data = json.loads(cache.read_text(encoding="utf-8"))
    assert cache_data["tracks"]["trk_C"] == {"status": "instrumental"}
    assert cache_data["tracks"]["trk_D"] == {"status": "miss"}


def test_lrclib_get_fallback_when_search_empty(
    mock_server, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    state, base = mock_server
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(
        catalog,
        [make_track("trk_G", "Get Song", ["Get Artist"], album="Get Alb", duration_ms=210500)],
    )
    out = tmp_path / "lyrics.jsonl"
    cache = tmp_path / "cache.json"

    def responder(path: str, query: dict[str, list[str]]) -> tuple[int, Any]:
        if path == "/api/search":
            return 200, []
        if path == "/api/get":
            assert query["artist_name"] == ["Get Artist"]
            assert query["track_name"] == ["Get Song"]
            assert query["album_name"] == ["Get Alb"]
            assert query["duration"] == ["210"]
            return 200, lrclib_item(
                77,
                track_name="Get Song",
                artist_name="Get Artist",
                duration=210.0,
                album_name="Get Alb",
                plain="From get endpoint",
            )
        return 404, {"error": "No lyrics found"}

    state.responder = responder
    assert fl.main(base_args(catalog, out, cache, base) + ["--json"]) == 0
    stats = json.loads(capsys.readouterr().out)
    assert stats["found"] == 1
    records = read_jsonl(out)
    assert records[0]["source_id"] == 77
    assert records[0]["lyrics"] == "From get endpoint"


def test_synced_only_candidate_derives_plain_and_lowers_confidence(
    mock_server, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    state, base = mock_server
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(catalog, [make_track("trk_S", "Sync Song", ["Sync Artist"], duration_ms=180000)])
    out = tmp_path / "lyrics.jsonl"
    cache = tmp_path / "cache.json"

    def responder(path: str, query: dict[str, list[str]]) -> tuple[int, Any]:
        if path == "/api/search":
            return 200, [
                lrclib_item(
                    5,
                    track_name="Sync Song",
                    artist_name="Sync Artist",
                    duration=180.0,
                    plain=None,
                    synced="[00:01.00] Line A\n[00:02.00] Line B",
                )
            ]
        return 404, {"error": "No lyrics found"}

    state.responder = responder
    assert fl.main(base_args(catalog, out, cache, base)) == 0
    record = read_jsonl(out)[0]
    assert record["lyrics"] == "Line A\nLine B"
    assert record["synced_lyrics"] == "[00:01.00] Line A\n[00:02.00] Line B"
    assert record["confidence"] == "medium"
    assert "plain_derived_from_synced" in record["match_notes"]


def test_retry_on_429_and_5xx(
    mock_server, tmp_path: Path, capsys: pytest.CaptureFixture[str], caplog: pytest.LogCaptureFixture
) -> None:
    state, base = mock_server
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(catalog, [make_track("trk_R", "Retry Song", ["Retry Artist"], duration_ms=100000)])
    out = tmp_path / "lyrics.jsonl"
    cache = tmp_path / "cache.json"
    attempts = {"search": 0}

    def responder(path: str, query: dict[str, list[str]]) -> tuple[int, Any]:
        if path == "/api/search":
            attempts["search"] += 1
            if attempts["search"] == 1:
                return 429, {"error": "rate limit"}
            if attempts["search"] == 2:
                return 503, {"error": "unavailable"}
            return 200, [
                lrclib_item(
                    1,
                    track_name="Retry Song",
                    artist_name="Retry Artist",
                    duration=100.0,
                    plain="After retry",
                )
            ]
        return 404, {"error": "No lyrics found"}

    state.responder = responder
    with caplog.at_level("WARNING", logger="ponify.fetch_lyrics"):
        assert fl.main(base_args(catalog, out, cache, base)) == 0
    capsys.readouterr()
    assert attempts["search"] == 3
    records = read_jsonl(out)
    assert len(records) == 1
    assert records[0]["lyrics"] == "After retry"
    assert "HTTP 429" in caplog.text
    assert "HTTP 503" in caplog.text


def test_exhausted_retries_count_as_error_and_not_cached(
    mock_server, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    state, base = mock_server
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(catalog, [make_track("trk_E", "Err Song", ["Err Artist"], duration_ms=100000)])
    out = tmp_path / "lyrics.jsonl"
    cache = tmp_path / "cache.json"
    state.responder = lambda path, query: (500, {"error": "boom"})

    assert fl.main(base_args(catalog, out, cache, base) + ["--json"]) == 0
    stats = json.loads(capsys.readouterr().out)
    assert stats["errors"] == 1
    assert stats["found"] == 0
    cache_data = json.loads(cache.read_text(encoding="utf-8"))
    assert "trk_E" not in cache_data["tracks"]
    assert read_jsonl(out) == []


def test_cache_resume_skips_network(
    mock_server, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    state, base = mock_server
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(
        catalog,
        [
            make_track("trk_1", "First", ["Art"], duration_ms=100000),
            make_track("trk_2", "Second", ["Art"], duration_ms=110000),
        ],
    )
    out = tmp_path / "lyrics.jsonl"
    cache = tmp_path / "cache.json"

    def responder(path: str, query: dict[str, list[str]]) -> tuple[int, Any]:
        if path == "/api/search":
            name = query.get("track_name", [""])[0]
            if name == "First":
                return 200, [
                    lrclib_item(1, track_name="First", artist_name="Art", duration=100.0, plain="One")
                ]
            return 200, []
        return 404, {"error": "No lyrics found"}

    state.responder = responder
    assert fl.main(base_args(catalog, out, cache, base)) == 0
    first_requests = len(state.requests)
    assert first_requests > 0
    first_records = read_jsonl(out)
    assert len(first_records) == 1

    capsys.readouterr()
    assert fl.main(base_args(catalog, out, cache, base) + ["--json"]) == 0
    stats = json.loads(capsys.readouterr().out)
    assert len(state.requests) == first_requests
    assert stats["cached"] == 2
    assert stats["fetched"] == 0
    assert stats["found"] == 1
    assert stats["missing"] == 1
    assert read_jsonl(out) == first_records


def test_dry_run_no_network_no_writes(
    mock_server, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    state, base = mock_server
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(catalog, [make_track("trk_1", "First", ["Art"], duration_ms=100000)])
    out = tmp_path / "lyrics.jsonl"
    cache = tmp_path / "cache.json"
    cache.write_text(
        json.dumps(
            {
                "version": 1,
                "tracks": {
                    "trk_1": {
                        "status": "found",
                        "record": {"id": "trk_1", "lyrics": "cached", "source": "lrclib"},
                    }
                },
            }
        ),
        encoding="utf-8",
    )
    original_cache = cache.read_text(encoding="utf-8")

    assert fl.main(base_args(catalog, out, cache, base) + ["--dry-run", "--json"]) == 0
    stats = json.loads(capsys.readouterr().out)
    assert stats["dry_run"] is True
    assert stats["total"] == 1
    assert stats["found"] == 1
    assert stats["pending"] == 0
    assert state.requests == []
    assert not out.exists()
    assert cache.read_text(encoding="utf-8") == original_cache


def test_limit_and_only_filters(
    mock_server, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    state, base = mock_server
    tracks = [
        make_track("trk_1", "One", ["Art"], duration_ms=100000),
        make_track("trk_2", "Two", ["Art"], duration_ms=100000),
        make_track("trk_3", "Three", ["Art"], duration_ms=100000),
    ]
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(catalog, tracks)

    def responder(path: str, query: dict[str, list[str]]) -> tuple[int, Any]:
        if path == "/api/search":
            name = query.get("track_name", [""])[0]
            return 200, [
                lrclib_item(1, track_name=name, artist_name="Art", duration=100.0, plain=f"L {name}")
            ]
        return 404, {"error": "No lyrics found"}

    state.responder = responder

    out1 = tmp_path / "lyrics1.jsonl"
    cache1 = tmp_path / "cache1.json"
    assert fl.main(base_args(catalog, out1, cache1, base) + ["--limit", "2", "--json"]) == 0
    stats = json.loads(capsys.readouterr().out)
    assert stats["total"] == 2
    assert [record["id"] for record in read_jsonl(out1)] == ["trk_1", "trk_2"]

    out2 = tmp_path / "lyrics2.jsonl"
    cache2 = tmp_path / "cache2.json"
    assert fl.main(base_args(catalog, out2, cache2, base) + ["--only", "trk_2", "--json"]) == 0
    stats = json.loads(capsys.readouterr().out)
    assert stats["total"] == 1
    records = read_jsonl(out2)
    assert [record["id"] for record in records] == ["trk_2"]
    assert records[0]["lyrics"] == "L Two"

    out3 = tmp_path / "lyrics3.jsonl"
    cache3 = tmp_path / "cache3.json"
    assert (
        fl.main(
            base_args(catalog, out3, cache3, base)
            + ["--only", "trk_1", "--only", "trk_3", "--workers", "2", "--json"]
        )
        == 0
    )
    stats = json.loads(capsys.readouterr().out)
    assert stats["total"] == 2
    assert [record["id"] for record in read_jsonl(out3)] == ["trk_1", "trk_3"]


def test_stats_json_written_to_file(
    mock_server, tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    state, base = mock_server
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(catalog, [make_track("trk_1", "One", ["Art"], duration_ms=100000)])
    out = tmp_path / "lyrics.jsonl"
    cache = tmp_path / "cache.json"
    stats_path = tmp_path / "stats.json"
    state.responder = lambda path, query: (404, {"error": "not found"})

    assert (
        fl.main(base_args(catalog, out, cache, base) + ["--stats-json", str(stats_path)]) == 0
    )
    stats = json.loads(stats_path.read_text(encoding="utf-8"))
    assert stats["total"] == 1
    assert stats["missing"] == 1
    for key in (
        "total",
        "found",
        "by_source",
        "confidence",
        "high",
        "medium",
        "low",
        "missing",
        "instrumental_missing",
        "errors",
    ):
        assert key in stats


def test_no_lyrics_in_logs(
    mock_server, tmp_path: Path
) -> None:
    state, base = mock_server
    secret_marker = "SECRET_LYRIC_MARKER_XYZ_123"
    catalog = tmp_path / "catalog.jsonl"
    write_catalog(catalog, [make_track("trk_1", "One", ["Art"], duration_ms=100000)])
    out = tmp_path / "lyrics.jsonl"
    cache = tmp_path / "cache.json"

    def responder(path: str, query: dict[str, list[str]]) -> tuple[int, Any]:
        if path == "/api/search":
            return 200, [
                lrclib_item(
                    1,
                    track_name="One",
                    artist_name="Art",
                    duration=100.0,
                    plain=secret_marker,
                )
            ]
        return 404, {"error": "No lyrics found"}

    state.responder = responder
    args = [sys.executable, str(SCRIPT_PATH)] + base_args(catalog, out, cache, base) + ["-v", "--json"]
    completed = subprocess.run(args, capture_output=True, text=True, timeout=30)
    assert completed.returncode == 0, completed.stderr
    assert secret_marker not in completed.stdout
    assert secret_marker not in completed.stderr
    assert secret_marker in out.read_text(encoding="utf-8")


# --- --apply -------------------------------------------------------------------------


def test_apply_updates_catalog_preserves_fields_order_and_is_atomic(tmp_path: Path) -> None:
    catalog = tmp_path / "catalog.jsonl"
    original_lines = [
        json.dumps(make_track("trk_1", "One", ["Art"]), ensure_ascii=False),
        json.dumps(make_track("trk_2", "Two", ["Art"]), ensure_ascii=False),
        json.dumps(make_track("trk_3", "Three", ["Art"]), ensure_ascii=False),
    ]
    catalog.write_text("\n".join(original_lines) + "\n", encoding="utf-8")
    lyrics = tmp_path / "lyrics.jsonl"
    lyrics.write_text(
        json.dumps({"id": "trk_2", "lyrics": "new lyrics"}, ensure_ascii=False)
        + "\n"
        + json.dumps({"id": "trk_3", "lyrics": "third lyrics"}, ensure_ascii=False)
        + "\n",
        encoding="utf-8",
    )

    stats = fl.apply_lyrics_to_catalog(catalog, lyrics)
    assert stats == {
        "updated": 2,
        "updated_lyrics": 2,
        "updated_synced": 0,
        "unchanged": 1,
        "lyrics_total": 2,
        "synced_total": 0,
    }

    new_lines = catalog.read_text(encoding="utf-8").splitlines()
    assert len(new_lines) == 3
    assert [json.loads(line)["id"] for line in new_lines] == ["trk_1", "trk_2", "trk_3"]
    # Строка без обновления осталась байт-в-байт
    assert new_lines[0] == original_lines[0]
    item2 = json.loads(new_lines[1])
    item3 = json.loads(new_lines[2])
    assert item2["lyrics"] == "new lyrics"
    assert item3["lyrics"] == "third lyrics"
    # Остальные поля сохранены
    original2 = json.loads(original_lines[1])
    for key, value in original2.items():
        assert item2[key] == value
    assert list(item2.keys())[: len(original2)] == list(original2.keys())
    # Временных файлов не осталось
    assert list(tmp_path.glob("*.tmp*")) == []
    assert list(tmp_path.glob(".*.tmp*")) == []


def test_apply_via_cli_and_failed_replace_keeps_original(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    catalog = tmp_path / "catalog.jsonl"
    catalog.write_text(
        json.dumps(make_track("trk_1", "One", ["Art"]), ensure_ascii=False) + "\n",
        encoding="utf-8",
    )
    original = catalog.read_text(encoding="utf-8")
    lyrics = tmp_path / "lyrics.jsonl"
    lyrics.write_text(
        json.dumps({"id": "trk_1", "lyrics": "applied"}, ensure_ascii=False) + "\n",
        encoding="utf-8",
    )

    # Сначала проверяем атомарность: при сбое os.replace каталог не меняется.
    def failing_replace(src: Any, dst: Any) -> None:
        raise OSError("replace failed")

    monkeypatch.setattr(fl.os, "replace", failing_replace)
    with pytest.raises(OSError):
        fl.apply_lyrics_to_catalog(catalog, lyrics)
    assert catalog.read_text(encoding="utf-8") == original
    assert list(tmp_path.glob(".*.tmp*")) == []

    monkeypatch.undo()
    assert (
        fl.main(
            [
                "--apply",
                "--catalog",
                str(catalog),
                "--out",
                str(lyrics),
                "--json",
            ]
        )
        == 0
    )
    stats = json.loads(capsys.readouterr().out)
    assert stats["updated"] == 1
    item = json.loads(catalog.read_text(encoding="utf-8").strip())
    assert item["lyrics"] == "applied"
    assert item["title"] == "One"


def test_apply_writes_synced_lyrics_preserves_artwork_and_is_idempotent(tmp_path: Path) -> None:
    catalog = tmp_path / "catalog.jsonl"
    t1 = make_track("trk_1", "One", ["Art"])
    t1["artwork_url"] = "https://cdn-images.dzcdn.net/x/500x500.jpg"
    t2 = make_track("trk_2", "Two", ["Art"])
    t2["artwork_url"] = "https://cdn-images.dzcdn.net/y/500x500.jpg"
    t2["lyrics"] = "old plain"
    t3 = make_track("trk_3", "Three", ["Art"])
    original_lines = [json.dumps(t, ensure_ascii=False) for t in (t1, t2, t3)]
    catalog.write_text("\n".join(original_lines) + "\n", encoding="utf-8")

    lyrics = tmp_path / "lyrics.jsonl"
    lyrics.write_text(
        json.dumps(
            {
                "id": "trk_1",
                "lyrics": "plain one",
                "synced_lyrics": "[00:01.00] plain one\n[00:02.50] second",
            },
            ensure_ascii=False,
        )
        + "\n"
        + json.dumps(
            {"id": "trk_2", "lyrics": "plain two", "synced_lyrics": None},
            ensure_ascii=False,
        )
        + "\n"
        + json.dumps(
            {"id": "trk_3", "lyrics": None, "synced_lyrics": "[00:00.50] only synced"},
            ensure_ascii=False,
        )
        + "\n",
        encoding="utf-8",
    )

    stats = fl.apply_lyrics_to_catalog(catalog, lyrics)
    assert stats["updated"] == 3
    assert stats["updated_lyrics"] == 2
    assert stats["updated_synced"] == 2
    assert stats["lyrics_total"] == 2
    assert stats["synced_total"] == 2

    new_lines = catalog.read_text(encoding="utf-8").splitlines()
    assert len(new_lines) == 3
    item1, item2, item3 = (json.loads(line) for line in new_lines)
    assert item1["lyrics"] == "plain one"
    assert item1["synced_lyrics"] == "[00:01.00] plain one\n[00:02.50] second"
    assert item1["artwork_url"] == "https://cdn-images.dzcdn.net/x/500x500.jpg"
    # synced_lyrics:null в lyrics.jsonl не добавляет поле и не портит artwork_url.
    assert item2["lyrics"] == "plain two"
    assert "synced_lyrics" not in item2
    assert item2["artwork_url"] == "https://cdn-images.dzcdn.net/y/500x500.jpg"
    # Строка только с synced_lyrics получает synced, lyrics не появляется.
    assert item3["synced_lyrics"] == "[00:00.50] only synced"
    assert "lyrics" not in item3
    # Порядок ключей: новые поля добавлены в конец, исходные сохранены.
    assert list(item1.keys())[: len(t1)] == list(t1.keys())
    assert list(item1.keys())[-2:] == ["lyrics", "synced_lyrics"]

    # Повторный --apply идемпотентен: 0 обновлений, файл байт-в-байт.
    before = catalog.read_text(encoding="utf-8")
    again = fl.apply_lyrics_to_catalog(catalog, lyrics)
    assert again["updated"] == 0
    assert again["updated_lyrics"] == 0
    assert again["updated_synced"] == 0
    assert catalog.read_text(encoding="utf-8") == before
    assert list(tmp_path.glob(".*.tmp*")) == []


def test_apply_cli_pair_without_synced_and_record_without_fields(tmp_path: Path) -> None:
    catalog = tmp_path / "catalog.jsonl"
    catalog.write_text(
        json.dumps(make_track("trk_1", "One", ["Art"]), ensure_ascii=False) + "\n",
        encoding="utf-8",
    )
    lyrics = tmp_path / "lyrics.jsonl"
    lyrics.write_text(
        json.dumps(
            {"id": "trk_1", "lyrics": "[00:01.00] derived plain", "synced_lyrics": "[00:01.00] derived plain"},
            ensure_ascii=False,
        )
        + "\n",
        encoding="utf-8",
    )
    assert (
        fl.main(["--apply", "--catalog", str(catalog), "--out", str(lyrics), "--json"]) == 0
    )
    item = json.loads(catalog.read_text(encoding="utf-8").strip())
    assert item["lyrics"] == "[00:01.00] derived plain"
    assert item["synced_lyrics"] == "[00:01.00] derived plain"
    # Записи без lyrics/synced_lyrics (например, битые) не ломают --apply.
    bad = tmp_path / "bad.jsonl"
    bad.write_text(
        json.dumps({"id": "trk_1"}) + "\n" + "not json\n", encoding="utf-8"
    )
    assert fl.main(["--apply", "--catalog", str(catalog), "--out", str(bad), "--json"]) == 0
    item2 = json.loads(catalog.read_text(encoding="utf-8").strip())
    assert item2 == item


def test_apply_missing_files_returns_error(tmp_path: Path) -> None:
    code = fl.main(
        [
            "--apply",
            "--catalog",
            str(tmp_path / "missing-catalog.jsonl"),
            "--out",
            str(tmp_path / "missing-lyrics.jsonl"),
        ]
    )
    assert code == 2
