"""Тесты build_catalog.py: синтетика и проверка на реальных CSV (если есть)."""

from __future__ import annotations

import csv
import json
import logging
from pathlib import Path

import pytest

import build_catalog as bc

HEADERS = [
    "Track URI",
    "ISRC",
    "Track Name",
    "Album Name",
    "Artist Name(s)",
    "Release Date",
    "Duration (ms)",
    "Record Label",
    "Added At",
]

REAL_LIKED = Path("/home/alex/Загрузки/Liked_Songs.csv")
REAL_TOP = Path("/home/alex/Загрузки/Your_Top_Songs_2026.csv")
REAL_CATALOG = Path(__file__).resolve().parent.parent.parent / "catalog.jsonl"


def write_csv(path: Path, rows: list[dict[str, str]]) -> None:
    with path.open("w", encoding="utf-8-sig", newline="") as handle:
        writer = csv.DictWriter(handle, fieldnames=HEADERS)
        writer.writeheader()
        for row in rows:
            writer.writerow(row)


def row(
    uri: str,
    isrc: str,
    title: str,
    *,
    artists: str = "Artist",
    album: str = "Album",
    added_at: str = "2026-01-01T00:00:00Z",
    duration_ms: str = "60000",
    label: str = "Label",
) -> dict[str, str]:
    return {
        "Track URI": uri,
        "ISRC": isrc,
        "Track Name": title,
        "Album Name": album,
        "Artist Name(s)": artists,
        "Release Date": "2020-01-01",
        "Duration (ms)": duration_ms,
        "Record Label": label,
        "Added At": added_at,
    }


def test_build_dedup_lowercase_and_top() -> None:
    liked = [
        row("spotify:track:a1", "usabc1234567", "First", artists="A; B", added_at="2026-01-02T00:00:00Z"),
        row("spotify:track:a2", "USABC1234567", "First alt", added_at="2026-01-01T00:00:00Z"),
        row("spotify:track:b1", "USABC7654321", "Second", added_at="2026-01-03T00:00:00Z"),
    ]
    top = [
        row("spotify:track:b2", "USABC7654321", "Second top", added_at="1970-01-01T00:00:00Z"),
        row("spotify:track:c1", "FRX000000001", "New top", added_at="1970-01-01T00:00:00Z"),
    ]
    records, stats = bc.build_catalog(liked, top)

    assert [r["id"] for r in records] == [
        "trk_USABC1234567",
        "trk_USABC7654321",
        "trk_FRX000000001",
    ]
    assert all(r["isrc"] == r["isrc"].upper() for r in records)
    assert stats.unique_tracks == 3
    assert stats.lowercase_isrc_normalized == 1
    assert stats.duplicate_groups_liked == 1
    assert stats.duplicate_extra_rows_liked == 1
    assert stats.new_from_top == 1
    assert stats.top_ranked == 2
    assert stats.alias_entries == 2
    assert stats.liked_alias_entries == 1
    assert stats.top_alias_entries == 1

    first = records[0]
    assert first["artists"] == ["A", "B"]
    assert first["added_at"] == "2026-01-02T00:00:00Z"
    assert first["contexts"] == ["liked"]
    assert first["top_rank"] is None
    assert first["spotify_track_id"] == "a1"
    assert first["aliases"] == [
        {
            "track_uri": "spotify:track:a2",
            "spotify_track_id": "a2",
            "title": "First alt",
            "artists": ["Artist"],
            "album": "Album",
            "duration_ms": 60000,
            "context": "liked",
        }
    ]

    second = records[1]
    assert second["contexts"] == ["liked", "top2026"]
    assert second["top_rank"] == 1
    assert second["added_at"] == "2026-01-03T00:00:00Z"
    assert [a["context"] for a in second["aliases"]] == ["top2026"]

    third = records[2]
    assert third["contexts"] == ["top2026"]
    assert third["top_rank"] == 2
    assert third["added_at"] == "1970-01-01T00:00:00Z"
    assert third["aliases"] == []
    assert third["spotify_uri"] == "spotify:track:c1"


def test_empty_isrc_raises() -> None:
    with pytest.raises(ValueError):
        bc.build_catalog([row("spotify:track:x", "", "X")], [])


def test_cli_deterministic_and_atomic(tmp_path: Path) -> None:
    liked_path = tmp_path / "liked.csv"
    top_path = tmp_path / "top.csv"
    out_path = tmp_path / "catalog.jsonl"
    write_csv(
        liked_path,
        [
            row("spotify:track:1", "aaa1111111111", "Трек 1"),
            row("spotify:track:2", "AAA1111111111", "Трек 1 dup"),
        ],
    )
    write_csv(top_path, [row("spotify:track:3", "BBB2222222222", "Трек 2")])

    assert bc.main(["--liked", str(liked_path), "--top", str(top_path), "--out", str(out_path)]) == 0
    first_bytes = out_path.read_bytes()
    assert bc.main(["--liked", str(liked_path), "--top", str(top_path), "--out", str(out_path)]) == 0
    assert out_path.read_bytes() == first_bytes
    lines = first_bytes.decode("utf-8").splitlines()
    assert len(lines) == 2
    assert not any(p.name.endswith(".tmp") for p in tmp_path.iterdir())
    parsed = [json.loads(line) for line in lines]
    assert parsed[0]["id"] == "trk_AAA1111111111"
    assert parsed[1]["aliases"] == []


def test_cli_missing_csv_returns_2(tmp_path: Path) -> None:
    out_path = tmp_path / "catalog.jsonl"
    code = bc.main(
        [
            "--liked",
            str(tmp_path / "nope.csv"),
            "--top",
            str(tmp_path / "nope2.csv"),
            "--out",
            str(out_path),
        ]
    )
    assert code == 2
    assert not out_path.exists()


@pytest.mark.skipif(not (REAL_LIKED.is_file() and REAL_TOP.is_file()), reason="Реальные CSV недоступны")
def test_real_csv_stats_and_match_existing_catalog(tmp_path: Path) -> None:
    liked = bc.read_csv_rows(REAL_LIKED)
    top = bc.read_csv_rows(REAL_TOP)
    records, stats = bc.build_catalog(liked, top)

    assert stats.liked_rows == 1814
    assert stats.top_rows == 99
    assert stats.unique_tracks == 1745
    assert len(records) == 1745
    assert stats.top_ranked == 99
    assert stats.new_from_top == 2
    assert stats.lowercase_isrc_normalized == 31
    assert stats.duplicate_groups_liked == 70
    assert stats.duplicate_extra_rows_liked == 71
    assert stats.alias_entries == 168
    assert stats.liked_alias_entries == 71
    assert stats.top_alias_entries == 97

    assert sorted(r["top_rank"] for r in records if r["top_rank"] is not None) == list(range(1, 100))
    assert all(r["id"] == "trk_" + r["isrc"] for r in records)
    assert sum(1 for r in records if "liked" in r["contexts"]) == 1743
    assert sum(1 for r in records if "top2026" in r["contexts"]) == 99
    ids = {r["isrc"]: r for r in records}
    assert ids["FRX872152475"]["title"] == "Дух Русской эмо школы"
    assert ids["FR2X42655837"]["title"] == "На посту"
    assert ids["FRX872152475"]["contexts"] == ["top2026"]
    assert ids["FR2X42655837"]["contexts"] == ["top2026"]
    # Все Spotify URI из CSV сохранены (основные + алиасы).
    all_uris = []
    for record in records:
        all_uris.append(record["spotify_uri"])
        all_uris.extend(alias["track_uri"] for alias in record["aliases"])
    csv_uris = [liked_row["Track URI"].strip() for liked_row in liked]
    csv_uris += [top_row["Track URI"].strip() for top_row in top]
    assert sorted(all_uris) == sorted(csv_uris)
    assert len(all_uris) == len(csv_uris) == 1913

    out_path = tmp_path / "catalog.jsonl"
    bc.write_jsonl_atomic(out_path, records)
    built_bytes = out_path.read_bytes()
    if REAL_CATALOG.is_file():
        # Реальный catalog.jsonl может быть обогащён опциональными полями
        # artwork_url/lyrics/synced_lyrics (tools/fetch_artwork.py, tools/fetch_lyrics.py);
        # build_catalog.py из CSV их не генерирует, поэтому сравниваем без них.
        real_records = [
            json.loads(line)
            for line in REAL_CATALOG.read_text(encoding="utf-8").splitlines()
            if line.strip()
        ]
        for row in real_records:
            row.pop("artwork_url", None)
            row.pop("lyrics", None)
            row.pop("synced_lyrics", None)
        stripped = "".join(bc.serialize_line(row) + "\n" for row in real_records).encode("utf-8")
        assert built_bytes == stripped


def test_cli_broken_duration_returns_1_without_traceback(
    tmp_path: Path,
    caplog: pytest.LogCaptureFixture,
) -> None:
    liked_path = tmp_path / "liked.csv"
    top_path = tmp_path / "top.csv"
    out_path = tmp_path / "catalog.jsonl"
    write_csv(liked_path, [row("spotify:track:1", "AAA1111111111", "Bad", duration_ms="not-a-number")])
    write_csv(top_path, [])
    with caplog.at_level(logging.ERROR, logger="ponify.build_catalog"):
        code = bc.main(["--liked", str(liked_path), "--top", str(top_path), "--out", str(out_path)])
    assert code == 1
    assert not out_path.exists()
    assert "Ошибка сборки каталога" in caplog.text
    assert "Liked_Songs строка 1" in caplog.text
    assert "Traceback" not in caplog.text


def test_cli_empty_isrc_returns_1(tmp_path: Path, caplog: pytest.LogCaptureFixture) -> None:
    liked_path = tmp_path / "liked.csv"
    top_path = tmp_path / "top.csv"
    out_path = tmp_path / "catalog.jsonl"
    write_csv(liked_path, [row("spotify:track:1", "", "No ISRC")])
    write_csv(top_path, [])
    with caplog.at_level(logging.ERROR, logger="ponify.build_catalog"):
        code = bc.main(["--liked", str(liked_path), "--top", str(top_path), "--out", str(out_path)])
    assert code == 1
    assert "Пустой ISRC" in caplog.text


def test_cli_missing_columns_returns_1(tmp_path: Path, caplog: pytest.LogCaptureFixture) -> None:
    liked_path = tmp_path / "liked.csv"
    top_path = tmp_path / "top.csv"
    out_path = tmp_path / "catalog.jsonl"
    liked_path.write_text("Track URI,ISRC\nspotify:track:1,AAA1111111111\n", encoding="utf-8-sig")
    write_csv(top_path, [])
    with caplog.at_level(logging.ERROR, logger="ponify.build_catalog"):
        code = bc.main(["--liked", str(liked_path), "--top", str(top_path), "--out", str(out_path)])
    assert code == 1
    assert "отсутствуют обязательные колонки" in caplog.text
    assert "Track Name" in caplog.text
    assert not out_path.exists()


def test_read_csv_rows_missing_columns_raises(tmp_path: Path) -> None:
    path = tmp_path / "broken.csv"
    path.write_text("Track URI,ISRC\nspotify:track:1,AAA1111111111\n", encoding="utf-8")
    with pytest.raises(ValueError, match="обязательные колонки"):
        bc.read_csv_rows(path)


@pytest.mark.parametrize("bad_duration", ["inf", "1e999", "nan", "-inf", "NaN", "-1", "86400001"])
def test_bad_durations_raise_value_error(bad_duration: str) -> None:
    with pytest.raises(ValueError):
        bc.parse_duration_ms(bad_duration)


@pytest.mark.parametrize("bad_duration", ["inf", "1e999", "nan"])
def test_cli_non_finite_duration_returns_1_without_traceback(
    tmp_path: Path,
    caplog: pytest.LogCaptureFixture,
    bad_duration: str,
) -> None:
    liked_path = tmp_path / "liked.csv"
    top_path = tmp_path / "top.csv"
    out_path = tmp_path / "catalog.jsonl"
    write_csv(liked_path, [row("spotify:track:1", "AAA1111111111", "Bad", duration_ms=bad_duration)])
    write_csv(top_path, [])
    with caplog.at_level(logging.ERROR, logger="ponify.build_catalog"):
        code = bc.main(["--liked", str(liked_path), "--top", str(top_path), "--out", str(out_path)])
    assert code == 1
    assert not out_path.exists()
    assert "Ошибка сборки каталога" in caplog.text
    assert "Traceback" not in caplog.text


def test_parse_duration_fractional_bounds() -> None:
    assert bc.parse_duration_ms("0.5") == 0
    assert bc.parse_duration_ms("86399999.9") == 86399999
    assert bc.parse_duration_ms("86400000.0") == 86400000
    assert bc.parse_duration_ms("0") == 0
    for bad in ("-0.5", "-0.0001", "86400000.9", "86400000.0001"):
        with pytest.raises(ValueError):
            bc.parse_duration_ms(bad)
