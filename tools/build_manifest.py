#!/usr/bin/env python3
"""Построение снимка манифеста и стартового батча add-операций из catalog.jsonl.

Выход:
  * manifest-snapshot.jsonl — канонический снимок треков для сервера;
  * initial-ops.json — детерминированный батч операций {"add": {...}}
    для POST /v1/ops (device_id=seed, фиксированные op_id и HLC-ts).
"""

from __future__ import annotations

import argparse
import base64
import binascii
import json
import logging
import os
import re
import sys
import tempfile
import unicodedata
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Iterable, Mapping
from urllib.parse import urlsplit, urlunsplit

LOGGER = logging.getLogger("ponify.build_manifest")

DEFAULT_CATALOG = Path(__file__).resolve().parent.parent / "catalog.jsonl"
DEFAULT_SOURCES = Path(__file__).resolve().parent.parent / "sources" / "sources.jsonl"
DEFAULT_OUT_DIR = Path(__file__).resolve().parent.parent
DEFAULT_EXT = ".flac"
DEFAULT_SEED_TS = "2026-12-29T00:00:00.000Z"
SEED_DEVICE_ID = "seed"
MAX_COMPONENT_BYTES = 255
MAX_OPS_PER_BATCH = 500
MAX_BATCH_BYTES = 1048576  # 1 MiB — серверный лимит тела POST /v1/ops
MAX_ALT_SOURCES = 64
MAX_ALT_SOURCES_BYTES = 65536
MAX_RECIPE_BYTES = 65536  # серверный лимит размера одного source/alt_sources рецепта

# Подстроки, запрещённые в ключах source/alt_sources (как server/internal/protocol/types.go).
SECRET_KEY_PARTS = ("cookie", "token", "authorization", "password", "secret", "session", "arl")
YOUTUBE_VIDEO_ID_RE = re.compile(r"^[A-Za-z0-9_-]{11}$")
_YT_QUERY_URL_RE = re.compile(r"(?i)(?:https?://|magnet:|www\.)")
_YT_QUERY_PARAM_RE = re.compile(r"(?i)(?:^|[?&\s])([a-z0-9_.-]+)\s*=")
_YT_QUERY_SECRET_ASSIGN_RE = re.compile(
    r"(?i)(?:^|[\s?&,;])(?:[a-z0-9_.-]*(?:cookie|token|authorization|password|secret|session|arl)"
    r"[a-z0-9_.-]*)\s*[:=]"
)
# Строгий allowlist полей канонических рецептов (RecipeDto/Recipe).
RECIPE_FIELDS: dict[str, tuple[str, ...]] = {
    "torrent": ("type", "infohash", "magnet", "url", "files", "quality"),
    "youtube": ("type", "video_id", "url", "query", "quality"),
    "soundcloud": ("type", "url", "query", "quality"),
    "soulseek": ("type", "query", "quality"),
    "http": ("type", "url"),
}
YOUTUBE_LOSSLESS_CODECS = {
    "flac", "alac", "wav", "wave", "aiff", "aif", "ape", "wv", "wavpack",
}
YOUTUBE_LOSSY_CODECS = {"opus", "mp3", "aac", "m4a", "vorbis", "ogg"}

SourceMapping = dict[str, tuple[dict[str, Any] | None, list[dict[str, Any]]]]

_CONTROL_CATEGORIES = {"Cc", "Cf"}
_WHITESPACE_RE = re.compile(r"\s+")
_EXT_CLEAN_RE = re.compile(r"[^a-z0-9]+")
MAX_EXT_BYTES = 16
FORMAT_EXT_MAP = {
    "vorbis": "ogg",
    "ogg": "ogg",
    "oga": "ogg",
    "opus": "opus",
    "flac": "flac",
    "mp3": "mp3",
    "mpeg": "mp3",
    "mpga": "mp3",
    "aac": "aac",
    "m4a": "m4a",
    "mp4": "m4a",
    "wav": "wav",
    "pcm_s16le": "wav",
    "pcm_s24le": "wav",
    "pcm_s32le": "wav",
    "aiff": "aiff",
    "alac": "m4a",
    "ape": "ape",
    "wv": "wv",
}


def truncate_utf8(text: str, max_bytes: int) -> str:
    """Обрезать строку по границе символа так, чтобы UTF-8 был не длиннее max_bytes."""
    if max_bytes <= 0:
        return ""
    if len(text.encode("utf-8")) <= max_bytes:
        return text
    total = 0
    result: list[str] = []
    for char in text:
        char_len = len(char.encode("utf-8"))
        if total + char_len > max_bytes:
            break
        result.append(char)
        total += char_len
    return "".join(result)


def sanitize_component(value: Any, *, fallback: str = "_", max_bytes: int = MAX_COMPONENT_BYTES) -> str:
    """Нормализовать компонент пути: NFC, без / \\ и управляющих символов, <=255 байт.

    * Unicode приводится к NFC.
    * Категории Cc/Cf (управляющие и форматные символы) заменяются на '_'.
    * Слэши обоих видов заменяются на '_', чтобы исключить вложенность и traversal.
    * Пробелы схлопываются, крайние пробелы и точки обрезаются ('.' и '..' запрещены).
    * Длина в UTF-8 ограничивается max_bytes (по умолчанию 255).
    """
    if value is None:
        raw = ""
    else:
        raw = str(value)
    normalized = unicodedata.normalize("NFC", raw)
    chars: list[str] = []
    for char in normalized:
        if char in {"/", "\\"} or unicodedata.category(char) in _CONTROL_CATEGORIES:
            chars.append("_")
        else:
            chars.append(char)
    cleaned = _WHITESPACE_RE.sub(" ", "".join(chars)).strip()
    cleaned = cleaned.strip(" .")
    if not cleaned or cleaned in {".", ".."}:
        cleaned = fallback.strip(" .") or "_"
    cleaned = truncate_utf8(cleaned, max_bytes)
    cleaned = cleaned.strip(" .")
    if not cleaned:
        cleaned = truncate_utf8(fallback.strip(" .") or "_", max_bytes) or "_"
    return cleaned


def format_track_no(value: Any) -> str:
    """Преобразовать номер трека к виду '01', '02', ...; отсутствие -> '00'."""
    if value is None:
        return "00"
    if isinstance(value, bool):
        return "00"
    if isinstance(value, int):
        return f"{value:02d}" if value > 0 else "00"
    text = str(value).strip()
    if not text:
        return "00"
    try:
        number = int(text)
    except ValueError:
        safe = sanitize_component(text, fallback="00", max_bytes=8)
        return safe if safe else "00"
    return f"{number:02d}" if number > 0 else "00"


def sanitize_extension(value: Any, *, default: str = "flac") -> str:
    """Санитизировать расширение/формат файла: lowercase, только [a-z0-9], <=16 байт.

    Маппинг: vorbis -> ogg, mpeg -> mp3, mp4 -> m4a и т.п.
    На выходе всегда строка с ведущей точкой (например '.flac').
    """
    raw = "" if value is None else str(value)
    key = unicodedata.normalize("NFC", raw).strip().lower().lstrip(".")
    key = FORMAT_EXT_MAP.get(key, key)
    key = _EXT_CLEAN_RE.sub("", key)
    key = truncate_utf8(key, MAX_EXT_BYTES)
    if not key:
        fallback_key = FORMAT_EXT_MAP.get(default.strip().lower().lstrip("."), default.strip().lower().lstrip("."))
        fallback_key = _EXT_CLEAN_RE.sub("", fallback_key)
        key = truncate_utf8(fallback_key, MAX_EXT_BYTES) or "flac"
    return "." + key


def extension_for_record(catalog_record: dict[str, Any], default_ext: str = DEFAULT_EXT) -> str:
    """Выбрать расширение по полю format записи (с санитизацией), иначе default_ext."""
    fmt = catalog_record.get("format")
    if fmt:
        return sanitize_extension(fmt, default=sanitize_extension(default_ext))
    return sanitize_extension(default_ext)


def build_filename(number: str, title: str, ext: str, max_bytes: int = MAX_COMPONENT_BYTES) -> str:
    """Собрать имя файла '<NN> - <Title><ext>' не длиннее max_bytes байт UTF-8.

    Расширение и префикс при необходимости укорачиваются; если места меньше
    одного байта на заголовок, поднимается ValueError (цикла нет).
    """
    if max_bytes < 1:
        raise ValueError(f"max_bytes должен быть >= 1, получено {max_bytes}")
    safe_ext = sanitize_extension(ext)
    prefix = f"{number} - "

    # Сначала гарантируем место под расширение + хотя бы 1 байт заголовка.
    if len(prefix.encode("utf-8")) + len(safe_ext.encode("utf-8")) + 1 > max_bytes:
        ext_body = safe_ext.lstrip(".")
        max_ext_body = max_bytes - len(prefix.encode("utf-8")) - 1 - 1
        if max_ext_body >= 1:
            safe_ext = "." + truncate_utf8(ext_body, max_ext_body)
        else:
            safe_ext = ""
        if len(prefix.encode("utf-8")) + len(safe_ext.encode("utf-8")) + 1 > max_bytes:
            allowed_prefix = max_bytes - len(safe_ext.encode("utf-8")) - 1
            prefix = truncate_utf8(prefix, max(allowed_prefix, 0))
            if len(prefix.encode("utf-8")) + len(safe_ext.encode("utf-8")) + 1 > max_bytes:
                raise ValueError(
                    f"max_bytes={max_bytes} слишком мал для имени файла (prefix/ext не помещаются)"
                )

    available = max_bytes - len(prefix.encode("utf-8")) - len(safe_ext.encode("utf-8"))
    always = max(available, 1)
    safe_title = sanitize_component(title, fallback="Untitled", max_bytes=always)
    title_part = truncate_utf8(safe_title, available).strip(" .")
    if not title_part:
        title_part = truncate_utf8("_", available) or "_"
    name = f"{prefix}{title_part}{safe_ext}"
    if len(name.encode("utf-8")) > max_bytes:
        raise ValueError(f"Не удалось собрать имя файла в {max_bytes} байт")
    return name


def uniquify_filename(base_name: str, suffix_index: int, max_bytes: int = MAX_COMPONENT_BYTES) -> str:
    """Добавить суффикс ' (N)' перед расширением, сохранив лимит байт."""
    if max_bytes < 1:
        raise ValueError(f"max_bytes должен быть >= 1, получено {max_bytes}")
    stem, dot, ext_raw = base_name.rpartition(".")
    if not dot:
        stem, ext = base_name, ""
    else:
        ext = sanitize_extension(ext_raw)

    suffix_raw = f" ({suffix_index})"
    max_suffix_bytes = max_bytes - len(ext.encode("utf-8")) - 1
    if max_suffix_bytes < 1:
        ext_body = ext.lstrip(".")
        max_ext_body = max(max_bytes - 1 - 1, 0)
        ext = ("." + truncate_utf8(ext_body, max_ext_body)) if max_ext_body >= 1 else ""
        max_suffix_bytes = max(max_bytes - len(ext.encode("utf-8")) - 1, 1)
    suffix = truncate_utf8(suffix_raw, max_suffix_bytes)
    available = max_bytes - len(suffix.encode("utf-8")) - len(ext.encode("utf-8"))
    if available < 1:
        raise ValueError(f"max_bytes={max_bytes} слишком мал для суффикса")
    stem_part = truncate_utf8(stem, available).rstrip(" .") or "_"
    if len(stem_part.encode("utf-8")) > available:
        stem_part = "_"
    result = f"{stem_part}{suffix}{ext}"
    if len(result.encode("utf-8")) > max_bytes:
        raise ValueError(f"Имя файла с суффиксом превышает {max_bytes} байт")
    return result


def build_track_path(
    catalog_record: dict[str, Any],
    used_paths: set[str],
    *,
    ext: str = DEFAULT_EXT,
) -> str:
    """Построить безопасный относительный POSIX-путь 'Artist/Album/NN - Title.ext'.

    used_paths содержит casefold-ключи уже занятых путей и пополняется новым путём.
    При коллизии (в т.ч. без учёта регистра) добавляется суффикс ' (2)', ' (3)', ...
    """
    artists = catalog_record.get("artists") or []
    raw_artist = catalog_record.get("album_artist") or (artists[0] if artists else "") or "Unknown Artist"
    artist = sanitize_component(raw_artist, fallback="Unknown Artist")
    album = sanitize_component(catalog_record.get("album") or "Unknown Album", fallback="Unknown Album")
    title = catalog_record.get("title") or "Untitled"
    number = format_track_no(catalog_record.get("track_no"))
    chosen_ext = extension_for_record(catalog_record, ext)

    base_name = build_filename(number, title, chosen_ext)
    candidate = f"{artist}/{album}/{base_name}"
    if candidate.casefold() in used_paths:
        index = 2
        while True:
            alt_name = uniquify_filename(base_name, index)
            candidate = f"{artist}/{album}/{alt_name}"
            if candidate.casefold() not in used_paths:
                break
            index += 1
    used_paths.add(candidate.casefold())
    LOGGER.debug("Путь трека %s -> %s", catalog_record.get("id"), candidate)
    return candidate


def convert_aliases(catalog_record: dict[str, Any]) -> list[dict[str, Any]]:
    """Преобразовать алиасы каталога в каноническую схему (как catalog.go/§3).

    Соответствие серверному импорту каталога: track_uri -> spotify_uri,
    context -> contexts:[context], плюс spotify_track_id, title, artists,
    album, duration_ms. Одинаковые spotify_uri сливаются в порядке массива:
    более поздние не-null скаляры и непустой artists побеждают, contexts —
    union+sort. Итог сортируется по spotify_uri, дублей нет.
    """
    merged: dict[str, dict[str, Any]] = {}
    scalar_fields = ("spotify_track_id", "title", "album", "duration_ms", "top_rank")
    for alias in catalog_record.get("aliases") or []:
        uri = alias.get("track_uri") or alias.get("spotify_uri") or ""
        raw_contexts = alias.get("contexts")
        if isinstance(raw_contexts, list):
            contexts = {str(context) for context in raw_contexts if context}
        else:
            context = alias.get("context")
            contexts = {str(context)} if context else set()
        incoming = {
            "spotify_track_id": alias.get("spotify_track_id"),
            "title": alias.get("title"),
            "artists": list(alias.get("artists") or []),
            "album": alias.get("album"),
            "duration_ms": alias.get("duration_ms"),
            "top_rank": alias.get("top_rank"),
        }
        existing = merged.get(uri)
        if existing is None:
            merged[uri] = {
                "spotify_uri": uri,
                "spotify_track_id": incoming["spotify_track_id"],
                "title": incoming["title"],
                "artists": list(incoming["artists"]),
                "album": incoming["album"],
                "duration_ms": incoming["duration_ms"],
                "contexts": sorted(contexts),
                "top_rank": incoming["top_rank"],
            }
            continue
        for field in scalar_fields:
            if incoming[field] is not None:
                existing[field] = incoming[field]
        if incoming["artists"]:
            existing["artists"] = list(incoming["artists"])
        existing["contexts"] = sorted(set(existing["contexts"]) | contexts)
    return [merged[uri] for uri in sorted(merged)]


def canonical_json(value: Any) -> str:
    """Канонический JSON для дедупликации и сортировки alt_sources.

    Ключи сортируются лексикографически, пробелов нет; символы <, >, & и
    U+2028/U+2029 экранируются как в Go encoding/json (json.Marshal), чтобы
    порядок совпадал с серверной канонизацией.
    """
    text = json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
    return (
        text.replace("<", "\\u003c")
        .replace(">", "\\u003e")
        .replace("&", "\\u0026")
        .replace("\u2028", "\\u2028")
        .replace("\u2029", "\\u2029")
    )


def new_sources_stats() -> dict[str, int]:
    """Счётчики маппинга источников (без имён/значений секретов)."""
    return {
        "forbidden_keys_dropped": 0,
        "source_from_best": 0,
        "source_from_fallback": 0,
        "alt_sources_truncated": 0,
        "recipes_too_large": 0,
        "input_rows": 0,
    }


def strip_forbidden_keys(value: Any, stats: dict[str, int], *, depth: int = 0) -> Any:
    """Рекурсивно удалить ключи рецептов с запрещёнными подстроками.

    Проверка регистронезависимая, по подстроке (как checkNoSecretKeys на
    сервере): cookie, token, authorization, password, secret, session, arl.
    Возвращает копию без этих ключей; счётчик пополняется без значений.
    """
    if depth > 32:
        raise ValueError("слишком глубокая вложенность объекта рецепта")
    if isinstance(value, dict):
        cleaned: dict[str, Any] = {}
        for key, item in value.items():
            key_text = str(key)
            lowered = key_text.lower()
            if any(part in lowered for part in SECRET_KEY_PARTS):
                stats["forbidden_keys_dropped"] = stats.get("forbidden_keys_dropped", 0) + 1
                LOGGER.debug("Отброшен запрещённый ключ рецепта (значение не логируется)")
                continue
            cleaned[key_text] = strip_forbidden_keys(item, stats, depth=depth + 1)
        return cleaned
    if isinstance(value, list):
        return [strip_forbidden_keys(item, stats, depth=depth + 1) for item in value]
    return value


def _clean_opt_str(value: Any) -> str | None:
    if not isinstance(value, str):
        return None
    text = value.strip()
    return text or None


def _clean_str_list(value: Any) -> list[str]:
    if not isinstance(value, list):
        return []
    result: list[str] = []
    for item in value:
        if isinstance(item, str) and item.strip():
            result.append(item.strip())
    return result


def normalize_youtube_quality(raw: Any) -> str | None:
    """Привести quality youtube к каноническому lossy-виду (как parseQuality Go).

    Разделители кодека/чисел — '_', '-', пробел (FieldsFunc в youtube.go);
    берётся первый числовой битрейт 1..1024 ("opus_128_160" -> "opus_128",
    "opus_128k" и "opus 128" -> "opus_128"); 0 даёт кодек без битрейта,
    вне диапазона — пропускается. Числовое quality ("192K", "0") сохраняет
    вид Go ("128" -> "128K", "999" -> как есть). Lossless/неизвестный кодек
    и отрицательные значения опускаются.
    """
    text = _clean_opt_str(raw)
    if text is None:
        return None
    q = text.lower()
    if q.startswith("-") or re.search(r"(^|[_-])-\s*\d", q):
        return None
    numeric = re.fullmatch(r"(\d+)(k?)", q)
    if numeric:
        value = int(numeric.group(1))
        if numeric.group(2):
            return f"{value}K"
        if value == 0:
            return "0"
        if value <= 512:
            return f"{value}K"
        return text.strip()
    core = re.split(r"[;(,]", q, maxsplit=1)[0]
    parts = [part for part in re.split(r"[_\-\s]+", core) if part]
    if not parts:
        return None
    codec = parts[0]
    if codec in YOUTUBE_LOSSLESS_CODECS or codec not in YOUTUBE_LOSSY_CODECS:
        return None
    for part in parts[1:]:
        candidate = part[:-1] if part.endswith("k") else part
        if not candidate.isdigit():
            continue
        bitrate = int(candidate)
        if bitrate == 0:
            return codec
        if 1 <= bitrate <= 1024:
            return f"{codec}_{bitrate}"
    return codec


def normalize_torrent_quality(raw: Any) -> str | None:
    """Нормализовать quality торрента (исполнитель torrent quality не валидирует).

    Берётся первый токен до пробела/скобки/точки с запятой: "mp3_320",
    "mp3_vbr0", "flac_16_44100" и т.п. "unknown ..." опускается.
    """
    text = _clean_opt_str(raw)
    if text is None:
        return None
    token = re.split(r"[\s(;,]", text.lower(), maxsplit=1)[0].strip(".")
    if not token or token == "unknown":
        return None
    if re.fullmatch(r"[a-z0-9][a-z0-9_+.-]{0,31}", token):
        return token
    return None


_HEX40_RE = re.compile(r"^[0-9a-f]{40}$")
_B32_RE = re.compile(r"^[a-z2-7]{32}$")


def normalize_infohash(raw: Any) -> str | None:
    """Привести infohash к 40 hex lowercase (hex40 или base32-32)."""
    text = _clean_opt_str(raw)
    if text is None:
        return None
    lowered = text.lower()
    if _HEX40_RE.fullmatch(lowered):
        return lowered
    if _B32_RE.fullmatch(lowered):
        try:
            decoded = base64.b32decode(lowered.upper())
        except (ValueError, binascii.Error):
            return None
        if len(decoded) == 20:
            return decoded.hex()
    return None


def magnet_infohash(magnet: Any) -> str | None:
    """Извлечь infohash из magnet-ссылки xt=urn:btih:... (hex/base32)."""
    text = _clean_opt_str(magnet)
    if text is None or not text.lower().startswith("magnet:?"):
        return None
    query = text.split("?", 1)[1]
    for item in query.split("&"):
        key, _, value = item.partition("=")
        if key.lower() == "xt" and value.lower().startswith("urn:btih:"):
            return normalize_infohash(value[len("urn:btih:"):])
    return None


def canonical_http_url(raw: Any) -> str | None:
    """Канонический http(s)-URL без userinfo/query/fragment (секретов)."""
    text = _clean_opt_str(raw)
    if text is None:
        return None
    try:
        parts = urlsplit(text)
        scheme = parts.scheme.lower()
        host = parts.hostname
        port = parts.port
    except ValueError:
        return None
    if scheme not in {"http", "https"} or not host:
        return None
    netloc = host
    if ":" in host and not host.startswith("["):
        netloc = f"[{host}]"
    if port is not None:
        netloc = f"{netloc}:{port}"
    return urlunsplit((scheme, netloc, parts.path, "", ""))


def build_torrent_recipe(candidate: dict[str, Any]) -> dict[str, Any] | None:
    """Канонический torrent-рецепт из кандидата sources.jsonl или None."""
    if candidate.get("type") != "torrent":
        return None
    if candidate.get("found") is not True or candidate.get("search_only") is True:
        return None
    infohash = (
        normalize_infohash(candidate.get("infohash"))
        or magnet_infohash(candidate.get("magnet"))
        or magnet_infohash(candidate.get("url"))
    )
    if infohash is None:
        return None
    recipe: dict[str, Any] = {"type": "torrent", "infohash": infohash}
    raw_magnet = _clean_opt_str(candidate.get("magnet"))
    if raw_magnet is not None:
        recipe["magnet"] = f"magnet:?xt=urn:btih:{infohash}"
    raw_url = _clean_opt_str(candidate.get("url"))
    if raw_url is not None:
        if raw_url.lower().startswith("magnet:"):
            recipe["url"] = f"magnet:?xt=urn:btih:{infohash}"
        else:
            url = canonical_http_url(raw_url)
            if url is not None:
                recipe["url"] = url
    files = _clean_str_list(candidate.get("files"))
    if files:
        recipe["files"] = files
    quality = normalize_torrent_quality(candidate.get("quality"))
    if quality is not None:
        recipe["quality"] = quality
    return recipe


def sanitize_youtube_query(raw: Any) -> str | None:
    """Очистить search-query youtube от URL/URL-параметров (и секретов в них)."""
    text = _clean_opt_str(raw)
    if text is None:
        return None
    if _YT_QUERY_URL_RE.search(text):
        return None
    if _YT_QUERY_PARAM_RE.search(text):
        return None
    if _YT_QUERY_SECRET_ASSIGN_RE.search(text):
        return None
    return text


def build_youtube_recipe(candidate: dict[str, Any]) -> dict[str, Any] | None:
    """Канонический youtube-рецепт только для verified+found кандидата.

    video_id обязан совпадать с ^[A-Za-z0-9_-]{11}$; url всегда собирается
    канонически https://www.youtube.com/watch?v=<video_id> (без userinfo,
    лишних query/fragment); query с URL/URL-параметрами/секретами опускается.
    """
    if candidate.get("type") != "youtube":
        return None
    if candidate.get("verified") is not True or candidate.get("found") is not True:
        return None
    if candidate.get("search_only") is True:
        return None
    video_id = _clean_opt_str(candidate.get("video_id"))
    if video_id is None or not YOUTUBE_VIDEO_ID_RE.fullmatch(video_id):
        return None
    recipe: dict[str, Any] = {
        "type": "youtube",
        "video_id": video_id,
        "url": f"https://www.youtube.com/watch?v={video_id}",
    }
    query = sanitize_youtube_query(candidate.get("query"))
    if query is not None:
        recipe["query"] = query
    quality = normalize_youtube_quality(candidate.get("quality"))
    if quality is not None:
        recipe["quality"] = quality
    return recipe


def build_soulseek_recipe(query: Any) -> dict[str, Any] | None:
    """Канонический soulseek-рецепт: query + quality=flac."""
    query_text = _clean_opt_str(query)
    if query_text is None:
        return None
    return {"type": "soulseek", "query": query_text, "quality": "flac"}


def build_http_recipe(candidate: dict[str, Any]) -> dict[str, Any] | None:
    """Канонический http-рецепт (только type и канонический url)."""
    if candidate.get("type") != "http":
        return None
    url = canonical_http_url(candidate.get("url"))
    if url is None:
        return None
    return {"type": "http", "url": url}


def recipe_from_best_candidate(candidate: dict[str, Any]) -> dict[str, Any] | None:
    """Рецепт из best_candidate, если его тип поддерживается исполнителями."""
    kind = candidate.get("type")
    if kind == "youtube":
        return build_youtube_recipe(candidate)
    if kind == "torrent":
        return build_torrent_recipe(candidate)
    if kind == "soulseek":
        return build_soulseek_recipe(candidate.get("query"))
    if kind == "http":
        return build_http_recipe(candidate)
    return None


def recipe_fits_server_limit(recipe: dict[str, Any]) -> bool:
    """Уложиться ли канонический JSON рецепта в серверный лимит 65536 байт."""
    return len(canonical_json(recipe).encode("utf-8")) <= MAX_RECIPE_BYTES


def _fallback_query_metadata(
    source_row: dict[str, Any],
    fallback_meta: Mapping[str, Any] | None,
) -> tuple[list[str], str]:
    artists = source_row.get("artists")
    if not isinstance(artists, list) or not artists:
        artists = (fallback_meta or {}).get("artists") or []
    title = source_row.get("title") or (fallback_meta or {}).get("title") or ""
    return [str(item) for item in artists if isinstance(item, str)], str(title)


def map_track_sources(
    source_row: dict[str, Any],
    *,
    stats: dict[str, int],
    fallback_meta: Mapping[str, Any] | None = None,
) -> tuple[dict[str, Any] | None, list[dict[str, Any]]]:
    """Построить канонические (source, alt_sources) для одного трека.

    source: best_candidate, если его тип поддержан (youtube verified/found,
    torrent found/search_only!=true+infohash/magnet, soulseek query, http url);
    иначе первый verified youtube из candidates, затем первый torrent. Рецепты
    больше 65536 байт не выбираются.
    alt_sources: остальные пригодные torrent/youtube-кандидаты + soulseek
    с quality=flac, дедуп и сортировка по каноническому JSON. Одинаковые
    best_candidate/candidates обрабатываются один раз (счётчик секретов не
    удваивается).
    """
    best_raw = source_row.get("best_candidate")
    raw_candidate_dicts: list[dict[str, Any]] = []
    if isinstance(best_raw, dict):
        raw_candidate_dicts.append(best_raw)
    raw_candidates = source_row.get("candidates")
    if isinstance(raw_candidates, list):
        raw_candidate_dicts.extend(
            item for item in raw_candidates if isinstance(item, dict)
        )
    # Дедуп сырых кандидатов по каноническому JSON (best vs candidates и
    # повторы внутри candidates), затем рекурсивная зачистка запрещённых ключей.
    unique_raw: list[dict[str, Any]] = []
    seen_raw_keys: set[str] = set()
    for raw_candidate in raw_candidate_dicts:
        raw_key = canonical_json(raw_candidate)
        if raw_key in seen_raw_keys:
            continue
        seen_raw_keys.add(raw_key)
        unique_raw.append(raw_candidate)
    sanitized = [strip_forbidden_keys(item, stats) for item in unique_raw]
    sanitized = [item for item in sanitized if isinstance(item, dict)]
    if isinstance(best_raw, dict) and sanitized:
        best: dict[str, Any] | None = sanitized[0]
        candidates = sanitized[1:]
    else:
        best = None
        candidates = sanitized

    # Порядок кандидатов не должен влиять на результат: обрабатываем их в
    # порядке канонического JSON (детерминированный первый победитель).
    ordered_candidates = sorted(candidates, key=canonical_json)
    too_large_keys: set[str] = set()

    def recipe_size_ok(recipe: dict[str, Any]) -> bool:
        key = canonical_json(recipe)
        if len(key.encode("utf-8")) <= MAX_RECIPE_BYTES:
            return True
        if key not in too_large_keys:
            too_large_keys.add(key)
            stats["recipes_too_large"] = stats.get("recipes_too_large", 0) + 1
        return False

    source: dict[str, Any] | None = None
    if best is not None:
        best_recipe = recipe_from_best_candidate(best)
        if best_recipe is not None and recipe_size_ok(best_recipe):
            source = best_recipe
            stats["source_from_best"] = stats.get("source_from_best", 0) + 1
    if source is None:
        for candidate in ordered_candidates:
            if candidate.get("type") == "youtube":
                recipe = build_youtube_recipe(candidate)
                if recipe is not None and recipe_size_ok(recipe):
                    source = recipe
                    break
        if source is None:
            for candidate in ordered_candidates:
                if candidate.get("type") == "torrent":
                    recipe = build_torrent_recipe(candidate)
                    if recipe is not None and recipe_size_ok(recipe):
                        source = recipe
                        break
        if source is not None:
            stats["source_from_fallback"] = stats.get("source_from_fallback", 0) + 1

    source_key = canonical_json(source) if source is not None else None
    alts_by_key: dict[str, dict[str, Any]] = {}
    yt_video_ids: set[str] = set()
    yt_urls: set[str] = set()
    if source is not None and source.get("type") == "youtube":
        if source.get("video_id"):
            yt_video_ids.add(str(source["video_id"]))
        if source.get("url"):
            yt_urls.add(str(source["url"]))

    def add_alt(recipe: dict[str, Any] | None) -> None:
        if recipe is None:
            return
        key = canonical_json(recipe)
        if key == source_key or key in alts_by_key:
            return
        if not recipe_size_ok(recipe):
            return
        if recipe.get("type") == "youtube":
            video_id = recipe.get("video_id")
            url = recipe.get("url")
            if (isinstance(video_id, str) and video_id in yt_video_ids) or (
                isinstance(url, str) and url in yt_urls
            ):
                return
            if isinstance(video_id, str):
                yt_video_ids.add(video_id)
            if isinstance(url, str):
                yt_urls.add(url)
        alts_by_key[key] = recipe

    all_candidates = ([best] if best is not None else []) + ordered_candidates
    for candidate in all_candidates:
        kind = candidate.get("type")
        if kind == "youtube":
            add_alt(build_youtube_recipe(candidate))
        elif kind == "torrent":
            add_alt(build_torrent_recipe(candidate))

    soulseek_query: str | None = None
    for candidate in ordered_candidates:
        if candidate.get("type") == "soulseek":
            query = _clean_opt_str(candidate.get("query"))
            if query is not None:
                soulseek_query = query
                break
    if soulseek_query is None:
        artists, title = _fallback_query_metadata(source_row, fallback_meta)
        parts = [artists[0].strip()] if artists and artists[0].strip() else []
        if title.strip():
            parts.append(title.strip())
        if parts:
            soulseek_query = " ".join(parts)
    add_alt(build_soulseek_recipe(soulseek_query))

    fitted: list[dict[str, Any]] = []
    total_bytes = 0
    for key in sorted(alts_by_key):
        recipe = alts_by_key[key]
        size = len(key.encode("utf-8"))
        if len(fitted) >= MAX_ALT_SOURCES or total_bytes + size > MAX_ALT_SOURCES_BYTES:
            stats["alt_sources_truncated"] = stats.get("alt_sources_truncated", 0) + 1
            continue
        fitted.append(recipe)
        total_bytes += size
    return source, fitted


def load_sources(path: Path) -> list[dict[str, Any]]:
    """Прочитать sources.jsonl (одна JSON-строка на трек)."""
    rows: list[dict[str, Any]] = []
    with path.open("r", encoding="utf-8") as handle:
        for line_no, line in enumerate(handle, start=1):
            stripped = line.strip()
            if not stripped:
                continue
            try:
                row = json.loads(stripped)
            except json.JSONDecodeError as exc:
                raise ValueError(f"Некорректный JSON в {path}:{line_no}: {exc}") from exc
            if not isinstance(row, dict):
                raise ValueError(f"Строка {path}:{line_no} должна быть JSON-объектом")
            rows.append(row)
    LOGGER.info("Прочитано записей источников: %d из %s", len(rows), path)
    return rows


def build_track_sources(
    source_rows: Iterable[dict[str, Any]],
    *,
    catalog_by_id: Mapping[str, dict[str, Any]] | None = None,
    allowed_ids: set[str] | None = None,
) -> tuple[SourceMapping, dict[str, int]]:
    """Построить отображение id трека -> (source, alt_sources) и статистику.

    allowed_ids (например, треки после --limit) ограничивает маппинг и счётчики
    input_rows/source_from_best/source_from_fallback выбранным набором; дубли id
    по-прежнему проверяются по всему файлу источников.
    """
    stats = new_sources_stats()
    mapping: SourceMapping = {}
    seen_ids: set[str] = set()
    skipped_rows = 0
    for row in source_rows:
        row_id = row.get("id")
        if not isinstance(row_id, str) or not row_id:
            raise ValueError("Запись sources.jsonl без непустого id")
        if row_id in seen_ids:
            raise ValueError(f"Дублирующийся id в sources.jsonl: {row_id}")
        seen_ids.add(row_id)
        if allowed_ids is not None and row_id not in allowed_ids:
            skipped_rows += 1
            continue
        source, alt_sources = map_track_sources(
            row,
            stats=stats,
            fallback_meta=(catalog_by_id or {}).get(row_id),
        )
        mapping[row_id] = (source, alt_sources)
        stats["input_rows"] += 1
    LOGGER.info(
        "Смаппировано треков источников: %d (пропущено вне выборки: %d, "
        "source из best: %d, fallback: %d, запрещённых ключей отброшено: %d)",
        len(mapping),
        skipped_rows,
        stats["source_from_best"],
        stats["source_from_fallback"],
        stats["forbidden_keys_dropped"],
    )
    return mapping, stats


def summarize_sources(
    records: Iterable[dict[str, Any]],
    track_sources: SourceMapping,
    mapping_stats: dict[str, int],
) -> dict[str, Any]:
    """Сводка по source/alt_sources для --stats-json и stderr (без значений)."""
    source_types: dict[str, int] = {}
    alt_types: dict[str, int] = {}
    records_list = list(records)
    without_source = 0
    without_any = 0
    alt_total = 0
    alt_tracks = 0
    matched = 0
    for record in records_list:
        track_id = str(record.get("id") or "")
        if track_id in track_sources:
            matched += 1
        source = record.get("source")
        has_source = isinstance(source, dict) and bool(source.get("type"))
        if has_source:
            kind = str(source["type"])
            source_types[kind] = source_types.get(kind, 0) + 1
        else:
            without_source += 1
        alts = record.get("alt_sources") or []
        if alts:
            alt_tracks += 1
            alt_total += len(alts)
            for recipe in alts:
                if isinstance(recipe, dict) and recipe.get("type"):
                    kind = str(recipe["type"])
                    alt_types[kind] = alt_types.get(kind, 0) + 1
        if not has_source and not alts:
            without_any += 1
    return {
        "input_rows": mapping_stats.get("input_rows", len(track_sources)),
        "matched_tracks": matched,
        "unmatched_tracks": len(records_list) - matched,
        "source_types": dict(sorted(source_types.items())),
        "sources_without_source": without_source,
        "sources_without_any_recipe": without_any,
        "source_from_best": mapping_stats.get("source_from_best", 0),
        "source_from_fallback": mapping_stats.get("source_from_fallback", 0),
        "alt_sources_total": alt_total,
        "alt_sources_tracks": alt_tracks,
        "alt_sources_types": dict(sorted(alt_types.items())),
        "forbidden_keys_dropped": mapping_stats.get("forbidden_keys_dropped", 0),
        "recipes_too_large": mapping_stats.get("recipes_too_large", 0),
        "alt_sources_truncated": mapping_stats.get("alt_sources_truncated", 0),
    }


def build_manifest_record(
    catalog_record: dict[str, Any],
    used_paths: set[str],
    *,
    seed_ts: str = DEFAULT_SEED_TS,
    ext: str = DEFAULT_EXT,
    track_sources: SourceMapping | None = None,
) -> dict[str, Any]:
    """Построить запись manifest-snapshot для одного трека каталога."""
    artists = list(catalog_record.get("artists") or [])
    # Серверный импорт каталога не пишет album_artist — оставляем null,
    # чтобы снимок соответствовал каноническому результату импорта.
    album_artist = catalog_record.get("album_artist")
    path = build_track_path(catalog_record, used_paths, ext=ext)
    source = catalog_record.get("source")
    alt_sources = list(catalog_record.get("alt_sources") or [])
    if track_sources is not None:
        mapped = track_sources.get(str(catalog_record.get("id") or ""))
        if mapped is not None:
            source, alt_sources = mapped
    return {
        "id": catalog_record["id"],
        "isrc": catalog_record["isrc"],
        "title": catalog_record.get("title", ""),
        "artists": artists,
        "album": catalog_record.get("album", ""),
        "album_artist": album_artist,
        "release_date": catalog_record.get("release_date"),
        "duration_ms": catalog_record.get("duration_ms", 0),
        "track_no": catalog_record.get("track_no"),
        "disc_no": catalog_record.get("disc_no"),
        "label": catalog_record.get("label"),
        "path": path,
        "format": catalog_record.get("format"),
        "size_bytes": catalog_record.get("size_bytes"),
        "sha256": catalog_record.get("sha256"),
        "source": source,
        "alt_sources": alt_sources,
        "ids": {
            "spotify_track_id": catalog_record.get("spotify_track_id"),
            "spotify_uri": catalog_record.get("spotify_uri"),
            "deezer_id": None,
            "musicbrainz_recording_id": None,
        },
        "aliases": convert_aliases(catalog_record),
        "added_at": catalog_record.get("added_at"),
        "contexts": sorted({str(context) for context in (catalog_record.get("contexts") or [])}),
        "top_rank": catalog_record.get("top_rank"),
        "artwork_url": catalog_record.get("artwork_url"),
        "lyrics": catalog_record.get("lyrics"),
        "synced_lyrics": catalog_record.get("synced_lyrics"),
        "deleted": False,
        "deleted_at": None,
        "updated_at": seed_ts,
        "updated_by": SEED_DEVICE_ID,
    }


def load_catalog(path: Path) -> list[dict[str, Any]]:
    """Прочитать catalog.jsonl."""
    rows: list[dict[str, Any]] = []
    with path.open("r", encoding="utf-8") as handle:
        for line_no, line in enumerate(handle, start=1):
            stripped = line.strip()
            if not stripped:
                continue
            try:
                rows.append(json.loads(stripped))
            except json.JSONDecodeError as exc:
                raise ValueError(f"Некорректный JSON в {path}:{line_no}: {exc}") from exc
    LOGGER.info("Прочитано записей каталога: %d из %s", len(rows), path)
    return rows


def build_manifest_records(
    catalog_records: Iterable[dict[str, Any]],
    *,
    limit: int | None = None,
    seed_ts: str = DEFAULT_SEED_TS,
    ext: str = DEFAULT_EXT,
    track_sources: SourceMapping | None = None,
) -> list[dict[str, Any]]:
    """Построить снимок манифеста: треки отсортированы по id (как на сервере)."""
    used_paths: set[str] = set()
    records: list[dict[str, Any]] = []
    ordered = sorted(catalog_records, key=lambda item: str(item.get("id") or ""))
    for index, catalog_record in enumerate(ordered):
        if limit is not None and index >= limit:
            break
        records.append(
            build_manifest_record(
                catalog_record,
                used_paths,
                seed_ts=seed_ts,
                ext=ext,
                track_sources=track_sources,
            )
        )
    LOGGER.info("Сформировано записей манифеста: %d", len(records))
    return records


def format_hlc_ts(index: int) -> str:
    """Детерминированная HLC-метка: базовая дата + index миллисекунд."""
    base = datetime(2026, 12, 29, 0, 0, 0, tzinfo=timezone.utc)
    moment = base + timedelta(milliseconds=index)
    return moment.strftime("%Y-%m-%dT%H:%M:%S.") + f"{moment.microsecond // 1000:03d}Z"


def strip_none_values(value: Any) -> Any:
    """Рекурсивно удалить ключи со значением None из словарей (списки сохраняются)."""
    if isinstance(value, dict):
        return {
            key: strip_none_values(item)
            for key, item in value.items()
            if item is not None
        }
    if isinstance(value, list):
        return [strip_none_values(item) for item in value]
    return value


def build_add_payload(record: dict[str, Any]) -> dict[str, Any]:
    """Полезная нагрузка set.add по правилам серверного ParseSet/ParseWireOp.

    Исключаются id, updated_at, updated_by, deleted, deleted_at и все None-поля
    (включая вложенные null в ids/aliases); сервер сам ставит deleted=false.
    """
    excluded = {"id", "updated_at", "updated_by", "deleted", "deleted_at"}
    payload: dict[str, Any] = {}
    for key, value in record.items():
        if key in excluded or value is None:
            continue
        payload[key] = strip_none_values(value)
    return payload


def build_initial_ops(
    manifest_records: Iterable[dict[str, Any]],
    *,
    device_id: str = SEED_DEVICE_ID,
) -> list[dict[str, Any]]:
    """Построить детерминированный батч add-операций."""
    ops: list[dict[str, Any]] = []
    for index, record in enumerate(manifest_records):
        ops.append(
            {
                "op_id": f"seed-add-{record['isrc']}",
                "device_id": device_id,
                "track_id": record["id"],
                "ts": format_hlc_ts(index),
                "set": {"add": build_add_payload(record)},
            }
        )
    LOGGER.info("Сформировано операций add: %d", len(ops))
    return ops


def atomic_write_text(path: Path, text: str) -> None:
    """Атомарно записать текст UTF-8 (tmp + fsync + os.replace)."""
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


def serialize_ops_batch(ops: list[dict[str, Any]]) -> str:
    """Компактный JSON батча {"ops":[...]} с завершающим переводом строки."""
    return json.dumps({"ops": ops}, ensure_ascii=False, separators=(",", ":")) + "\n"


def _op_json_bytes(op: dict[str, Any]) -> int:
    return len(json.dumps(op, ensure_ascii=False, separators=(",", ":")).encode("utf-8"))


def batch_ops(
    ops: Iterable[dict[str, Any]],
    *,
    chunk_size: int = MAX_OPS_PER_BATCH,
    max_bytes: int = MAX_BATCH_BYTES,
) -> list[list[dict[str, Any]]]:
    """Разбить операции на батчи: <= chunk_size операций и <= max_bytes байт.

    Размер считается по фактическому компактному JSON файла с '\n' в конце.
    """
    if chunk_size < 1:
        raise ValueError(f"chunk_size должен быть >= 1, получено {chunk_size}")
    if chunk_size > MAX_OPS_PER_BATCH:
        raise ValueError(
            f"chunk_size={chunk_size} превышает серверный лимит {MAX_OPS_PER_BATCH} операций"
        )
    if max_bytes < 1:
        raise ValueError(f"max_bytes должен быть >= 1, получено {max_bytes}")
    base_bytes = len(serialize_ops_batch([]).encode("utf-8"))
    batches: list[list[dict[str, Any]]] = []
    current: list[dict[str, Any]] = []
    current_bytes = base_bytes
    for op in ops:
        op_bytes = _op_json_bytes(op)
        extra = op_bytes + (1 if current else 0)
        if current and (len(current) >= chunk_size or current_bytes + extra > max_bytes):
            batches.append(current)
            current = []
            current_bytes = base_bytes
            extra = op_bytes
        if current_bytes + extra > max_bytes:
            raise ValueError(
                f"Операция {op.get('op_id')!r} не помещается в лимит {max_bytes} байт"
            )
        current.append(op)
        current_bytes += extra
        if len(current) >= chunk_size:
            batches.append(current)
            current = []
            current_bytes = base_bytes
    if current:
        batches.append(current)
    return batches


def write_initial_ops_chunks(
    out_dir: Path,
    ops: list[dict[str, Any]],
    *,
    chunk_size: int = MAX_OPS_PER_BATCH,
    max_bytes: int = MAX_BATCH_BYTES,
) -> list[Path]:
    """Записать initial-ops-000.json, ... по <=500 операций и <=1 MiB каждый."""
    batches = batch_ops(ops, chunk_size=chunk_size, max_bytes=max_bytes)
    out_dir.mkdir(parents=True, exist_ok=True)
    for stale in sorted(out_dir.glob("initial-ops-*.json")):
        stale.unlink()
        LOGGER.debug("Удалён устаревший чанк %s", stale)
    paths: list[Path] = []
    for index, batch in enumerate(batches):
        text = serialize_ops_batch(batch)
        size = len(text.encode("utf-8"))
        if size > max_bytes or len(batch) > chunk_size:
            raise ValueError(
                f"Чанк {index} нарушает лимит: {len(batch)} ops, {size} байт"
            )
        path = out_dir / f"initial-ops-{index:03d}.json"
        atomic_write_text(path, text)
        paths.append(path)
    LOGGER.info("Записано чанков initial-ops: %d (лимиты %d ops / %d байт)", len(paths), chunk_size, max_bytes)
    return paths


def write_outputs(
    out_dir: Path,
    records: list[dict[str, Any]],
    ops: list[dict[str, Any]],
    *,
    chunk_size: int = MAX_OPS_PER_BATCH,
    max_bytes: int = MAX_BATCH_BYTES,
) -> tuple[Path, Path]:
    """Записать manifest-snapshot.jsonl, initial-ops.json и чанки initial-ops-*.json."""
    out_dir.mkdir(parents=True, exist_ok=True)
    snapshot_path = out_dir / "manifest-snapshot.jsonl"
    ops_path = out_dir / "initial-ops.json"
    snapshot_text = "".join(
        json.dumps(record, ensure_ascii=False) + "\n" for record in records
    )
    ops_text = json.dumps({"ops": ops}, ensure_ascii=False, indent=2) + "\n"
    atomic_write_text(snapshot_path, snapshot_text)
    atomic_write_text(ops_path, ops_text)
    chunks = write_initial_ops_chunks(out_dir, ops, chunk_size=chunk_size, max_bytes=max_bytes)
    LOGGER.info(
        "Записаны %s (%d строк), %s (%d ops) и %d чанков",
        snapshot_path,
        len(records),
        ops_path,
        len(ops),
        len(chunks),
    )
    return snapshot_path, ops_path


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--catalog", type=Path, default=DEFAULT_CATALOG, help="Исходный catalog.jsonl")
    parser.add_argument(
        "--sources",
        type=Path,
        default=None,
        help="sources.jsonl с best_candidate/candidates для source/alt_sources (по умолчанию не используется)",
    )
    parser.add_argument("--out-dir", type=Path, default=DEFAULT_OUT_DIR, help="Каталог для результатов")
    parser.add_argument("--limit", type=int, default=None, help="Взять только первые N треков")
    parser.add_argument("--dry-run", action="store_true", help="Не писать файлы, только показать статистику")
    parser.add_argument("--ext", default=DEFAULT_EXT, help="Расширение файла в плане пути (по умолчанию .flac)")
    parser.add_argument(
        "--chunk-size",
        type=int,
        default=MAX_OPS_PER_BATCH,
        help="Максимум операций в initial-ops-NNN.json (по умолчанию 500)",
    )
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
    if args.limit is not None and args.limit < 0:
        LOGGER.error("--limit не может быть отрицательным: %d", args.limit)
        return 2
    if args.chunk_size < 1:
        LOGGER.error("--chunk-size должен быть >= 1: %d", args.chunk_size)
        return 2
    if args.chunk_size > MAX_OPS_PER_BATCH:
        LOGGER.error(
            "--chunk-size=%d превышает серверный лимит %d операций",
            args.chunk_size,
            MAX_OPS_PER_BATCH,
        )
        return 2
    if not args.catalog.is_file():
        LOGGER.error("Не найден каталог: %s", args.catalog)
        return 2
    if args.sources is not None and not args.sources.is_file():
        LOGGER.error("Не найден файл источников: %s", args.sources)
        return 2
    try:
        catalog = load_catalog(args.catalog)
        track_sources: SourceMapping | None = None
        mapping_stats: dict[str, int] | None = None
        if args.sources is not None:
            source_rows = load_sources(args.sources)
            catalog_by_id = {
                str(row.get("id")): row
                for row in catalog
                if isinstance(row, dict) and row.get("id") is not None
            }
            ordered_ids = [
                str(row.get("id"))
                for row in sorted(
                    (item for item in catalog if isinstance(item, dict)),
                    key=lambda item: str(item.get("id") or ""),
                )
            ]
            if args.limit is not None:
                ordered_ids = ordered_ids[: args.limit]
            track_sources, mapping_stats = build_track_sources(
                source_rows,
                catalog_by_id=catalog_by_id,
                allowed_ids=set(ordered_ids),
            )
        records = build_manifest_records(
            catalog,
            limit=args.limit,
            ext=args.ext,
            track_sources=track_sources,
        )
        ops = build_initial_ops(records)
        batches = batch_ops(ops, chunk_size=args.chunk_size)
        stats = {
            "catalog_records": len(catalog),
            "manifest_records": len(records),
            "ops": len(ops),
            "chunks": len(batches),
            "deleted": sum(1 for record in records if record.get("deleted")),
            "unique_paths": len({record["path"] for record in records}),
        }
        if track_sources is not None and mapping_stats is not None:
            sources_report = summarize_sources(records, track_sources, mapping_stats)
            stats["sources"] = sources_report
            LOGGER.info(
                "Источники: source=%s, alt_sources=%d (треков %d, %s), без source=%d, "
                "без рецептов=%d, запрещённых ключей отброшено=%d",
                sources_report["source_types"],
                sources_report["alt_sources_total"],
                sources_report["alt_sources_tracks"],
                sources_report["alt_sources_types"],
                sources_report["sources_without_source"],
                sources_report["sources_without_any_recipe"],
                sources_report["forbidden_keys_dropped"],
            )
        if args.stats_json:
            print(json.dumps(stats, ensure_ascii=False, indent=2))
        if args.dry_run:
            LOGGER.info("Dry-run: %s", stats)
            return 0
        write_outputs(args.out_dir, records, ops, chunk_size=args.chunk_size)
    except (ValueError, KeyError, OSError) as exc:
        LOGGER.error("Ошибка сборки манифеста: %s", exc)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
