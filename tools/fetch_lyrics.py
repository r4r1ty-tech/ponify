#!/usr/bin/env python3
"""Поиск текстов песен для каталога Ponify из публичных источников.

Источники:
  * LRCLIB (https://lrclib.net/api/search и /api/get) — основной;
  * lyrics.ovh (https://api.lyrics.ovh/v1/<artist>/<title>) — fallback.

Скрипт читает `catalog.jsonl`, для каждого трека ищет текст, кеширует
результаты в JSON-кеше (resume) и пишет найденное в `lyrics.jsonl`.
Флаг `--apply` атомарно добавляет/обновляет поля `lyrics` и `synced_lyrics`
(LRC с временными метками) в `catalog.jsonl`.

Сами тексты песен в логи не попадают — только длины и статусы.
"""

from __future__ import annotations

import argparse
import concurrent.futures
import json
import logging
import os
import re
import sys
import threading
import time
import unicodedata
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable

LOGGER = logging.getLogger("ponify.fetch_lyrics")

DEFAULT_CATALOG = Path("catalog.jsonl")
DEFAULT_OUT = Path("sources/work/lyrics.jsonl")
DEFAULT_CACHE = Path("sources/work/lyrics_cache.json")
LRCLIB_BASE_DEFAULT = "https://lrclib.net"
LYRICSOVH_BASE_DEFAULT = "https://api.lyrics.ovh"
USER_AGENT = "Ponify/0.3 (https://github.com/r4r1ty-tech/ponify)"

HTTP_TIMEOUT_SEC = 20.0
MAX_ATTEMPTS = 3
RETRY_BACKOFF_SEC = 1.0
MAX_RETRY_AFTER_SEC = 10.0

DURATION_HIGH_TOL_S = 3.0
DURATION_MEDIUM_TOL_S = 5.0
DURATION_MAX_TOL_S = 10.0

CONFIDENCE_RANK = {"high": 3, "medium": 2, "low": 1}

_PAREN_RE = re.compile(r"[\(\[]([^\)\]]*)[\)\]]")
_SUFFIX_RE = re.compile(r"\s+[-–—]\s+(.*)$")
_NON_WORD_RE = re.compile(r"[^\w\s]+", re.UNICODE)
_SPACES_RE = re.compile(r"\s+")
_LRC_TAG_RE = re.compile(r"\[\d{1,3}:\d{2}(?:[.:]\d{1,3})?\]")
_ARTIST_SPLIT_RE = re.compile(
    r"\s*(?:,|&|/|\bfeat\.?\b|\bft\.?\b|\bfeaturing\b)\s*",
    re.IGNORECASE,
)

_NOISE_SUFFIX_WORDS = (
    "feat",
    "ft.",
    "featuring",
    "remaster",
    "remastered",
    "deluxe",
    "explicit",
    "clean",
    "bonus track",
)


class LyricsHttpError(RuntimeError):
    """Сетевая ошибка после исчерпания ретраев."""

    def __init__(self, message: str, *, status: int | None = None) -> None:
        super().__init__(message)
        self.status = status


def normalize_text(value: str) -> str:
    """Привести строку к виду для сравнения (NFKC, casefold, ё→е)."""
    text = unicodedata.normalize("NFKC", value or "").casefold().replace("ё", "е")
    return _SPACES_RE.sub(" ", text).strip()


def normalize_title(value: str) -> str:
    """Нормализовать название трека: убрать feat/remaster-суффиксы и пунктуацию."""
    text = unicodedata.normalize("NFKC", value or "").casefold()

    def strip_noise(match: re.Match[str]) -> str:
        inner = match.group(1).casefold()
        if any(word in inner for word in _NOISE_SUFFIX_WORDS):
            return " "
        return match.group(0)

    text = _PAREN_RE.sub(strip_noise, text)
    suffix = _SUFFIX_RE.search(text)
    if suffix and any(word in suffix.group(1).casefold() for word in _NOISE_SUFFIX_WORDS):
        text = text[: suffix.start()]
    text = text.replace("ё", "е")
    text = _NON_WORD_RE.sub(" ", text)
    return _SPACES_RE.sub(" ", text).strip()


def normalize_artist(value: str) -> str:
    """Нормализовать имя исполнителя."""
    text = unicodedata.normalize("NFKC", value or "").casefold().replace("ё", "е")
    text = _NON_WORD_RE.sub(" ", text)
    return _SPACES_RE.sub(" ", text).strip()


def split_artists(value: str) -> list[str]:
    """Разбить строку артистов на нормализованные части."""
    parts = _ARTIST_SPLIT_RE.split(value or "")
    result: list[str] = []
    for part in parts:
        norm = normalize_artist(part)
        if norm:
            result.append(norm)
    return result


def artists_match(candidate_artist: str, track_artists: list[str]) -> tuple[bool, bool]:
    """Проверить совпадение артиста кандидата с любым артистом трека.

    Возвращает (совпало, точное_совпадение).
    """
    candidate_parts = split_artists(candidate_artist)
    track_parts = [normalize_artist(artist) for artist in track_artists if normalize_artist(artist)]
    if not candidate_parts or not track_parts:
        return False, False
    matched = False
    for track_part in track_parts:
        for candidate_part in candidate_parts:
            if track_part == candidate_part:
                return True, True
            if (
                len(track_part) >= 3
                and len(candidate_part) >= 3
                and (track_part in candidate_part or candidate_part in track_part)
            ):
                matched = True
    return matched, False


def title_match_level(candidate_title: str, track_title: str) -> int:
    """Уровень совпадения названия: 2 — точное, 1 — частичное, 0 — нет."""
    candidate_norm = normalize_title(candidate_title)
    track_norm = normalize_title(track_title)
    if not candidate_norm or not track_norm:
        return 0
    if candidate_norm == track_norm:
        return 2
    if candidate_norm in track_norm or track_norm in candidate_norm:
        return 1
    candidate_tokens = set(candidate_norm.split())
    track_tokens = set(track_norm.split())
    if candidate_tokens and track_tokens and (
        candidate_tokens <= track_tokens or track_tokens <= candidate_tokens
    ):
        return 1
    return 0


def album_matches(candidate_album: str, track_album: str) -> bool:
    """Проверить совпадение альбома (нестрого, по нормализованным строкам)."""
    candidate_norm = normalize_text(candidate_album)
    track_norm = normalize_text(track_album)
    if not candidate_norm or not track_norm:
        return False
    return candidate_norm == track_norm or candidate_norm in track_norm or track_norm in candidate_norm


def plain_from_synced(synced: str) -> str:
    """Получить простой текст из LRC, убрав временные метки."""
    lines: list[str] = []
    for line in (synced or "").splitlines():
        text = _LRC_TAG_RE.sub("", line).strip()
        if text:
            lines.append(text)
    return "\n".join(lines).strip()


def normalize_lyrics_text(text: str) -> str:
    """Нормализовать текст lyrics.ovh: убрать \\r, хвостовые пробелы, пустые края."""
    text = (text or "").replace("\r\n", "\n").replace("\r", "\n")
    lines = [line.rstrip() for line in text.split("\n")]
    while lines and not lines[0].strip():
        lines.pop(0)
    while lines and not lines[-1].strip():
        lines.pop()
    return "\n".join(lines).strip()


def downgrade_confidence(confidence: str) -> str:
    """Понизить уверенность на одну ступень."""
    if confidence == "high":
        return "medium"
    if confidence == "medium":
        return "low"
    return "low"


@dataclass
class CandidateEvaluation:
    """Результат оценки кандидата LRCLIB."""

    candidate: dict[str, Any]
    level: int
    artist_exact: bool
    duration_delta: float | None
    album_match: bool
    has_plain: bool
    has_synced: bool
    instrumental: bool
    confidence: str
    notes: list[str]

    @property
    def has_lyrics(self) -> bool:
        return self.has_plain or self.has_synced

    def sort_key(self) -> tuple[int, int, int, int, int, int, float]:
        delta = self.duration_delta if self.duration_delta is not None else 999.0
        return (
            1 if self.has_lyrics else 0,
            1 if self.has_plain else 0,
            CONFIDENCE_RANK[self.confidence],
            self.level,
            1 if self.artist_exact else 0,
            1 if self.album_match else 0,
            -delta,
        )


def evaluate_candidate(
    track: dict[str, Any],
    candidate: dict[str, Any],
) -> CandidateEvaluation | None:
    """Оценить кандидата LRCLIB; вернуть None, если он не подходит."""
    level = title_match_level(
        str(candidate.get("trackName") or candidate.get("name") or ""),
        str(track.get("title") or ""),
    )
    if level == 0:
        return None
    artist_matched, artist_exact = artists_match(
        str(candidate.get("artistName") or ""),
        [str(a) for a in (track.get("artists") or [])],
    )
    if not artist_matched:
        return None

    notes: list[str] = []
    duration_delta: float | None = None
    raw_duration = candidate.get("duration")
    track_duration_ms = track.get("duration_ms")
    if isinstance(raw_duration, (int, float)) and isinstance(track_duration_ms, (int, float)):
        duration_delta = abs(float(raw_duration) - float(track_duration_ms) / 1000.0)
        if duration_delta > DURATION_MAX_TOL_S:
            return None

    album_match = album_matches(
        str(candidate.get("albumName") or ""),
        str(track.get("album") or ""),
    )

    plain = str(candidate.get("plainLyrics") or "").strip()
    synced = str(candidate.get("syncedLyrics") or "").strip()
    instrumental = bool(candidate.get("instrumental"))
    has_plain = bool(plain)
    has_synced = bool(synced)

    if duration_delta is None:
        confidence = "medium" if (level == 2 and album_match) else "low"
        notes.append("no_duration")
    elif duration_delta <= DURATION_HIGH_TOL_S:
        confidence = "high"
        notes.append(f"duration_delta={duration_delta:.1f}s")
    elif duration_delta <= DURATION_MEDIUM_TOL_S:
        confidence = "medium"
        notes.append(f"duration_delta={duration_delta:.1f}s")
    else:
        confidence = "low"
        notes.append(f"duration_delta={duration_delta:.1f}s")

    if level == 1:
        confidence = downgrade_confidence(confidence)
        notes.append("fuzzy_title")
    if album_match:
        notes.append("album_match")
    if not has_plain and has_synced:
        confidence = downgrade_confidence(confidence)
        notes.append("plain_derived_from_synced")
    if instrumental and not has_plain and not has_synced:
        notes.append("instrumental")

    return CandidateEvaluation(
        candidate=candidate,
        level=level,
        artist_exact=artist_exact,
        duration_delta=duration_delta,
        album_match=album_match,
        has_plain=has_plain,
        has_synced=has_synced,
        instrumental=instrumental,
        confidence=confidence,
        notes=notes,
    )


def select_best_candidate(
    track: dict[str, Any],
    candidates: list[dict[str, Any]],
) -> CandidateEvaluation | None:
    """Выбрать лучшего кандидата из ответа LRCLIB."""
    evaluations = [
        evaluation
        for candidate in candidates
        if isinstance(candidate, dict)
        for evaluation in [evaluate_candidate(track, candidate)]
        if evaluation is not None
    ]
    if not evaluations:
        return None
    evaluations.sort(key=lambda evaluation: evaluation.sort_key(), reverse=True)
    return evaluations[0]


class Throttler:
    """Выдерживать паузу между сетевыми запросами."""

    def __init__(self, sleep_sec: float, sleep_fn: Callable[[float], None] = time.sleep) -> None:
        self.sleep_sec = max(0.0, sleep_sec)
        self._sleep_fn = sleep_fn
        self._last_request: float | None = None
        self._lock = threading.Lock()

    def wait(self) -> None:
        """Подождать, если с прошлого запроса прошло меньше sleep_sec."""
        with self._lock:
            if self.sleep_sec <= 0:
                self._last_request = time.monotonic()
                return
            if self._last_request is not None:
                elapsed = time.monotonic() - self._last_request
                remaining = self.sleep_sec - elapsed
                if remaining > 0:
                    self._sleep_fn(remaining)
            self._last_request = time.monotonic()


class HttpClient:
    """Минимальный HTTP-клиент с ретраями 429/5xx и таймаутом."""

    def __init__(
        self,
        *,
        throttler: Throttler,
        timeout_sec: float = HTTP_TIMEOUT_SEC,
        max_attempts: int = MAX_ATTEMPTS,
        retry_backoff_sec: float = RETRY_BACKOFF_SEC,
        sleep_fn: Callable[[float], None] = time.sleep,
    ) -> None:
        self._throttler = throttler
        self._timeout_sec = timeout_sec
        self._max_attempts = max(1, max_attempts)
        self._retry_backoff_sec = max(0.0, retry_backoff_sec)
        self._sleep_fn = sleep_fn

    def get_json(self, url: str) -> tuple[int, Any | None]:
        """GET JSON; вернуть (status, data). 404 → (404, None)."""
        last_error: str = "unknown error"
        for attempt in range(1, self._max_attempts + 1):
            self._throttler.wait()
            request = urllib.request.Request(
                url,
                headers={
                    "User-Agent": USER_AGENT,
                    "Accept": "application/json",
                },
            )
            LOGGER.debug("GET %s (попытка %d/%d)", url, attempt, self._max_attempts)
            try:
                with urllib.request.urlopen(request, timeout=self._timeout_sec) as response:
                    status = int(response.status)
                    body = response.read().decode("utf-8", errors="replace")
                    if status == 404:
                        return 404, None
                    try:
                        data = json.loads(body) if body.strip() else None
                    except json.JSONDecodeError as exc:
                        last_error = f"некорректный JSON: {exc}"
                        LOGGER.warning("Некорректный JSON от %s: %s", url, exc)
                        return 200, None
                    LOGGER.debug("GET %s -> %d (%d байт)", url, status, len(body))
                    return status, data
            except urllib.error.HTTPError as exc:
                status = int(exc.code)
                if status == 404:
                    return 404, None
                last_error = f"HTTP {status}"
                if status == 429 or 500 <= status < 600:
                    retry_after = self._parse_retry_after(exc.headers.get("Retry-After"))
                    if attempt < self._max_attempts:
                        delay = self._retry_backoff_sec * (2 ** (attempt - 1))
                        if retry_after is not None:
                            delay = max(delay, min(retry_after, MAX_RETRY_AFTER_SEC))
                        LOGGER.warning(
                            "HTTP %d от %s, повтор через %.1f с (%d/%d)",
                            status,
                            url,
                            delay,
                            attempt,
                            self._max_attempts,
                        )
                        if delay > 0:
                            self._sleep_fn(delay)
                        continue
                    raise LyricsHttpError(f"HTTP {status} после {attempt} попыток", status=status)
                LOGGER.warning("HTTP %d от %s (без повтора)", status, url)
                return status, None
            except (urllib.error.URLError, TimeoutError, OSError) as exc:
                last_error = f"{type(exc).__name__}: {exc}"
                if attempt < self._max_attempts:
                    delay = self._retry_backoff_sec * (2 ** (attempt - 1))
                    LOGGER.warning(
                        "Сетевая ошибка %s для %s, повтор через %.1f с (%d/%d)",
                        last_error,
                        url,
                        delay,
                        attempt,
                        self._max_attempts,
                    )
                    if delay > 0:
                        self._sleep_fn(delay)
                    continue
                raise LyricsHttpError(last_error) from exc
        raise LyricsHttpError(last_error)

    @staticmethod
    def _parse_retry_after(value: str | None) -> float | None:
        if not value:
            return None
        try:
            return max(0.0, float(value.strip()))
        except ValueError:
            return None


def build_lrclib_search_url(base: str, title: str, artist: str) -> str:
    query = urllib.parse.urlencode({"track_name": title, "artist_name": artist})
    return f"{base.rstrip('/')}/api/search?{query}"


def build_lrclib_get_url(
    base: str,
    *,
    artist: str,
    title: str,
    album: str,
    duration_s: int,
) -> str:
    params: dict[str, str] = {
        "artist_name": artist,
        "track_name": title,
        "duration": str(duration_s),
    }
    if album:
        params["album_name"] = album
    return f"{base.rstrip('/')}/api/get?{urllib.parse.urlencode(params)}"


def build_lyricsovh_url(base: str, artist: str, title: str) -> str:
    artist_part = urllib.parse.quote(artist, safe="")
    title_part = urllib.parse.quote(title, safe="")
    return f"{base.rstrip('/')}/v1/{artist_part}/{title_part}"


def make_found_record(
    track: dict[str, Any],
    *,
    source: str,
    source_id: Any,
    source_url: str,
    lyrics: str,
    synced_lyrics: str | None,
    confidence: str,
    matched_duration_s: float | None,
    match_notes: list[str],
) -> dict[str, Any]:
    """Собрать запись для lyrics.jsonl."""
    return {
        "id": track.get("id"),
        "isrc": track.get("isrc"),
        "title": track.get("title"),
        "artists": track.get("artists") or [],
        "album": track.get("album"),
        "duration_ms": track.get("duration_ms"),
        "source": source,
        "source_id": source_id,
        "source_url": source_url,
        "lyrics": lyrics,
        "synced_lyrics": synced_lyrics,
        "confidence": confidence,
        "matched_duration_s": matched_duration_s,
        "match_notes": match_notes,
    }


def fetch_lrclib_for_track(
    track: dict[str, Any],
    *,
    client: HttpClient,
    lrclib_base: str,
) -> tuple[str, dict[str, Any] | None]:
    """Найти трек в LRCLIB.

    Возвращает ("found", record) | ("instrumental", None) | ("miss", None).
    """
    title = str(track.get("title") or "").strip()
    artists = [str(artist) for artist in (track.get("artists") or []) if str(artist).strip()]
    artist = artists[0] if artists else ""
    album = str(track.get("album") or "").strip()
    if not title or not artist:
        return "miss", None

    search_url = build_lrclib_search_url(lrclib_base, title, artist)
    _status, data = client.get_json(search_url)
    candidates = data if isinstance(data, list) else []
    best = select_best_candidate(track, candidates)

    if best is None and not candidates:
        duration_ms = track.get("duration_ms")
        if isinstance(duration_ms, (int, float)):
            get_url = build_lrclib_get_url(
                lrclib_base,
                artist=artist,
                title=title,
                album=album,
                duration_s=int(round(float(duration_ms) / 1000.0)),
            )
            get_status, get_data = client.get_json(get_url)
            if get_status == 200 and isinstance(get_data, dict):
                best = select_best_candidate(track, [get_data])

    if best is None:
        return "miss", None

    if not best.has_lyrics:
        if best.instrumental:
            LOGGER.debug("Трек %s помечен как instrumental в LRCLIB", track.get("id"))
            return "instrumental", None
        return "miss", None

    candidate = best.candidate
    plain = str(candidate.get("plainLyrics") or "").strip()
    synced = str(candidate.get("syncedLyrics") or "").strip()
    if not plain:
        plain = plain_from_synced(synced)
    if not plain:
        return "miss", None

    candidate_id = candidate.get("id")
    source_url = (
        f"{lrclib_base.rstrip('/')}/api/get/{candidate_id}"
        if candidate_id is not None
        else search_url
    )
    matched_duration = candidate.get("duration")
    record = make_found_record(
        track,
        source="lrclib",
        source_id=candidate_id,
        source_url=source_url,
        lyrics=plain,
        synced_lyrics=synced or None,
        confidence=best.confidence,
        matched_duration_s=(
            float(matched_duration) if isinstance(matched_duration, (int, float)) else None
        ),
        match_notes=best.notes,
    )
    return "found", record


def fetch_lyricsovh_for_track(
    track: dict[str, Any],
    *,
    client: HttpClient,
    lyricsovh_base: str,
) -> dict[str, Any] | None:
    """Fallback: получить текст с lyrics.ovh."""
    title = str(track.get("title") or "").strip()
    artists = [str(artist) for artist in (track.get("artists") or []) if str(artist).strip()]
    artist = artists[0] if artists else ""
    if not title or not artist:
        return None
    url = build_lyricsovh_url(lyricsovh_base, artist, title)
    status, data = client.get_json(url)
    if status != 200 or not isinstance(data, dict):
        return None
    lyrics = normalize_lyrics_text(str(data.get("lyrics") or ""))
    if not lyrics:
        return None
    return make_found_record(
        track,
        source="lyricsovh",
        source_id=None,
        source_url=url,
        lyrics=lyrics,
        synced_lyrics=None,
        confidence="low",
        matched_duration_s=None,
        match_notes=["fallback_lyricsovh"],
    )


def fetch_track_lyrics(
    track: dict[str, Any],
    *,
    client: HttpClient,
    lrclib_base: str,
    lyricsovh_base: str,
) -> dict[str, Any]:
    """Найти текст для одного трека с fallback.

    Возвращает запись кеша: {"status": "found", "record": {...}}
    | {"status": "instrumental"} | {"status": "miss"}.
    """
    track_id = str(track.get("id") or "")
    try:
        status, record = fetch_lrclib_for_track(
            track,
            client=client,
            lrclib_base=lrclib_base,
        )
        if status == "found" and record is not None:
            LOGGER.debug(
                "Трек %s найден в LRCLIB (%s, %d символов)",
                track_id,
                record["confidence"],
                len(record["lyrics"]),
            )
            return {"status": "found", "record": record}
        if status == "instrumental":
            return {"status": "instrumental"}
        record = fetch_lyricsovh_for_track(
            track,
            client=client,
            lyricsovh_base=lyricsovh_base,
        )
        if record is not None:
            LOGGER.debug("Трек %s найден в lyrics.ovh (%d символов)", track_id, len(record["lyrics"]))
            return {"status": "found", "record": record}
        return {"status": "miss"}
    except LyricsHttpError as exc:
        LOGGER.error("Ошибка сети для трека %s: %s", track_id, exc)
        return {"status": "error", "error": str(exc)}
    except Exception as exc:  # noqa: BLE001 - не роняем весь батч из-за одного трека
        LOGGER.exception("Неожиданная ошибка для трека %s: %s", track_id, exc)
        return {"status": "error", "error": f"{type(exc).__name__}: {exc}"}


def read_jsonl(path: Path) -> list[dict[str, Any]]:
    """Прочитать JSONL-файл (пустые строки пропускаются)."""
    records: list[dict[str, Any]] = []
    with path.open("r", encoding="utf-8") as handle:
        for line_no, line in enumerate(handle, start=1):
            stripped = line.strip()
            if not stripped:
                continue
            try:
                item = json.loads(stripped)
            except json.JSONDecodeError as exc:
                LOGGER.error("%s:%d: некорректный JSON: %s", path, line_no, exc)
                continue
            if isinstance(item, dict):
                records.append(item)
    return records


def load_catalog(path: Path) -> list[dict[str, Any]]:
    """Прочитать catalog.jsonl."""
    if not path.exists():
        raise FileNotFoundError(f"Каталог не найден: {path}")
    tracks = read_jsonl(path)
    LOGGER.info("Загружено треков из %s: %d", path, len(tracks))
    return tracks


def load_cache(path: Path) -> dict[str, Any]:
    """Загрузить кеш результатов; при отсутствии — пустой."""
    if not path.exists():
        LOGGER.info("Кеш %s не найден, начинаем с нуля", path)
        return {"version": 1, "tracks": {}}
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        LOGGER.warning("Кеш %s повреждён (%s), начинаем с нуля", path, exc)
        return {"version": 1, "tracks": {}}
    if not isinstance(data, dict) or not isinstance(data.get("tracks"), dict):
        LOGGER.warning("Кеш %s имеет неверный формат, начинаем с нуля", path)
        return {"version": 1, "tracks": {}}
    LOGGER.info("Загружен кеш %s: %d записей", path, len(data["tracks"]))
    return data


def atomic_write_text(path: Path, content: str) -> None:
    """Атомарно записать текст: tmp в том же каталоге + fsync + replace."""
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp_path = path.with_name(f".{path.name}.tmp.{os.getpid()}")
    try:
        with tmp_path.open("w", encoding="utf-8", newline="\n") as handle:
            handle.write(content)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(tmp_path, path)
        try:
            dir_fd = os.open(str(path.parent), os.O_RDONLY)
        except OSError:
            dir_fd = None
        if dir_fd is not None:
            try:
                os.fsync(dir_fd)
            finally:
                os.close(dir_fd)
    except BaseException:
        try:
            if tmp_path.exists():
                tmp_path.unlink()
        except OSError:
            pass
        raise


def save_cache(path: Path, cache: dict[str, Any]) -> None:
    """Атомарно сохранить кеш."""
    atomic_write_text(path, json.dumps(cache, ensure_ascii=False, separators=(",", ":")))


def write_lyrics_jsonl(path: Path, records: list[dict[str, Any]]) -> None:
    """Атомарно записать lyrics.jsonl."""
    lines = [json.dumps(record, ensure_ascii=False) for record in records]
    content = "\n".join(lines) + ("\n" if lines else "")
    atomic_write_text(path, content)


def compute_stats(
    selected: list[dict[str, Any]],
    results: dict[str, dict[str, Any]],
    *,
    dry_run: bool = False,
) -> dict[str, Any]:
    """Посчитать статистику по выбранным трекам."""
    by_source: dict[str, int] = {}
    confidence = {"high": 0, "medium": 0, "low": 0}
    found = 0
    missing = 0
    instrumental = 0
    errors = 0
    cached = 0
    fetched = 0
    pending = 0
    for track in selected:
        track_id = str(track.get("id") or "")
        entry = results.get(track_id)
        if entry is None:
            pending += 1
            continue
        if entry.get("from_cache"):
            cached += 1
        else:
            fetched += 1
        status = entry.get("status")
        if status == "found":
            found += 1
            record = entry.get("record") or {}
            source = str(record.get("source") or "unknown")
            by_source[source] = by_source.get(source, 0) + 1
            level = str(record.get("confidence") or "low")
            confidence[level] = confidence.get(level, 0) + 1
        elif status == "instrumental":
            instrumental += 1
        elif status == "error":
            errors += 1
        else:
            missing += 1
    stats: dict[str, Any] = {
        "total": len(selected),
        "found": found,
        "by_source": by_source,
        "confidence": confidence,
        "high": confidence["high"],
        "medium": confidence["medium"],
        "low": confidence["low"],
        "missing": missing,
        "instrumental_missing": instrumental,
        "errors": errors,
        "cached": cached,
        "fetched": fetched,
        "pending": pending,
        "dry_run": dry_run,
    }
    return stats


def log_stats(stats: dict[str, Any]) -> None:
    """Вывести краткую статистику в stderr (без текстов песен)."""
    LOGGER.info(
        "Итог: total=%d found=%d (%s) high=%d medium=%d low=%d "
        "missing=%d instrumental=%d errors=%d cached=%d fetched=%d pending=%d",
        stats["total"],
        stats["found"],
        ", ".join(f"{k}={v}" for k, v in sorted(stats["by_source"].items())) or "нет",
        stats["high"],
        stats["medium"],
        stats["low"],
        stats["missing"],
        stats["instrumental_missing"],
        stats["errors"],
        stats["cached"],
        stats["fetched"],
        stats["pending"],
    )


def apply_lyrics_to_catalog(catalog_path: Path, lyrics_path: Path) -> dict[str, int]:
    """Атомарно добавить/обновить поля `lyrics` и `synced_lyrics` в catalog.jsonl.

    Значения берутся из lyrics.jsonl: `lyrics` (простой текст) и
    `synced_lyrics` (LRC, если non-null непустая строка). null/отсутствие
    synced_lyrics не добавляет поле и не меняет существующее. Строки каталога
    без фактических изменений остаются байт-в-байт; запись атомарная
    (tmp + fsync + os.replace в том же каталоге).
    """
    if not catalog_path.exists():
        raise FileNotFoundError(f"Каталог не найден: {catalog_path}")
    if not lyrics_path.exists():
        raise FileNotFoundError(f"Файл текстов не найден: {lyrics_path}")

    lyrics_map: dict[str, tuple[str | None, str | None]] = {}
    for record in read_jsonl(lyrics_path):
        track_id = record.get("id")
        lyrics = record.get("lyrics")
        synced = record.get("synced_lyrics")
        lyrics_value = lyrics if isinstance(lyrics, str) and lyrics.strip() else None
        synced_value = synced if isinstance(synced, str) and synced.strip() else None
        if isinstance(track_id, str) and (lyrics_value is not None or synced_value is not None):
            lyrics_map[track_id] = (lyrics_value, synced_value)

    raw_lines = catalog_path.read_text(encoding="utf-8").splitlines(keepends=True)
    output_lines: list[str] = []
    updated = 0
    updated_lyrics = 0
    updated_synced = 0
    unchanged = 0
    for raw_line in raw_lines:
        stripped = raw_line.strip()
        if not stripped:
            output_lines.append(raw_line)
            continue
        try:
            item = json.loads(stripped)
        except json.JSONDecodeError:
            output_lines.append(raw_line)
            unchanged += 1
            continue
        if not isinstance(item, dict):
            output_lines.append(raw_line)
            unchanged += 1
            continue
        track_id = item.get("id")
        if isinstance(track_id, str) and track_id in lyrics_map:
            lyrics_value, synced_value = lyrics_map[track_id]
            changed = False
            if lyrics_value is not None and item.get("lyrics") != lyrics_value:
                item["lyrics"] = lyrics_value
                updated_lyrics += 1
                changed = True
            if synced_value is not None and item.get("synced_lyrics") != synced_value:
                item["synced_lyrics"] = synced_value
                updated_synced += 1
                changed = True
            if changed:
                newline = "\n" if raw_line.endswith("\n") else ""
                output_lines.append(json.dumps(item, ensure_ascii=False) + newline)
                updated += 1
            else:
                output_lines.append(raw_line)
                unchanged += 1
        else:
            output_lines.append(raw_line)
            unchanged += 1

    atomic_write_text(catalog_path, "".join(output_lines))
    lyrics_total = sum(1 for lyrics_value, _ in lyrics_map.values() if lyrics_value is not None)
    synced_total = sum(1 for _, synced_value in lyrics_map.values() if synced_value is not None)
    LOGGER.info(
        "Применено текстов к %s: обновлено строк=%d (lyrics=%d, synced_lyrics=%d), "
        "без изменений=%d, в lyrics=%d (lyrics=%d, synced=%d)",
        catalog_path,
        updated,
        updated_lyrics,
        updated_synced,
        unchanged,
        len(lyrics_map),
        lyrics_total,
        synced_total,
    )
    return {
        "updated": updated,
        "updated_lyrics": updated_lyrics,
        "updated_synced": updated_synced,
        "unchanged": unchanged,
        "lyrics_total": lyrics_total,
        "synced_total": synced_total,
    }


def select_tracks(
    tracks: list[dict[str, Any]],
    *,
    only_ids: list[str] | None,
    limit: int | None,
) -> list[dict[str, Any]]:
    """Отфильтровать треки по --only и --limit."""
    selected = tracks
    if only_ids:
        wanted = set(only_ids)
        selected = [
            track
            for track in selected
            if str(track.get("id") or "") in wanted
            or str(track.get("isrc") or "") in wanted
        ]
    if limit is not None:
        selected = selected[: max(0, limit)]
    return selected


def run_fetch(args: argparse.Namespace) -> int:
    """Основной сценарий поиска текстов."""
    catalog_path = Path(args.catalog)
    out_path = Path(args.out)
    cache_path = Path(args.cache)

    tracks = load_catalog(catalog_path)
    selected = select_tracks(tracks, only_ids=args.only, limit=args.limit)
    LOGGER.info("Выбрано треков для обработки: %d из %d", len(selected), len(tracks))

    if args.dry_run:
        cache = load_cache(cache_path)
        results: dict[str, dict[str, Any]] = {}
        for track in selected:
            track_id = str(track.get("id") or "")
            cached_entry = cache["tracks"].get(track_id)
            if isinstance(cached_entry, dict):
                results[track_id] = {**cached_entry, "from_cache": True}
        stats = compute_stats(selected, results, dry_run=True)
        log_stats(stats)
        if args.stats_json == "-" or args.json:
            print(json.dumps(stats, ensure_ascii=False, indent=2))
        elif args.stats_json:
            atomic_write_text(Path(args.stats_json), json.dumps(stats, ensure_ascii=False, indent=2) + "\n")
        return 0

    cache = load_cache(cache_path)
    sleep_fn: Callable[[float], None] = time.sleep
    throttler = Throttler(args.sleep, sleep_fn)
    client = HttpClient(
        throttler=throttler,
        timeout_sec=args.timeout,
        max_attempts=args.max_attempts,
        retry_backoff_sec=args.retry_backoff,
        sleep_fn=sleep_fn,
    )
    lrclib_base = args.lrclib_base or os.environ.get("PONIFY_LRCLIB_BASE", LRCLIB_BASE_DEFAULT)
    lyricsovh_base = args.lyricsovh_base or os.environ.get(
        "PONIFY_LYRICSOVH_BASE", LYRICSOVH_BASE_DEFAULT
    )

    results: dict[str, dict[str, Any]] = {}
    processed_new = 0
    total_to_process = len(selected)
    pending: list[tuple[int, dict[str, Any]]] = []
    for index, track in enumerate(selected, start=1):
        track_id = str(track.get("id") or "")
        cached_entry = cache["tracks"].get(track_id)
        if isinstance(cached_entry, dict) and cached_entry.get("status") in {
            "found",
            "miss",
            "instrumental",
        }:
            results[track_id] = {**cached_entry, "from_cache": True}
            continue
        pending.append((index, track))

    def handle_result(index: int, track: dict[str, Any], entry: dict[str, Any]) -> None:
        nonlocal processed_new
        track_id = str(track.get("id") or "")
        if entry.get("status") != "error":
            cache["tracks"][track_id] = entry
        results[track_id] = {**entry, "from_cache": False}
        processed_new += 1
        if processed_new % 25 == 0:
            save_cache(cache_path, cache)
            LOGGER.info("Кеш сохранён (%d новых треков обработано)", processed_new)
        artists = ", ".join(str(a) for a in (track.get("artists") or []))
        if entry.get("status") == "found":
            record = entry["record"]
            LOGGER.info(
                "[%d/%d] Найдено: %s — %s | источник=%s confidence=%s len=%d",
                index,
                total_to_process,
                artists,
                track.get("title"),
                record.get("source"),
                record.get("confidence"),
                len(str(record.get("lyrics") or "")),
            )
        elif entry.get("status") == "instrumental":
            LOGGER.info("[%d/%d] Instrumental (пропуск)", index, total_to_process)
        elif entry.get("status") == "error":
            LOGGER.warning("[%d/%d] Ошибка: %s", index, total_to_process, entry.get("error"))
        else:
            LOGGER.info("[%d/%d] Текст не найден", index, total_to_process)

    workers = max(1, int(args.workers))
    if workers == 1 or len(pending) <= 1:
        for index, track in pending:
            LOGGER.info(
                "[%d/%d] Ищем текст: %s — %s",
                index,
                total_to_process,
                ", ".join(str(a) for a in (track.get("artists") or [])),
                track.get("title"),
            )
            entry = fetch_track_lyrics(
                track,
                client=client,
                lrclib_base=lrclib_base,
                lyricsovh_base=lyricsovh_base,
            )
            handle_result(index, track, entry)
    else:
        LOGGER.info("Запуск пула из %d потоков (общий троттлинг %.2f с)", workers, args.sleep)
        with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as executor:
            futures = []
            for index, track in pending:
                LOGGER.info(
                    "[%d/%d] В очереди: %s — %s",
                    index,
                    total_to_process,
                    ", ".join(str(a) for a in (track.get("artists") or [])),
                    track.get("title"),
                )
                future = executor.submit(
                    fetch_track_lyrics,
                    track,
                    client=client,
                    lrclib_base=lrclib_base,
                    lyricsovh_base=lyricsovh_base,
                )
                futures.append((index, track, future))
            for index, track, future in futures:
                handle_result(index, track, future.result())

    save_cache(cache_path, cache)

    output_records: list[dict[str, Any]] = []
    for track in selected:
        track_id = str(track.get("id") or "")
        entry = results.get(track_id)
        if entry and entry.get("status") == "found":
            record = dict(entry.get("record") or {})
            output_records.append(record)
    write_lyrics_jsonl(out_path, output_records)
    LOGGER.info("Записано найденных текстов в %s: %d", out_path, len(output_records))

    stats = compute_stats(selected, results)
    log_stats(stats)
    if args.stats_json == "-" or args.json:
        print(json.dumps(stats, ensure_ascii=False, indent=2))
    elif args.stats_json:
        atomic_write_text(
            Path(args.stats_json),
            json.dumps(stats, ensure_ascii=False, indent=2) + "\n",
        )
    return 0


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--catalog", type=Path, default=DEFAULT_CATALOG, help="Путь к catalog.jsonl")
    parser.add_argument("--out", type=Path, default=DEFAULT_OUT, help="Путь к lyrics.jsonl")
    parser.add_argument(
        "--cache",
        type=Path,
        default=DEFAULT_CACHE,
        help="Путь к JSON-кешу результатов",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Ничего не запрашивать и не писать, только показать статистику",
    )
    parser.add_argument("--limit", type=int, default=None, help="Обработать только первые N треков")
    parser.add_argument(
        "--sleep",
        type=float,
        default=1.0,
        help="Пауза между сетевыми запросами, с (по умолчанию 1.0)",
    )
    parser.add_argument(
        "--stats-json",
        nargs="?",
        const="-",
        default=None,
        metavar="PATH",
        help="Вывести статистику в JSON (в stdout или в файл PATH)",
    )
    parser.add_argument("--json", action="store_true", help="Вывести статистику в JSON в stdout")
    parser.add_argument(
        "--apply",
        action="store_true",
        help="Атомарно применить lyrics и synced_lyrics из --out к --catalog",
    )
    parser.add_argument(
        "--only",
        action="append",
        default=None,
        metavar="TRACK_ID",
        help="Обработать только указанный track_id/ISRC (можно повторять)",
    )
    parser.add_argument(
        "--lrclib-base",
        default=None,
        help="Базовый URL LRCLIB (по умолчанию https://lrclib.net)",
    )
    parser.add_argument(
        "--lyricsovh-base",
        default=None,
        help="Базовый URL lyrics.ovh (по умолчанию https://api.lyrics.ovh)",
    )
    parser.add_argument(
        "--timeout",
        type=float,
        default=HTTP_TIMEOUT_SEC,
        help="Таймаут HTTP-запроса, с",
    )
    parser.add_argument(
        "--max-attempts",
        type=int,
        default=MAX_ATTEMPTS,
        help="Максимум попыток на запрос",
    )
    parser.add_argument(
        "--retry-backoff",
        type=float,
        default=RETRY_BACKOFF_SEC,
        help="Базовая задержка backoff при 429/5xx, с",
    )
    parser.add_argument(
        "--workers",
        type=int,
        default=1,
        help="Число параллельных потоков (общий троттлинг --sleep; по умолчанию 1)",
    )
    parser.add_argument("-v", "--verbose", action="store_true", help="Подробные логи")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    logging.basicConfig(
        level=logging.DEBUG if args.verbose else logging.INFO,
        format="%(asctime)s %(levelname)s %(name)s: %(message)s",
        stream=sys.stderr,
    )
    try:
        if args.apply:
            if args.dry_run:
                LOGGER.error("--apply нельзя сочетать с --dry-run")
                return 2
            stats = apply_lyrics_to_catalog(Path(args.catalog), Path(args.out))
            if args.stats_json == "-" or args.json:
                print(json.dumps(stats, ensure_ascii=False, indent=2))
            elif args.stats_json:
                atomic_write_text(
                    Path(args.stats_json), json.dumps(stats, ensure_ascii=False, indent=2) + "\n"
                )
            return 0
        return run_fetch(args)
    except FileNotFoundError as exc:
        LOGGER.error("%s", exc)
        return 2
    except KeyboardInterrupt:
        LOGGER.warning("Прервано пользователем")
        return 130


if __name__ == "__main__":
    raise SystemExit(main())
