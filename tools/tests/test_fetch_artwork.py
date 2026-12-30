"""Тесты fetch_artwork.py: выбор обложек, кеш, fallback iTunes, dry-run, ошибки."""

from __future__ import annotations

import io
import json
import urllib.error
import urllib.parse
from pathlib import Path

import pytest

import fetch_artwork as fa

REAL_CATALOG = Path(__file__).resolve().parent.parent.parent / "catalog.jsonl"
REAL_META = Path(__file__).resolve().parent.parent.parent / "sources" / "work" / "deezer_meta.jsonl"


def catalog_row(isrc: str, *, title: str = "Title", artist: str = "Artist", **extra: object) -> dict:
    row: dict = {
        "id": f"trk_{isrc}",
        "isrc": isrc,
        "title": title,
        "artists": [artist],
        "album": "Album",
        "release_date": "2020-01-01",
        "duration_ms": 60000,
        "label": "Label",
        "spotify_uri": f"spotify:track:{isrc}",
        "spotify_track_id": isrc,
        "added_at": "2026-01-01T00:00:00Z",
        "contexts": ["liked"],
        "aliases": [],
        "top_rank": None,
    }
    row.update(extra)
    return row


def test_select_deezer_cover_priority_and_fallback() -> None:
    payload = {
        "cover_big": "https://cdn-images.dzcdn.net/images/cover/a/500x500.jpg",
        "cover_xl": "https://cdn-images.dzcdn.net/images/cover/a/1000x1000.jpg",
        "cover_medium": "https://cdn-images.dzcdn.net/images/cover/a/250x250.jpg",
        "cover_small": "https://cdn-images.dzcdn.net/images/cover/a/56x56.jpg",
    }
    assert fa.select_deezer_cover(payload) == payload["cover_big"]
    no_big = {k: v for k, v in payload.items() if k != "cover_big"}
    assert fa.select_deezer_cover(no_big) == payload["cover_xl"]
    no_big_xl = {k: v for k, v in no_big.items() if k != "cover_xl"}
    assert fa.select_deezer_cover(no_big_xl) == payload["cover_medium"]
    assert fa.select_deezer_cover({"cover_small": payload["cover_small"]}) == payload["cover_small"]
    assert fa.select_deezer_cover({}) is None
    assert fa.select_deezer_cover(None) is None
    assert fa.select_deezer_cover({"cover_big": "ftp://bad/x.jpg"}) is None
    assert fa.select_deezer_cover({"error": "not found"}) is None


def test_select_itunes_artwork_upgrades_size() -> None:
    payload = {
        "resultCount": 1,
        "results": [
            {
                "artworkUrl100": "https://is1-ssl.mzstatic.com/image/thumb/x/100x100bb.jpg",
            }
        ],
    }
    assert fa.select_itunes_artwork(payload) == (
        "https://is1-ssl.mzstatic.com/image/thumb/x/600x600bb.jpg"
    )
    assert fa.select_itunes_artwork({"results": []}) is None
    assert fa.select_itunes_artwork({"results": [{"artworkUrl100": ""}]}) is None
    assert fa.select_itunes_artwork(None) is None


def test_is_valid_artwork_url() -> None:
    assert fa.is_valid_artwork_url("https://cdn-images.dzcdn.net/x.jpg")
    assert fa.is_valid_artwork_url("http://example.com/x.jpg")
    assert not fa.is_valid_artwork_url("ftp://example.com/x.jpg")
    assert not fa.is_valid_artwork_url("https://user:pass@example.com/x.jpg")
    assert not fa.is_valid_artwork_url("https://example.com/" + "a" * 2049)
    assert not fa.is_valid_artwork_url(" https://example.com/x.jpg")
    assert not fa.is_valid_artwork_url("https://example.com/a b.jpg")
    assert not fa.is_valid_artwork_url("https://example.com/a\x01b.jpg")
    assert not fa.is_valid_artwork_url("")
    assert not fa.is_valid_artwork_url(None)


def test_enrich_catalog_deezer_itunes_cache_and_preserve() -> None:
    records = [
        catalog_row("AAAAAAAAAAAA", title="First"),
        catalog_row("BBBBBBBBBBBB", title="Second"),
        catalog_row("CCCCCCCCCCCC", title="No Meta", artist="Fallback Artist"),
        catalog_row(
            "DDDDDDDDDDDD",
            title="Keep",
            artwork_url="https://existing.example/cover.jpg",
        ),
        catalog_row("EEEEEEEEEEEE", title="No Deezer Cover", artist="IT Artist"),
        catalog_row("FFFFFFFFFFFF", title="Error Album", artist="Err Artist"),
    ]
    meta = {
        "AAAAAAAAAAAA": 1,
        "BBBBBBBBBBBB": 1,
        "DDDDDDDDDDDD": 9,
        "EEEEEEEEEEEE": 2,
        "FFFFFFFFFFFF": 3,
    }
    calls: list[str] = []

    def fake_fetch(url: str) -> dict:
        calls.append(url)
        if "api.deezer.com/album/1" in url:
            return {
                "cover_big": "https://cdn-images.dzcdn.net/images/cover/a/500x500.jpg",
                "cover_xl": "https://cdn-images.dzcdn.net/images/cover/a/1000x1000.jpg",
            }
        if "api.deezer.com/album/2" in url:
            return {"cover_big": "", "cover_xl": None}
        if "api.deezer.com/album/3" in url:
            raise fa.FetchError("network down")
        if "itunes.apple.com/search" in url:
            query = urllib.parse.parse_qs(urllib.parse.urlsplit(url).query)
            term = query["term"][0]
            if "No Meta" in term or "No Deezer Cover" in term:
                return {
                    "results": [
                        {
                            "artworkUrl100": "https://is1-ssl.mzstatic.com/image/thumb/z/100x100bb.jpg"
                        }
                    ]
                }
            return {"results": []}
        raise AssertionError(f"unexpected URL {url}")

    sleep_calls: list[float] = []
    cache = fa.empty_cache()
    stats, dirty = fa.enrich_catalog(
        records,
        meta,
        cache,
        fetch_fn=fake_fetch,
        sleep_fn=sleep_calls.append,
        sleep_seconds=0.3,
    )
    assert dirty is True
    assert records[0]["artwork_url"] == "https://cdn-images.dzcdn.net/images/cover/a/500x500.jpg"
    assert records[1]["artwork_url"] == "https://cdn-images.dzcdn.net/images/cover/a/500x500.jpg"
    assert records[2]["artwork_url"] == "https://is1-ssl.mzstatic.com/image/thumb/z/600x600bb.jpg"
    assert records[3]["artwork_url"] == "https://existing.example/cover.jpg"
    assert records[4]["artwork_url"] == "https://is1-ssl.mzstatic.com/image/thumb/z/600x600bb.jpg"
    assert records[5]["artwork_url"] is None

    # Один запрос Deezer на альбом, существующая обложка не перезапрашивается.
    deezer_calls = [url for url in calls if "api.deezer.com" in url]
    assert sorted(deezer_calls) == [
        "https://api.deezer.com/album/1",
        "https://api.deezer.com/album/2",
        "https://api.deezer.com/album/3",
    ]
    itunes_terms = [
        urllib.parse.parse_qs(urllib.parse.urlsplit(url).query)["term"][0]
        for url in calls
        if "itunes.apple.com" in url
    ]
    assert any("No Meta" in term for term in itunes_terms)
    assert any("No Deezer Cover" in term for term in itunes_terms)
    assert any("Error Album" in term for term in itunes_terms)
    assert stats["preserved_existing"] == 1
    assert stats["assigned_deezer"] == 2
    assert stats["assigned_itunes"] == 2
    assert stats["no_artwork"] == 1
    assert stats["deezer_errors"] == 1
    assert stats["itunes_cache_misses"] == 3
    assert stats["errors"] == 1
    assert stats["domains"]["cdn-images.dzcdn.net"] == 2
    assert stats["domains"]["is1-ssl.mzstatic.com"] == 2
    assert stats["domains"]["existing.example"] == 1
    # Пауза между сетевыми вызовами (не перед первым).
    assert len(sleep_calls) == len(calls) - 1
    assert all(value == 0.3 for value in sleep_calls)
    # Ошибка Deezer не закеширована (можно повторить позже), no-cover закеширована.
    assert "1" in cache["deezer"] and "2" in cache["deezer"] and "3" not in cache["deezer"]
    assert cache["deezer"]["2"] is None

    # Повторный запуск на исходных строках (без artwork_url): всё из кеша, сеть не вызывается.
    calls.clear()
    fresh_records = [
        {key: value for key, value in row.items() if key != "artwork_url"}
        for row in records
    ]
    fresh_records[3]["artwork_url"] = "https://existing.example/cover.jpg"
    stats2, dirty2 = fa.enrich_catalog(
        fresh_records,
        meta,
        cache,
        fetch_fn=lambda url: (_ for _ in ()).throw(AssertionError(f"network call {url}")),
        sleep_fn=sleep_calls.append,
        sleep_seconds=0.0,
    )
    assert calls == []
    assert dirty2 is False
    assert stats2["deezer_cache_hits"] == 3
    assert stats2["deezer_cache_misses"] == 1
    assert stats2["deezer_errors"] == 1
    assert stats2["itunes_cache_hits"] == 3
    assert stats2["itunes_cache_misses"] == 0
    assert stats2["preserved_existing"] == 1
    assert stats2["assigned_deezer"] == 2
    assert stats2["assigned_itunes"] == 2
    assert stats2["no_artwork"] == 1


def test_enrich_dry_run_never_marks_cache_dirty() -> None:
    records = [catalog_row("AAAAAAAAAAAA")]
    cache = fa.empty_cache()
    stats, dirty = fa.enrich_catalog(
        records,
        {"AAAAAAAAAAAA": 42},
        cache,
        fetch_fn=lambda url: {"cover_big": "https://cdn-images.dzcdn.net/x.jpg"},
        sleep_seconds=0.0,
        dry_run=True,
    )
    assert records[0]["artwork_url"] == "https://cdn-images.dzcdn.net/x.jpg"
    assert stats["assigned_deezer"] == 1
    assert dirty is False


def test_fetch_json_retries_and_http_error(monkeypatch: pytest.MonkeyPatch) -> None:
    attempts: list[str] = []

    class FakeResponse:
        status = 200

        def __enter__(self) -> "FakeResponse":
            return self

        def __exit__(self, *args: object) -> None:
            return None

        def read(self, size: int = -1) -> bytes:
            return b'{"ok":true}'

    def flaky_urlopen(request: object, timeout: float = 0) -> FakeResponse:
        attempts.append("call")
        if len(attempts) == 1:
            raise urllib.error.URLError("temporary")
        return FakeResponse()

    monkeypatch.setattr(fa.urllib.request, "urlopen", flaky_urlopen)
    sleeps: list[float] = []
    assert fa.fetch_json("https://example.invalid/x", retries=2, sleep_fn=sleeps.append) == {
        "ok": True
    }
    assert len(attempts) == 2
    assert sleeps == [0.5]

    attempts.clear()

    def not_found(request: object, timeout: float = 0) -> FakeResponse:
        attempts.append("call")
        raise urllib.error.HTTPError(
            "https://example.invalid/x", 404, "Not Found", {}, io.BytesIO(b"")
        )

    monkeypatch.setattr(fa.urllib.request, "urlopen", not_found)
    with pytest.raises(fa.FetchError):
        fa.fetch_json("https://example.invalid/x", retries=3, sleep_fn=sleeps.append)
    # 4xx не ретраится.
    assert len(attempts) == 1


def test_cli_enrich_atomic_dry_run_and_idempotent(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    catalog = tmp_path / "catalog.jsonl"
    meta = tmp_path / "deezer_meta.jsonl"
    out = tmp_path / "out.jsonl"
    cache = tmp_path / "cache.json"
    rows = [
        catalog_row("AAAAAAAAAAAA", title="One"),
        catalog_row("BBBBBBBBBBBB", title="Two"),
    ]
    catalog.write_text(
        "".join(json.dumps(row, ensure_ascii=False) + "\n" for row in rows),
        encoding="utf-8",
    )
    meta.write_text(
        '{"isrc":"AAAAAAAAAAAA","album_id":10}\n'
        '{"isrc":"BBBBBBBBBBBB","album_id":20}\n',
        encoding="utf-8",
    )
    calls: list[str] = []

    def fake_fetch(url: str) -> dict:
        calls.append(url)
        if "album/10" in url:
            return {"cover_big": "https://cdn-images.dzcdn.net/images/cover/10/500x500.jpg"}
        return {"results": [{"artworkUrl100": "https://is1-ssl.mzstatic.com/x/100x100bb.jpg"}]}

    monkeypatch.setattr(fa, "fetch_json", fake_fetch)

    # dry-run не пишет ни out, ни cache.
    code = fa.main(
        [
            "--catalog",
            str(catalog),
            "--deezer-meta",
            str(meta),
            "--out",
            str(out),
            "--cache",
            str(cache),
            "--sleep",
            "0",
            "--dry-run",
            "--stats-json",
        ]
    )
    assert code == 0
    assert not out.exists() and not cache.exists()
    assert len(calls) == 3  # album 10 + album 20 (no cover) + iTunes fallback

    code = fa.main(
        [
            "--catalog",
            str(catalog),
            "--deezer-meta",
            str(meta),
            "--out",
            str(out),
            "--cache",
            str(cache),
            "--sleep",
            "0",
        ]
    )
    assert code == 0
    lines = [json.loads(line) for line in out.read_text(encoding="utf-8").splitlines()]
    assert len(lines) == 2
    assert lines[0]["artwork_url"] == "https://cdn-images.dzcdn.net/images/cover/10/500x500.jpg"
    assert lines[1]["artwork_url"] == "https://is1-ssl.mzstatic.com/x/600x600bb.jpg"
    first_bytes = out.read_bytes()
    assert cache.is_file()
    saved_cache = json.loads(cache.read_text(encoding="utf-8"))
    assert saved_cache["deezer"]["10"].endswith("/500x500.jpg")
    assert saved_cache["itunes"]["BBBBBBBBBBBB"].endswith("/600x600bb.jpg")
    assert not any(p.name.endswith(".tmp") for p in tmp_path.iterdir())

    # Повторный запуск идемпотентен и не ходит в сеть (всё в кеше).
    calls.clear()
    monkeypatch.setattr(
        fa,
        "fetch_json",
        lambda url: (_ for _ in ()).throw(AssertionError(f"unexpected {url}")),
    )
    assert (
        fa.main(
            [
                "--catalog",
                str(out),
                "--deezer-meta",
                str(meta),
                "--out",
                str(out),
                "--cache",
                str(cache),
                "--sleep",
                "0",
            ]
        )
        == 0
    )
    assert calls == []
    assert out.read_bytes() == first_bytes


def test_cli_missing_files_and_bad_catalog(tmp_path: Path) -> None:
    missing = tmp_path / "missing"
    assert fa.main(["--catalog", str(missing), "--deezer-meta", str(missing)]) == 2
    catalog = tmp_path / "c.jsonl"
    catalog.write_text(
        json.dumps(catalog_row("AAAAAAAAAAAA"), ensure_ascii=False) + "\n",
        encoding="utf-8",
    )
    meta = tmp_path / "m.jsonl"
    meta.write_text("", encoding="utf-8")
    assert (
        fa.main(
            [
                "--catalog",
                str(catalog),
                "--deezer-meta",
                str(tmp_path / "missing_meta.jsonl"),
            ]
        )
        == 2
    )
    # Валидные пустые meta без сети (все треки без album_id -> iTunes fallback,
    # поэтому проверяем только ошибку кеша до запросов).
    bad = tmp_path / "bad.jsonl"
    bad.write_text("{not json}\n", encoding="utf-8")
    cache = tmp_path / "cache.json"
    cache.write_text("{broken", encoding="utf-8")
    assert (
        fa.main(
            [
                "--catalog",
                str(catalog),
                "--deezer-meta",
                str(meta),
                "--cache",
                str(cache),
                "--dry-run",
                "--sleep",
                "0",
            ]
        )
        == 1
    )
    assert (
        fa.main(
            [
                "--catalog",
                str(bad),
                "--deezer-meta",
                str(meta),
                "--out",
                str(tmp_path / "o.jsonl"),
                "--cache",
                str(tmp_path / "c2.json"),
                "--sleep",
                "0",
            ]
        )
        == 1
    )
    assert fa.main(["--catalog", str(catalog), "--deezer-meta", str(meta), "--limit", "-1"]) == 2


@pytest.mark.skipif(
    not (REAL_CATALOG.is_file() and REAL_META.is_file()),
    reason="catalog.jsonl или deezer_meta.jsonl недоступен",
)
def test_real_subset_limit_with_mock_fetch(tmp_path: Path) -> None:
    records = fa.load_catalog(REAL_CATALOG)[:8]
    for row in records:
        row.pop("artwork_url", None)
    meta = fa.load_deezer_meta(REAL_META)
    cache = fa.empty_cache()

    def fake_fetch(url: str) -> dict:
        if "api.deezer.com/album/" in url:
            return {"cover_big": "https://cdn-images.dzcdn.net/images/cover/real/500x500.jpg"}
        return {"results": [{"artworkUrl100": "https://is1-ssl.mzstatic.com/real/100x100bb.jpg"}]}

    stats, _ = fa.enrich_catalog(
        records,
        meta,
        cache,
        fetch_fn=fake_fetch,
        sleep_seconds=0.0,
        limit=5,
    )
    assert stats["total_rows"] == 8
    assert stats["processed_rows"] == 5
    assert all(isinstance(r.get("artwork_url"), str) for r in records[:5])
    assert "artwork_url" not in records[5]
    out = tmp_path / "subset.jsonl"
    fa.write_catalog_atomic(out, records)
    parsed = [json.loads(line) for line in out.read_text(encoding="utf-8").splitlines()]
    assert len(parsed) == 8
