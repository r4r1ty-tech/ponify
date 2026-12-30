#!/usr/bin/env python3
"""Поиск источников на RuTracker и NNM-Club с cookie-сессиями.

Читает cookie-файлы только через `curl -b <path>` (значения cookie никогда не
читаются и не логируются). Скачивает HTML поиска/тем и .torrent в artifact-dir,
парсит .torrent (bencode), сопоставляет файлы с треками каталога (нормализация
как в match_v2.py) и пишет `sources/work/tracker_matches.json` в формате,
который подхватывает `build_sources.py`.

Ограничения нагрузки: `nice -n 19`, паузы 1-2 с между запросами, без аудио.
"""
from __future__ import annotations

import argparse
import difflib
import hashlib
import html
import json
import os
import re
import subprocess
import sys
import time
import urllib.parse
from datetime import datetime, timezone

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, "..", ".."))
sys.path.insert(0, HERE)
from match_v2 import (  # noqa: E402
    AUDIO_EXT,
    BASE_TRUST,
    GENERIC_TITLES,
    LOSSLESS_EXT,
    norm,
)

COOKIE_DIR = os.path.expanduser("~/.config/ponify/cookies")
RT_COOKIE = os.path.join(COOKIE_DIR, "rutracker.cookies.txt")
NNM_COOKIE = os.path.join(COOKIE_DIR, "nnm.cookies.txt")
UA = "Mozilla/5.0 (X11; Linux x86_64; rv:161.0) Gecko/20100101 Firefox/161.0"
RT_BASE = "https://rutracker.org/forum"
NNM_BASE = "https://nnmclub.to/forum"
CATALOG = os.path.join(ROOT, "catalog.jsonl")
SOURCES = os.path.join(ROOT, "sources", "sources.jsonl")
COVERAGE = os.path.join(ROOT, "sources", "coverage.json")
DEFAULT_OUT = os.path.join(ROOT, "sources", "work", "tracker_matches.json")


def now_iso() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def load_jsonl(path: str) -> list[dict]:
    out = []
    if not os.path.exists(path):
        return out
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if line:
                try:
                    out.append(json.loads(line))
                except Exception:
                    pass
    return out


def load_json(path: str, default=None):
    if not os.path.exists(path):
        return default
    try:
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    except Exception:
        return default


def sha1_short(text: str, n: int = 12) -> str:
    return hashlib.sha1(text.encode("utf-8")).hexdigest()[:n]


# ----------------------------- bencode / torrent -----------------------------

def bdecode(data: bytes, idx: int = 0):
    """Декодер bencode; возвращает (value, next_idx, start_idx)."""
    start = idx
    c = data[idx:idx + 1]
    if c == b"d":
        idx += 1
        out = {}
        while data[idx:idx + 1] != b"e":
            k, idx, _ = bdecode(data, idx)
            v, idx, _ = bdecode(data, idx)
            out[k] = v
        return out, idx + 1, start
    if c == b"l":
        idx += 1
        out = []
        while data[idx:idx + 1] != b"e":
            v, idx, _ = bdecode(data, idx)
            out.append(v)
        return out, idx + 1, start
    if c == b"i":
        end = data.index(b"e", idx)
        return int(data[idx + 1:end]), end + 1, start
    if c.isdigit():
        colon = data.index(b":", idx)
        n = int(data[idx:colon])
        s = colon + 1
        return data[s:s + n], s + n, start
    raise ValueError(f"bad bencode at {idx}")


def parse_torrent(path: str) -> dict | None:
    """Разобрать .torrent: infohash (hex lowercase), имя, файлы, размер, трекеры."""
    try:
        with open(path, "rb") as f:
            data = f.read()
        if not data.startswith(b"d"):
            return None
        obj, _end, _start = bdecode(data)
        if not isinstance(obj, dict) or b"info" not in obj:
            return None
        # Находим точный байтовый диапазон словаря info для infohash.
        idx = 1
        info_bytes = None
        while data[idx:idx + 1] != b"e":
            k, idx, _ = bdecode(data, idx)
            val_start = idx
            val, idx, _ = bdecode(data, idx)
            if k == b"info":
                info_bytes = data[val_start:idx]
                break
        if info_bytes is None:
            return None
        infohash = hashlib.sha1(info_bytes).hexdigest()
        info = obj[b"info"]
        name = info.get(b"name", b"").decode("utf-8", "replace")
        files = []
        if b"files" in info:
            for fi in info[b"files"]:
                p = fi.get(b"path") or []
                fname = "/".join(x.decode("utf-8", "replace") for x in p)
                files.append({"path": fname, "size": int(fi.get(b"length", 0) or 0)})
        elif b"name" in info:
            files.append({"path": name, "size": int(info.get(b"length", 0) or 0)})
        size_b = sum(f["size"] for f in files)
        announce = obj.get(b"announce", b"")
        announce = announce.decode("utf-8", "replace") if isinstance(announce, bytes) else ""
        return {
            "infohash": infohash,
            "name": name,
            "files": files,
            "size_b": size_b,
            "announce": announce,
        }
    except Exception:
        return None


# ----------------------------- HTTP (curl) -----------------------------

class PoliteFetcher:
    def __init__(self, raw_dir: str, pause: float, log_path: str):
        self.raw_dir = raw_dir
        self.pause = max(0.0, pause)
        self.log_path = log_path
        self.last_request = 0.0
        self.requests = 0
        os.makedirs(raw_dir, exist_ok=True)

    def _log(self, event: dict) -> None:
        event = {"ts": now_iso(), **event}
        with open(self.log_path, "a", encoding="utf-8") as f:
            f.write(json.dumps(event, ensure_ascii=False) + "\n")

    def _wait(self) -> None:
        elapsed = time.monotonic() - self.last_request
        wait = self.pause - elapsed
        if wait > 0:
            time.sleep(wait)

    def get(self, url: str, cookie_path: str, out_path: str, *, referer: str | None = None,
            follow_redirects: bool = False, reuse: bool = False, label: str = "") -> dict:
        """GET через curl; cookies передаются только путём к файлу (-b)."""
        if not os.path.exists(cookie_path):
            raise FileNotFoundError(f"cookie file not found: {cookie_path}")
        if reuse and os.path.exists(out_path) and os.path.getsize(out_path) > 0:
            self._log({"event": "reuse", "label": label, "path": os.path.relpath(out_path, self.raw_dir)})
            return {"status": 0, "size": os.path.getsize(out_path), "content_type": "cached",
                    "path": out_path, "reused": True}
        os.makedirs(os.path.dirname(out_path), exist_ok=True)
        self._wait()
        cmd = [
            "nice", "-n", "19", "curl", "-sS", "--compressed", "--max-time", "45",
            "-A", UA,
            "-b", cookie_path,
            "-H", "Accept: text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
            "-H", "Accept-Language: ru-RU,ru;q=0.9,en;q=0.8",
            "-o", out_path,
            "-w", "%{http_code}\t%{size_download}\t%{content_type}",
        ]
        if follow_redirects:
            cmd.append("-L")
        if referer:
            cmd.extend(["-H", f"Referer: {referer}"])
        cmd.append(url)
        proc = subprocess.run(cmd, capture_output=True, text=True)
        self.last_request = time.monotonic()
        self.requests += 1
        meta = (proc.stdout or "").strip().split("\t")
        status = int(meta[0]) if meta and meta[0].isdigit() else 0
        size = int(meta[1]) if len(meta) > 1 and meta[1].isdigit() else 0
        ctype = meta[2] if len(meta) > 2 else ""
        if proc.returncode != 0 or status != 200:
            self._log({
                "event": "http_error", "label": label, "status": status,
                "curl_rc": proc.returncode,
                "stderr": (proc.stderr or "").strip()[:200],
            })
        else:
            self._log({
                "event": "fetch", "label": label, "status": status, "size": size,
                "content_type": ctype, "path": os.path.relpath(out_path, self.raw_dir),
            })
        return {"status": status, "size": size, "content_type": ctype, "path": out_path,
                "reused": False, "curl_rc": proc.returncode}


# ----------------------------- search parsers -----------------------------

def _clean_text(s: str) -> str:
    s = re.sub(r"<[^>]+>", "", s or "")
    s = html.unescape(s)
    return re.sub(r"\s+", " ", s).strip()


def decode_html(raw: bytes) -> str:
    try:
        return raw.decode("cp1251")
    except Exception:
        return raw.decode("utf-8", "replace")


def parse_rt_search(raw: bytes) -> dict:
    text = decode_html(raw)
    total = None
    m = re.search(r"Результатов поиска:\s*(\d+)", text)
    if m:
        total = int(m.group(1))
    topics = []
    for chunk in re.split(r'<tr id="trs-tr-', text)[1:]:
        tid_m = re.match(r"(\d+)", chunk)
        if not tid_m:
            continue
        tid = int(tid_m.group(1))
        tm = re.search(r'class="[^"]*med tLink[^"]*"[^>]*>(.*?)</a>', chunk, re.S)
        if not tm:
            tm = re.search(r'href="viewtopic\.php\?t=' + str(tid) + r'"[^>]*>(.*?)</a>', chunk, re.S)
        title = _clean_text(tm.group(1)) if tm else ""
        if not title:
            continue
        sz = re.search(r'tor-size"[^>]*data-ts_text="(\d+)"', chunk)
        seed = re.search(r'<b class="seedmed">\s*(\d+)\s*</b>', chunk)
        leech = re.search(r'leechmed bold"[^>]*>\s*(\d+)', chunk)
        topics.append({
            "topic_id": tid,
            "title": title,
            "size_b": int(sz.group(1)) if sz else 0,
            "seeders": int(seed.group(1)) if seed else 0,
            "leechers": int(leech.group(1)) if leech else 0,
            "url": f"{RT_BASE}/viewtopic.php?t={tid}",
        })
    return {"total": total, "topics": topics}


def parse_nnm_search(raw: bytes) -> dict:
    text = decode_html(raw)
    total = None
    m = re.search(r"Результатов поиска:\s*(\d+)", text)
    if m:
        total = int(m.group(1))
    topics = []
    for chunk in re.split(r'<tr class="prow\d"', text)[1:]:
        tid_m = re.search(r"viewtopic\.php\?t=(\d+)", chunk)
        if not tid_m:
            continue
        tid = int(tid_m.group(1))
        tm = re.search(r'class="genmed topictitle"[^>]*>(.*?)</a>', chunk, re.S)
        title = _clean_text(tm.group(1)) if tm else ""
        if not title:
            continue
        at = re.search(r"download\.php\?id=(\d+)", chunk)
        attach_id = int(at.group(1)) if at else None
        seed = re.search(r'class="seedmed"[^>]*>\s*<b>\s*(\d+)\s*</b>', chunk)
        leech = re.search(r'class="leechmed"[^>]*>\s*<b>\s*(\d+)\s*</b>', chunk)
        sz = re.search(r'class="gensmall">\s*<u>(\d+)</u>', chunk)
        topics.append({
            "topic_id": tid,
            "attach_id": attach_id,
            "title": title,
            "size_b": int(sz.group(1)) if sz else 0,
            "seeders": int(seed.group(1)) if seed else 0,
            "leechers": int(leech.group(1)) if leech else 0,
            "url": f"{NNM_BASE}/viewtopic.php?t={tid}",
        })
    return {"total": total, "topics": topics}


# ----------------------------- quality / matching -----------------------------

def parse_tracker_quality(ext: str, release_title: str, size_b: int, duration_ms: int | None):
    """Определить quality/lossless/est_kbps по расширению файла и названию темы."""
    ext = (ext or "").lower()
    rn = html.unescape(release_title or "").lower()
    est_kbps = None
    if size_b and duration_ms:
        est_kbps = round(size_b * 8 / (duration_ms / 1000) / 1000, 1)
    if ext == "flac":
        return "flac", True, est_kbps
    if ext in ("alac",):
        return "alac", True, est_kbps
    if ext in ("m4a", "mp4", "aac"):
        if "alac" in rn or "apple lossless" in rn or "lossless" in rn:
            return "alac", True, est_kbps
        return "aac", False, est_kbps
    if ext in ("wav", "aiff", "aif"):
        return "wav", True, est_kbps
    if ext in ("ape", "wv"):
        return ext, True, est_kbps
    if ext in ("opus", "ogg"):
        return "opus", False, est_kbps
    if ext == "mp3":
        if re.search(r"\b320\b|\b320\s*(?:kbps|кб)", rn) and not re.search(r"\b(?:128|192|256)\s*[-–]\s*320\b", rn):
            return "mp3_320", False, est_kbps
        if re.search(r"\bvbr\b|\bv0\b|\bv-?0\b", rn):
            return "mp3_vbr0", False, est_kbps
        m = re.search(r"\b(256|192|160|128)\s*(?:kbps|кб)", rn)
        if m:
            return f"mp3_{m.group(1)}", False, est_kbps
        if re.search(r"\b(?:128|192|256)\s*[-–]\s*320\b", rn):
            return "mp3_vbr0", False, est_kbps
        if est_kbps is not None:
            if est_kbps >= 290:
                return "mp3_320", False, est_kbps
            if est_kbps >= 215:
                return "mp3_vbr0", False, est_kbps
            if est_kbps >= 170:
                return "mp3_192", False, est_kbps
            if est_kbps >= 90:
                return "mp3_128", False, est_kbps
        return "mp3_unknown", False, est_kbps
    return "unknown", False, est_kbps


def artist_token_in(artist_norm: str, text_norm: str) -> bool:
    """Совпадение артиста по границе токена (чтобы 'at' не находился в 'sabbath')."""
    if not artist_norm or not text_norm:
        return False
    return re.search(r"(?:^| )" + re.escape(artist_norm) + r"(?: |$)", text_norm) is not None


def norm_text(s: str) -> str:
    """Нормализация как match_v2.norm, но без срезания ведущего номера трека."""
    s = html.unescape(s or "").lower()
    s = re.sub(r"\.(mp3|flac|m4a|aac|opus|ogg|wav|alac|ape|wv|aiff|aif)$", "", s)
    s = re.sub(r"\b(feat|ft|featuring|prod|при уч)\b.*$", "", s)
    s = re.sub(r"\s*[-–—]?\s*\b(?:19|20)\d{2}\s+remaster(?:ed)?(?:\s+version)?\b", " ", s)
    s = re.sub(r"\s*[-–—]?\s*\bremaster(?:ed)?(?:\s+version)?\b", " ", s)
    s = re.sub(r"[\[\]\(\){}_'\"`~?!.,;:—–\-|/\\]+", " ", s)
    s = re.sub(r"\s+", " ", s).strip()
    return s


def compact_norm(s: str) -> str:
    return re.sub(r"[^0-9a-zа-яё]+", "", html.unescape(s or "").lower())


def file_norm_variants(base: str) -> tuple[set[str], set[str]]:
    """Варианты нормализации имени файла: номера трека, 'Artist - Title', пробелы/дефисы."""
    raw_noext = re.sub(r"\.(mp3|flac|m4a|aac|opus|ogg|wav|alac|ape|wv|aiff|aif)$",
                       "", base, flags=re.I)
    raw_variants = {raw_noext}
    # ведущий номер трека: '03 ', '03. ', '03 - '
    m = re.match(r"^\s*#?\d{1,3}\s*[.)\-–—]?\s+", raw_noext)
    if not m:
        m = re.match(r"^\s*#?\d{1,3}\s*[.)]\s*", raw_noext)
    if m:
        raw_variants.add(raw_noext[m.end():])
        # отдельно только пробельный номер, чтобы не съесть '4-20' как номер трека
        m2 = re.match(r"^\s*\d{1,3}\s+", raw_noext)
        if m2:
            raw_variants.add(raw_noext[m2.end():])
    # 'Artist - Title', '01 - Artist - Title' → суффиксы после разделителя
    parts = re.split(r"\s+[-–—]\s+", raw_noext)
    for i in range(1, len(parts)):
        suffix = " - ".join(parts[i:])
        raw_variants.add(suffix)
        m2 = re.match(r"^\s*\d{1,3}\s+", suffix)
        if m2:
            raw_variants.add(suffix[m2.end():])
    variants = set()
    compacts = set()
    for rv in list(raw_variants):
        for v in (rv, re.sub(r"^\s*#?\d{1,3}\s*[.)\-–—]?\s+", "", rv)):
            if not v.strip():
                continue
            nv = norm(v)
            if nv:
                variants.add(nv)
            na = norm_text(v)
            if na:
                variants.add(na)
            c = compact_norm(v)
            if c:
                compacts.add(c)
    return variants, compacts


def track_title_variants(title: str) -> tuple[set[str], str, bool]:
    """Варианты нормализации названия трека + компактная строка + флаг допустимости."""
    title = title or ""
    nv = norm(title)
    na = norm_text(title)
    variants = {v for v in (nv, na) if v}
    compact = compact_norm(title)
    # компактный запасной вариант — только для числовых/временных названий (4:20, 18:45:54)
    compact_ok = bool(compact) and compact.isdigit() and len(compact) >= 3
    return variants, compact, compact_ok


def build_file_index(torrent_files: list[dict]) -> dict:
    index: dict = {"by_variant": {}, "by_compact": {}, "all_recs": [], "keys": []}
    for f in torrent_files:
        path = str(f.get("path", "")).replace("\\", "/")
        base = path.split("/")[-1]
        ext = base.rsplit(".", 1)[-1].lower() if "." in base else ""
        if ext not in AUDIO_EXT:
            continue
        size_b = int(f.get("size", 0) or 0)
        folders = "/".join(path.split("/")[:-1]).lower()
        variants, compacts = file_norm_variants(base)
        if not variants:
            continue
        rec = {"path": path, "base": base, "ext": ext, "size_b": size_b,
               "folders": folders, "variants": variants, "compacts": compacts}
        index["all_recs"].append(rec)
        for v in variants:
            index["by_variant"].setdefault(v, []).append(rec)
        for c in compacts:
            index["by_compact"].setdefault(c, []).append(rec)
    index["keys"] = list(index["by_variant"].keys())
    return index


def match_track_in_torrent(track: dict, torrent: dict, index: dict,
                           release_title: str, artist_norms: list[str]) -> dict | None:
    title_variants, title_compact, compact_ok = track_title_variants(track.get("title") or "")
    title_n = norm(track.get("title") or "")
    if not title_variants:
        return None
    album_n = norm(track.get("album") or "")
    rel_title_n = norm(release_title or "")
    rel_name_n = norm(torrent.get("name") or "")
    artist_in_release = any(
        artist_token_in(a, rel_title_n) or artist_token_in(a, rel_name_n) for a in artist_norms)

    hit_by_path = {}

    def add_hits(recs):
        for r in recs or []:
            hit_by_path.setdefault(r["path"], r)

    for tv in title_variants:
        add_hits(index["by_variant"].get(tv))
        for a in artist_norms:
            if a and len(a) >= 2:
                add_hits(index["by_variant"].get(a + " " + tv))
    match_type = "exact"
    if not hit_by_path and compact_ok:
        add_hits(index["by_compact"].get(title_compact))
        if not hit_by_path:
            cache_key = title_compact + "|" + "|".join(sorted(artist_norms))
            vmap = index.setdefault("_stripped_variants", {})
            if cache_key not in vmap:
                out = {}
                for rec in index["all_recs"]:
                    for v in rec["variants"]:
                        for a in artist_norms:
                            if a and v.startswith(a + " "):
                                out.setdefault(v[len(a) + 1:], []).append(rec)
                vmap[cache_key] = out
            add_hits(vmap[cache_key].get(title_compact))
    hits = list(hit_by_path.values())
    if not hits:
        if len(title_n) <= 5 or title_n in GENERIC_TITLES:
            return None
        keys = [k for k in index["keys"]
                if abs(len(k) - len(title_n)) <= max(6, len(title_n) // 3)]
        cands = difflib.get_close_matches(title_n, keys, n=3, cutoff=0.9)
        if not cands:
            return None
        for k in cands:
            add_hits(index["by_variant"].get(k))
        hits = list(hit_by_path.values())
        if not hits:
            return None
        match_type = "fuzzy"

    def fscore(rec: dict):
        alb = bool(album_n and (album_n in rec["folders"] or album_n in rel_title_n or album_n in rel_name_n))
        return (alb, rec["ext"] in LOSSLESS_EXT, rec["base"].lower().startswith((track.get("title") or "").lower()))

    hits = sorted(hits, key=fscore, reverse=True)
    rec = hits[0]
    ambiguous = len(hits) > 1
    album_match = bool(album_n and (album_n in rec["folders"] or album_n in rel_title_n or album_n in rel_name_n))
    if title_n in GENERIC_TITLES and not album_match:
        return None
    # fuzzy-совпадение без альбома рискованно (например, «Ау-тро» vs «Аутро» в чужой дискографии)
    if match_type == "fuzzy" and not album_match:
        return None
    # проверка артиста: в названии темы/раздачи или в пути файла (по токенам)
    file_path_n = norm(rec["path"])
    base_n = norm(rec["base"])
    artist_in_file = any(
        artist_token_in(a, file_path_n) or artist_token_in(a, base_n) for a in artist_norms)
    if not (artist_in_release or artist_in_file):
        return None
    quality, lossless, est_kbps = parse_tracker_quality(
        rec["ext"], release_title, rec["size_b"], track.get("duration_ms"))
    trust = BASE_TRUST.get(quality, 0.5)
    trust += 0.05  # файл-лист из .torrent сверен с названием трека
    trust += 0.02 if match_type == "exact" else 0.01
    if album_match:
        trust += 0.06
    elif album_n:
        trust -= 0.02
    seeders = int(torrent.get("seeders", 0) or 0)
    if seeders >= 10:
        trust += 0.06
    elif seeders >= 3:
        trust += 0.04
    elif seeders >= 1:
        trust += 0.02
    else:
        trust -= 0.08
    if ambiguous:
        trust -= 0.04
    if rec["ext"] == "mp3" and est_kbps is not None and (est_kbps > 420 or est_kbps < 64):
        trust -= 0.15
    trust = round(max(0.0, min(0.97, trust)), 3)
    if trust >= 0.68 and seeders > 0:
        confidence = "high"
    elif trust >= 0.42:
        confidence = "medium"
    else:
        confidence = "low"
    return {
        "files": [rec["path"]],
        "file_size_b": rec["size_b"],
        "quality": quality,
        "lossless": lossless,
        "bitrate_kbps_est": est_kbps,
        "match_type": match_type,
        "album_match": album_match,
        "ambiguous_in_release": ambiguous,
        "trust": trust,
        "confidence": confidence,
        "seeders": seeders,
        "leechers": int(torrent.get("leechers", 0) or 0),
        "size_b": int(torrent.get("size_b", 0) or 0),
        "name": release_title,
        "magnet": f"magnet:?xt=urn:btih:{torrent['infohash']}",
        "infohash": torrent["infohash"],
        "found": True,
        "needs_account": False,
        "search_only": False,
    }


# ----------------------------- topic/torrent fetching -----------------------------

class TrackerSearcher:
    def __init__(self, fetcher: PoliteFetcher, raw_dir: str):
        self.fetcher = fetcher
        self.raw_dir = raw_dir
        self.topic_cache: dict[tuple, dict | None] = {}
        self.search_cache: dict[tuple, dict] = {}

    def _path(self, *parts: str) -> str:
        p = os.path.join(self.raw_dir, *parts)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        return p

    def search_rutracker(self, query: str) -> dict:
        key = ("rutracker", query)
        if key in self.search_cache:
            return self.search_cache[key]
        url = f"{RT_BASE}/tracker.php?nm=" + urllib.parse.quote(query, safe="", encoding="utf-8")
        out = self._path("rutracker", "search", sha1_short(query) + ".html")
        res = self.fetcher.get(url, RT_COOKIE, out, label=f"rt_search:{query[:80]}", reuse=True)
        parsed = {"total": None, "topics": []}
        if res["status"] in (200, 0) and os.path.exists(out):
            try:
                parsed = parse_rt_search(open(out, "rb").read())
            except Exception as e:
                parsed["error"] = str(e)
        parsed["query"] = query
        parsed["tracker"] = "rutracker"
        self.search_cache[key] = parsed
        return parsed

    def search_nnm(self, query: str) -> dict:
        key = ("nnmclub", query)
        if key in self.search_cache:
            return self.search_cache[key]
        url = f"{NNM_BASE}/tracker.php?nm=" + urllib.parse.quote(query, safe="", encoding="utf-8")
        out = self._path("nnmclub", "search", sha1_short(query) + ".html")
        res = self.fetcher.get(url, NNM_COOKIE, out, label=f"nnm_search:{query[:80]}", reuse=True)
        parsed = {"total": None, "topics": []}
        if res["status"] in (200, 0) and os.path.exists(out):
            try:
                parsed = parse_nnm_search(open(out, "rb").read())
            except Exception as e:
                parsed["error"] = str(e)
        parsed["query"] = query
        parsed["tracker"] = "nnmclub"
        self.search_cache[key] = parsed
        return parsed

    def get_topic_torrent(self, tracker: str, topic: dict) -> dict | None:
        """Открыть тему (viewtopic), скачать .torrent и распарсить файл-лист."""
        tid = int(topic["topic_id"])
        key = (tracker, tid, topic.get("attach_id"))
        if key in self.topic_cache:
            return self.topic_cache[key]
        if tracker == "rutracker":
            topic_html = self._path("rutracker", "topics", f"{tid}.html")
            self.fetcher.get(topic["url"], RT_COOKIE, topic_html,
                             label=f"rt_topic:{tid}", reuse=True)
            torrent_path = self._path("rutracker", "torrents", f"{tid}.torrent")
            dl_url = f"{RT_BASE}/dl.php?t={tid}"
            res = self.fetcher.get(dl_url, RT_COOKIE, torrent_path, referer=topic["url"],
                                   label=f"rt_torrent:{tid}", reuse=True)
        else:
            attach_id = topic.get("attach_id")
            if not attach_id:
                # Извлекаем attach_id из страницы темы, если в поиске его не было.
                topic_html = self._path("nnmclub", "topics", f"{tid}.html")
                self.fetcher.get(topic["url"], NNM_COOKIE, topic_html,
                                 label=f"nnm_topic:{tid}", reuse=True)
                if os.path.exists(topic_html):
                    ht = decode_html(open(topic_html, "rb").read())
                    m = re.search(r"download\.php\?id=(\d+)", ht)
                    if m:
                        attach_id = int(m.group(1))
                        topic["attach_id"] = attach_id
            if not attach_id:
                self.topic_cache[key] = None
                return None
            topic_html = self._path("nnmclub", "topics", f"{tid}.html")
            self.fetcher.get(topic["url"], NNM_COOKIE, topic_html,
                             label=f"nnm_topic:{tid}", reuse=True)
            torrent_path = self._path("nnmclub", "torrents", f"{attach_id}.torrent")
            dl_url = f"{NNM_BASE}/download.php?id={attach_id}"
            res = self.fetcher.get(dl_url, NNM_COOKIE, torrent_path, referer=topic["url"],
                                   follow_redirects=True, label=f"nnm_torrent:{attach_id}", reuse=True)
        if res["status"] not in (200, 0):
            self.topic_cache[key] = None
            return None
        parsed = parse_torrent(torrent_path)
        if not parsed:
            self.topic_cache[key] = None
            return None
        parsed.update({
            "topic_id": tid,
            "attach_id": topic.get("attach_id"),
            "title": topic.get("title") or parsed.get("name") or "",
            "url": topic["url"],
            "tracker": tracker,
            "provider": "rutracker" if tracker == "rutracker" else "nnm-club",
            "seeders": int(topic.get("seeders", 0) or 0),
            "leechers": int(topic.get("leechers", 0) or 0),
            "files_total": len(parsed.get("files", [])),
        })
        self.topic_cache[key] = parsed
        return parsed


# ----------------------------- relevance / search flow -----------------------------

def topic_plausible(track: dict, topic_title: str) -> bool:
    title_n = norm(track.get("title") or "")
    topic_n = norm(topic_title or "")
    if not title_n or not topic_n:
        return False
    artist_norms = [norm(a) for a in (track.get("artists") or []) if norm(a)]
    album_n = norm(track.get("album") or "")
    if any(artist_token_in(a, topic_n) for a in artist_norms):
        return True
    if album_n and len(album_n) >= 4 and album_n in topic_n:
        return True
    if len(title_n) >= 5 and title_n in topic_n:
        return True
    return False


def search_topic_plausible(topic_title: str, artists: list[str], title: str) -> bool:
    return topic_plausible({"title": title, "artists": artists, "album": ""}, topic_title)


def load_targets(artifact_dir: str, catalog: dict[str, dict], sources_rows: list[dict],
                 mode: str) -> tuple[list[dict], list[dict]]:
    os.makedirs(artifact_dir, exist_ok=True)
    missing_path = os.path.join(artifact_dir, "targets_missing.json")
    kunt_path = os.path.join(artifact_dir, "targets_kunteynir.json")

    def pick(rows: list[dict]) -> list[dict]:
        out = []
        for r in rows:
            e = catalog.get(r["id"])
            if not e:
                continue
            out.append({
                "id": r["id"], "isrc": r["isrc"], "title": r.get("title"),
                "artists": r.get("artists") or [], "album": r.get("album"),
                "duration_ms": r.get("duration_ms"),
            })
        return out

    if os.path.exists(missing_path):
        missing = load_json(missing_path, [])
    else:
        missing = pick([r for r in sources_rows if not r.get("has_public_fallback")])
        with open(missing_path, "w", encoding="utf-8") as f:
            json.dump(missing, f, ensure_ascii=False, indent=1)

    if os.path.exists(kunt_path):
        kunts = load_json(kunt_path, [])
    else:
        kunts = pick([r for r in sources_rows
                      if any("kunteynir" in (a or "").lower() for a in (r.get("artists") or []))])
        with open(kunt_path, "w", encoding="utf-8") as f:
            json.dump(kunts, f, ensure_ascii=False, indent=1)

    if mode == "missing":
        return missing, []
    if mode == "kunteynir":
        return [], kunts
    return missing, kunts


def find_topic_candidates(searcher: TrackerSearcher, track: dict, tracker: str) -> list[dict]:
    """Поиск по треку с двумя вариантами запроса; вернуть релевантные темы."""
    artists = track.get("artists") or []
    artist = artists[0] if artists else ""
    title = track.get("title") or ""
    queries = []
    q1 = f"{artist} {title}".strip()
    q2 = title.strip()
    if q1:
        queries.append(q1)
    if q2 and q2 != q1:
        queries.append(q2)
    seen = set()
    found = []
    for qi, query in enumerate(queries):
        if not query:
            continue
        res = (searcher.search_rutracker(query) if tracker == "rutracker"
               else searcher.search_nnm(query))
        topics = res.get("topics") or []
        plausible = []
        for tp in topics:
            if tp["topic_id"] in seen:
                continue
            if topic_plausible(track, tp.get("title", "")):
                plausible.append(tp)
                seen.add(tp["topic_id"])
        found.extend(plausible)
        # Если первичный запрос дал релевантные темы — второй вариант не нужен.
        if plausible and qi == 0:
            break
        if qi == 0 and not topics:
            continue
        if qi == 0 and topics and plausible:
            break
    # Сортируем: сначала совпадение по названию трека, затем по размеру сидов.
    title_n = norm(title)
    def rank(tp):
        tt = norm(tp.get("title", ""))
        return (title_n not in tt, -int(tp.get("seeders", 0) or 0))
    found.sort(key=rank)
    return found[:8]


def safe_id(s: str) -> str:
    return re.sub(r"[^a-zA-Z0-9_.-]+", "_", s)[:80]


def process_candidates(targets: list[dict], searcher: TrackerSearcher, trackers: list[str],
                       artifact_dir: str, max_topics_per_track: int = 3) -> tuple[dict, list[dict], dict]:
    matched: dict[str, list[dict]] = {}
    releases: dict[tuple, dict] = {}
    stats = {"targets": len(targets), "per_tracker": {}, "queries": 0, "topics_seen": 0,
             "torrents_parsed": 0, "matched_tracks": 0, "skipped": []}
    for tracker in trackers:
        stats["per_tracker"][tracker] = {"queries": 0, "topics": 0, "torrents_ok": 0,
                                         "matched_tracks": 0, "matched_files": 0}
    for ti, track in enumerate(targets):
        for tracker in trackers:
            topics = find_topic_candidates(searcher, track, tracker)
            ts = stats["per_tracker"][tracker]
            if not topics:
                continue
            stats["topics_seen"] += len(topics)
            for tp in topics[:max_topics_per_track]:
                ts["topics"] += 1
                torrent = searcher.get_topic_torrent(tracker, tp)
                if not torrent:
                    continue
                ts["torrents_ok"] += 1
                stats["torrents_parsed"] += 1
                index = build_file_index(torrent.get("files") or [])
                artist_norms = [norm(a) for a in (track.get("artists") or []) if norm(a)]
                m = match_track_in_torrent(track, torrent, index, tp.get("title") or "", artist_norms)
                if not m:
                    continue
                # убираем дубли инфохэша+файла
                cand = dict(m)
                cand.update({
                    "type": "torrent",
                    "provider": torrent["provider"],
                    "tracker": tracker,
                    "topic_id": torrent["topic_id"],
                    "attach_id": torrent.get("attach_id"),
                    "url": torrent["url"],
                    "tracker_verified": True,
                })
                lst = matched.setdefault(track["isrc"], [])
                if not any((c["infohash"], c["files"]) == (cand["infohash"], cand["files"]) for c in lst):
                    lst.append(cand)
                ts["matched_files"] += 1
                rel_key = (tracker, torrent["topic_id"], torrent["infohash"])
                rel = releases.get(rel_key)
                if rel is None:
                    rel = {
                        "tracker": tracker, "provider": torrent["provider"],
                        "topic_id": torrent["topic_id"], "attach_id": torrent.get("attach_id"),
                        "infohash": torrent["infohash"],
                        "magnet": f"magnet:?xt=urn:btih:{torrent['infohash']}",
                        "url": torrent["url"], "name": tp.get("title") or torrent.get("name"),
                        "seeders": torrent.get("seeders", 0), "leechers": torrent.get("leechers", 0),
                        "size_b": torrent.get("size_b", 0),
                        "files_total": torrent.get("files_total", 0),
                        "tracks_matched": 0, "matched_isrcs": [], "quality_hints": [],
                        "sample_files": [],
                    }
                    releases[rel_key] = rel
                rel["tracks_matched"] += 1
                if track["isrc"] not in rel["matched_isrcs"]:
                    rel["matched_isrcs"].append(track["isrc"])
                if cand["quality"] not in rel["quality_hints"]:
                    rel["quality_hints"].append(cand["quality"])
                if len(rel["sample_files"]) < 5:
                    rel["sample_files"].append(cand["files"][0])
                ts["matched_tracks"] += 1
        if (ti + 1) % 20 == 0:
            print(f"  progress targets {ti + 1}/{len(targets)}", flush=True)
    stats["matched_tracks"] = len(matched)
    for tracker in trackers:
        stats["per_tracker"][tracker]["matched_tracks"] = len({
            isrc for isrc, lst in matched.items()
            if any(c["tracker"] == tracker for c in lst)
        })
    rel_list = sorted(releases.values(), key=lambda r: (-r["tracks_matched"], -r["seeders"]))
    return matched, rel_list, stats


def process_kunteynir_topics(targets: list[dict], searcher: TrackerSearcher,
                             artifact_dir: str) -> tuple[dict, list[dict], dict]:
    """Собрать все темы Kunteynir (поиск + известные RT-темы) и матчить все треки."""
    topics_by_tracker: dict[str, list[dict]] = {"rutracker": [], "nnmclub": []}
    seen = {"rutracker": set(), "nnmclub": set()}
    search_stats = {}

    for tracker in ("rutracker", "nnmclub"):
        queries = ["Kunteynir"]
        if tracker == "rutracker":
            queries += ["Kunteynir Основа", "Kunteynir Побочки", "Kunteynir Вес"]
        else:
            queries += ["Паша Техник", "MC Кальмар"]
        for q in queries:
            res = (searcher.search_rutracker(q) if tracker == "rutracker"
                   else searcher.search_nnm(q))
            # Для доп. запросов берём только темы Kunteynir/Кальмар/Техник.
            for tp in res.get("topics") or []:
                if q != "Kunteynir":
                    tn = norm(tp.get("title", ""))
                    if not any(k in tn for k in ("kunteynir", "кальмар", "паша техник")):
                        continue
                if tp["topic_id"] in seen[tracker]:
                    continue
                seen[tracker].add(tp["topic_id"])
                topics_by_tracker[tracker].append(tp)
            search_stats[f"{tracker}:{q}"] = {
                "total": res.get("total"), "topics": len(res.get("topics") or []),
            }

    # Известные темы RuTracker из coverage.json (для полноты дискографий).
    cov = load_json(COVERAGE, {}) or {}
    known = (cov.get("accounts") or {}).get("rutracker_verified_topics") or []
    existing_rt = {tp["topic_id"] for tp in topics_by_tracker["rutracker"]}
    for kt in known:
        tid = int(kt["topic_id"])
        if tid in existing_rt:
            continue
        existing_rt.add(tid)
        topics_by_tracker["rutracker"].append({
            "topic_id": tid,
            "title": kt.get("title") or "",
            "size_b": 0, "seeders": 0, "leechers": 0,
            "url": kt.get("url") or f"{RT_BASE}/viewtopic.php?t={tid}",
        })

    matched: dict[str, list[dict]] = {}
    releases: dict[tuple, dict] = {}
    stats = {"targets": len(targets), "topics": {k: len(v) for k, v in topics_by_tracker.items()},
             "searches": search_stats, "torrents_ok": 0, "matched_tracks": 0}

    for tracker, topics in topics_by_tracker.items():
        for tp in topics:
            torrent = searcher.get_topic_torrent(tracker, tp)
            if not torrent:
                continue
            stats["torrents_ok"] += 1
            index = build_file_index(torrent.get("files") or [])
            rel_key = (tracker, torrent["topic_id"], torrent["infohash"])
            for track in targets:
                artist_norms = [norm(a) for a in (track.get("artists") or []) if norm(a)]
                m = match_track_in_torrent(track, torrent, index, tp.get("title") or "", artist_norms)
                if not m:
                    continue
                cand = dict(m)
                cand.update({
                    "type": "torrent", "provider": torrent["provider"], "tracker": tracker,
                    "topic_id": torrent["topic_id"], "attach_id": torrent.get("attach_id"),
                    "url": torrent["url"], "tracker_verified": True,
                })
                lst = matched.setdefault(track["isrc"], [])
                if not any((c["infohash"], c["files"]) == (cand["infohash"], cand["files"]) for c in lst):
                    lst.append(cand)
                rel = releases.get(rel_key)
                if rel is None:
                    rel = {
                        "tracker": tracker, "provider": torrent["provider"],
                        "topic_id": torrent["topic_id"], "attach_id": torrent.get("attach_id"),
                        "infohash": torrent["infohash"],
                        "magnet": f"magnet:?xt=urn:btih:{torrent['infohash']}",
                        "url": torrent["url"], "name": tp.get("title") or torrent.get("name"),
                        "seeders": torrent.get("seeders", 0), "leechers": torrent.get("leechers", 0),
                        "size_b": torrent.get("size_b", 0),
                        "files_total": torrent.get("files_total", 0),
                        "tracks_matched": 0, "matched_isrcs": [], "quality_hints": [],
                        "sample_files": [],
                    }
                    releases[rel_key] = rel
                rel["tracks_matched"] += 1
                if track["isrc"] not in rel["matched_isrcs"]:
                    rel["matched_isrcs"].append(track["isrc"])
                if cand["quality"] not in rel["quality_hints"]:
                    rel["quality_hints"].append(cand["quality"])
                if len(rel["sample_files"]) < 5:
                    rel["sample_files"].append(cand["files"][0])
    stats["matched_tracks"] = len(matched)
    rel_list = sorted(releases.values(), key=lambda r: (-r["tracks_matched"], -r["seeders"]))
    return matched, rel_list, stats


def merge_matches(dst: dict, src: dict) -> None:
    for isrc, lst in src.items():
        target = dst.setdefault(isrc, [])
        for c in lst:
            if not any((x["infohash"], x["files"]) == (c["infohash"], c["files"]) for x in target):
                target.append(c)


def merge_releases(a: list[dict], b: list[dict]) -> list[dict]:
    by_key = {}
    for r in a + b:
        k = (r.get("tracker"), r.get("topic_id"), r.get("infohash"))
        if k not in by_key:
            by_key[k] = r
    return sorted(by_key.values(), key=lambda r: (-r["tracks_matched"], -r["seeders"]))


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--artifact-dir", default=os.path.join(
        ROOT, "artifacts", "sourcing-cookies-" + datetime.now().strftime("%Y%m%d-%H%M%S")))
    ap.add_argument("--out", default=DEFAULT_OUT)
    ap.add_argument("--mode", choices=["missing", "kunteynir", "both"], default="both")
    ap.add_argument("--pause", type=float, default=1.2)
    ap.add_argument("--max-topics", type=int, default=3,
                    help="максимум тем на трек/трекер в missing-режиме")
    args = ap.parse_args()

    artifact_dir = os.path.abspath(args.artifact_dir)
    raw_dir = os.path.join(artifact_dir, "raw")
    os.makedirs(raw_dir, exist_ok=True)
    for p in (RT_COOKIE, NNM_COOKIE):
        if not os.path.exists(p):
            raise SystemExit(f"cookie file not found: {p}")

    catalog = {e["id"]: e for e in load_jsonl(CATALOG)}
    source_rows = load_jsonl(SOURCES)
    missing, kunts = load_targets(artifact_dir, catalog, source_rows, args.mode)

    log_path = os.path.join(artifact_dir, "search_log.jsonl")
    fetcher = PoliteFetcher(raw_dir, args.pause, log_path)
    searcher = TrackerSearcher(fetcher, raw_dir)

    matched: dict[str, list[dict]] = {}
    releases: list[dict] = []
    stats: dict = {"started_at": now_iso()}

    if missing:
        print(f"[missing] targets: {len(missing)}", flush=True)
        m, r, st = process_candidates(missing, searcher, ["rutracker", "nnmclub"], artifact_dir,
                                      max_topics_per_track=max(1, args.max_topics))
        merge_matches(matched, m)
        releases = merge_releases(releases, r)
        stats["missing"] = st
        print(f"[missing] matched tracks: {len(m)}", flush=True)

    if kunts:
        print(f"[kunteynir] targets: {len(kunts)}", flush=True)
        m, r, st = process_kunteynir_topics(kunts, searcher, artifact_dir)
        k_matched = len(m)
        merge_matches(matched, m)
        releases = merge_releases(releases, r)
        stats["kunteynir"] = st
        print(f"[kunteynir] matched tracks: {k_matched}", flush=True)

    stats.update({
        "finished_at": now_iso(),
        "targets_missing": len(missing),
        "targets_kunteynir": len(kunts),
        "matched_tracks": len(matched),
        "matched_files": sum(len(v) for v in matched.values()),
        "releases": len(releases),
        "http_requests": fetcher.requests,
    })

    out_obj = {
        "generated_at": now_iso(),
        "source": "tracker_cookie_search.py (RuTracker/NNM-Club cookies via curl -b; cookies not logged)",
        "matched_tracks": matched,
        "releases": releases,
        "stats": stats,
    }
    os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
    tmp = args.out + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(out_obj, f, ensure_ascii=False, indent=1)
    os.replace(tmp, args.out)
    with open(os.path.join(artifact_dir, "tracker_matches.json"), "w", encoding="utf-8") as f:
        json.dump(out_obj, f, ensure_ascii=False, indent=1)
    print(f"written: {args.out} ({len(matched)} tracks, {len(releases)} releases, {fetcher.requests} requests)")


if __name__ == "__main__":
    main()
