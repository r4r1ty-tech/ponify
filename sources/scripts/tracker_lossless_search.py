#!/usr/bin/env python3
"""Поиск LOSSLESS-раздач (FLAC/ALAC/WAV/APE/WV) на RuTracker и NNM-Club.

Работает поверх `tracker_cookie_search.py` (переиспользует парсеры, bencode,
нормализацию/матчинг и PoliteFetcher), не меняя его. Cookies передаются только
через `curl -b <path>`; значения cookie не читаются и не логируются.

Что делает:
  1. Берёт из `sources/sources.jsonl` треки с `coverage_class != "lossless"`.
  2. Группирует по артисту, ищет раздачи на RuTracker и NNM-Club по артисту,
     а затем по проблемным альбомам (и точечно по треку для приоритетных).
  3. Отбирает только темы с lossless-признаками в названии (FLAC/ALAC/lossless/
     WAV/AIFF/APE/WV/CD-Rip/tracks+.cue/image+.cue/Hi-Res), игнорируя MP3-only.
  4. По каждой отобранной теме скачивает .torrent (сырьё сохраняется в
     artifact-dir/raw/...), парсит файл-лист + infohash и матчит треки каталога
     (как `match_track_in_torrent`), отбрасывая lossy-файлы и live/remix-версии.
  5. Мержит найденное в `sources/work/tracker_matches.json`, не теряя старые
     матчи/раздачи и не дублируя по (infohash, files).

Режим вежливости: `nice -n 19`, пауза 1-2 с между сетевыми запросами, без
параллельных запросов, при 403/429 пауза и один повтор. Аудио не скачивается.
Поддерживает `--time-budget` и resume по state.json в artifact-dir.
"""
from __future__ import annotations

import argparse
import copy
import json
import os
import re
import shutil
import sys
import time
import urllib.parse
from collections import Counter, defaultdict
from datetime import datetime, timezone

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, "..", ".."))
sys.path.insert(0, HERE)

from match_v2 import AUDIO_EXT, LOSSLESS_EXT, norm  # noqa: E402
from tracker_cookie_search import (  # noqa: E402
    CATALOG,
    DEFAULT_OUT,
    NNM_BASE,
    NNM_COOKIE,
    RT_BASE,
    RT_COOKIE,
    SOURCES,
    PoliteFetcher,
    TrackerSearcher,
    artist_token_in,
    build_file_index,
    decode_html,
    load_json,
    load_jsonl,
    match_track_in_torrent,
    now_iso,
    parse_nnm_search,
    parse_rt_search,
    parse_torrent,
    sha1_short,
)

# Приоритетные артисты из задачи (явный рок + крупные по числу треков).
PRIORITY_ARTISTS = [
    "The Breeders", "Pixies", "L7", "Agent Orange", "The Velvet Underground",
    "NYUSHA", "Mashina Vremeni", "Zemfira", "Sergey Trofimov", "OBLADAET",
    "AQUAKEY", "Овсянкин", "Big Baby Tape", "Playboi Carti", "Polumyagkiye",
    "WHITENER", "VampViolence", "Valentin Strykalo", "FACE", "ROCKET", "Платина",
    "Heymylan", "n01r", "УННВ", "9mice", "Ежемесячные", "Metox", "LIL KRYSTALLL",
]

LOSSLESS_TITLE_RE = re.compile(
    r"(?i)(?:"
    r"\bflac\b|\balac\b|\blossless\b|\bwav\b|\baiff?\b|\bape\b|\bwv\b|wavpack|"
    r"\bdsf\b|\bdsd\b|cd[\s-]?rip|tracks\s*\+\s*\.?cue|image\s*\+\s*\.?cue|"
    r"hi[\s-]?res|\[tr24\]|\[of\]|\[sm\]"
    r")"
)
LOSSLESS_STRONG_RE = re.compile(
    r"(?i)(?:\bflac\b|\balac\b|\blossless\b|\bwav\b|\baiff?\b|\bape\b|\bwv\b|wavpack)"
)
MP3_ONLY_RE = re.compile(r"(?i)\bmp3\b")
VIDEO_ONLY_RE = re.compile(
    r"(?i)\b(?:dvdrip|satrip|webrip|web-dl|bdrip|hdrip|tvrip|x264|x265|divx|xvid|hdtv|mkv)\b"
)
ALT_TOKENS = ("live", "remix", "rmx", "instrumental", "karaoke", "acoustic", "demo", "cover")


def make_logger(path: str):
    os.makedirs(os.path.dirname(path), exist_ok=True)

    def log(event: str, **fields) -> None:
        rec = {"ts": now_iso(), "event": event, **fields}
        with open(path, "a", encoding="utf-8") as f:
            f.write(json.dumps(rec, ensure_ascii=False) + "\n")

    return log


class RobustFetcher(PoliteFetcher):
    """PoliteFetcher + пауза/повтор при 403/429/503 (без долбёжки)."""

    def get(self, *args, **kwargs):
        res = super().get(*args, **kwargs)
        if res.get("status") in (403, 429, 503):
            time.sleep(15.0)
            res = super().get(*args, **kwargs)
            if res.get("status") in (403, 429, 503):
                time.sleep(30.0)
        return res


def is_lossless_title(title: str) -> bool:
    t = title or ""
    if not LOSSLESS_TITLE_RE.search(t):
        return False
    if MP3_ONLY_RE.search(t) and not LOSSLESS_STRONG_RE.search(t):
        return False
    if VIDEO_ONLY_RE.search(t) and not LOSSLESS_STRONG_RE.search(t):
        return False
    return True


def is_alt_version(rec: dict, track: dict, release_title: str) -> bool:
    title_n = norm(track.get("title") or "")
    album_n = norm(track.get("album") or "")
    release_n = norm(release_title or "")
    # трибьюты/кавер-сборники ("Asphalt Orchestra Plays Pixies"), караоке и т.п.
    if re.search(r"\b(?:tribute|karaoke|in the style of|кавер|каверы)\b", release_n):
        return True
    for a in (track.get("artists") or []):
        an = norm(a)
        if an and re.search(r"\bplays\s+" + re.escape(an) + r"\b", release_n):
            return True
    for raw in (rec.get("base") or "", rec.get("path") or "", release_title or ""):
        sn = norm(raw)
        if re.search(r"\b(?:tribute|karaoke|in the style of|кавер)\b", sn):
            return True
        for tok in ALT_TOKENS:
            if re.search(r"\b" + tok + r"\b", sn):
                if not re.search(r"\b" + tok + r"\b", title_n) and not re.search(r"\b" + tok + r"\b", album_n):
                    return True
    return False


def _custom_search(searcher: TrackerSearcher, tracker: str, query: str, page: int) -> dict:
    """Поиск с пагинацией (page=1 кэшируется штатным TrackerSearcher)."""
    if page == 1:
        return (searcher.search_rutracker(query) if tracker == "rutracker"
                else searcher.search_nnm(query))
    key = (tracker, query, page)
    cache = searcher.search_cache
    if key in cache:
        return cache[key]
    start = (page - 1) * 50
    if tracker == "rutracker":
        url = (f"{RT_BASE}/tracker.php?nm="
               + urllib.parse.quote(query, safe="", encoding="utf-8")
               + f"&start={start}")
        out = searcher._path("rutracker", "search", f"{sha1_short(query)}_p{page}.html")
        res = searcher.fetcher.get(url, RT_COOKIE, out,
                                   label=f"rt_search_p{page}:{query[:60]}", reuse=True)
        parser = parse_rt_search
    else:
        url = (f"{NNM_BASE}/tracker.php?nm="
               + urllib.parse.quote(query, safe="", encoding="utf-8")
               + f"&start={start}")
        out = searcher._path("nnmclub", "search", f"{sha1_short(query)}_p{page}.html")
        res = searcher.fetcher.get(url, NNM_COOKIE, out,
                                   label=f"nnm_search_p{page}:{query[:60]}", reuse=True)
        parser = parse_nnm_search
    parsed = {"total": None, "topics": []}
    if res["status"] in (200, 0) and os.path.exists(out):
        try:
            parsed = parser(open(out, "rb").read())
        except Exception as e:
            parsed["error"] = str(e)
    parsed["query"] = query
    parsed["tracker"] = tracker
    parsed["page"] = page
    cache[key] = parsed
    return parsed


class LosslessTopicFetcher:
    """Скачивает .torrent напрямую по id темы/вложения (без лишнего HTML темы)."""

    def __init__(self, searcher: TrackerSearcher):
        self.searcher = searcher
        self.cache: dict[tuple, dict | None] = {}

    def fetch(self, tracker: str, topic: dict) -> dict | None:
        tid = int(topic["topic_id"])
        key = (tracker, tid, topic.get("attach_id"))
        if key in self.cache:
            return self.cache[key]
        searcher = self.searcher
        fetcher = searcher.fetcher
        raw_dir = searcher.raw_dir
        attach_id = topic.get("attach_id")
        if tracker == "rutracker":
            torrent_path = os.path.join(raw_dir, "rutracker", "torrents", f"{tid}.torrent")
            os.makedirs(os.path.dirname(torrent_path), exist_ok=True)
            dl_url = f"{RT_BASE}/dl.php?t={tid}"
            res = fetcher.get(dl_url, RT_COOKIE, torrent_path,
                              referer=topic["url"], label=f"rt_torrent:{tid}", reuse=True)
        else:
            if not attach_id:
                topic_html = os.path.join(raw_dir, "nnmclub", "topics", f"{tid}.html")
                os.makedirs(os.path.dirname(topic_html), exist_ok=True)
                fetcher.get(topic["url"], NNM_COOKIE, topic_html,
                            label=f"nnm_topic:{tid}", reuse=True)
                if os.path.exists(topic_html):
                    ht = decode_html(open(topic_html, "rb").read())
                    m = re.search(r"download\.php\?id=(\d+)", ht)
                    if m:
                        attach_id = int(m.group(1))
                        topic["attach_id"] = attach_id
            if not attach_id:
                self.cache[key] = None
                return None
            torrent_path = os.path.join(raw_dir, "nnmclub", "torrents", f"{attach_id}.torrent")
            os.makedirs(os.path.dirname(torrent_path), exist_ok=True)
            dl_url = f"{NNM_BASE}/download.php?id={attach_id}"
            res = fetcher.get(dl_url, NNM_COOKIE, torrent_path,
                              referer=topic["url"], follow_redirects=True,
                              label=f"nnm_torrent:{attach_id}", reuse=True)
        if res["status"] not in (200, 0):
            self.cache[key] = None
            return None
        parsed = parse_torrent(torrent_path)
        if not parsed:
            self.cache[key] = None
            return None
        parsed.update({
            "topic_id": tid,
            "attach_id": attach_id,
            "title": topic.get("title") or parsed.get("name") or "",
            "url": topic["url"],
            "tracker": tracker,
            "provider": "rutracker" if tracker == "rutracker" else "nnm-club",
            "seeders": int(topic.get("seeders", 0) or 0),
            "leechers": int(topic.get("leechers", 0) or 0),
            "files_total": len(parsed.get("files", [])),
        })
        self.cache[key] = parsed
        return parsed


class State:
    """Состояние поиска для resume между запусками (без секретов)."""

    def __init__(self, path: str):
        self.path = path
        self.data = load_json(path, None)
        if not self.data:
            self.data = {
                "started_at": now_iso(),
                "processed_artists": [],
                "processed_topics": [],
                "processed_albums": [],
                "matched_tracks": {},
                "releases": {},
                "stats": {
                    "artists_total": 0, "artists_done": 0, "searches": 0,
                    "topics_seen": 0, "topics_lossless": 0, "topics_fetched": 0,
                    "torrents_parsed": 0, "matched_candidates": 0, "matched_tracks": 0,
                    "per_tracker": {
                        "rutracker": {"searches": 0, "topics_fetched": 0, "matched_candidates": 0},
                        "nnmclub": {"searches": 0, "topics_fetched": 0, "matched_candidates": 0},
                    },
                },
            }
        self._processed_artists = set(self.data["processed_artists"])
        self._processed_topics = set(self.data["processed_topics"])
        self._processed_albums = set(self.data["processed_albums"])

    def save(self) -> None:
        self.data["processed_artists"] = sorted(self._processed_artists)
        self.data["processed_topics"] = sorted(self._processed_topics)
        self.data["processed_albums"] = sorted(self._processed_albums)
        tmp = self.path + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(self.data, f, ensure_ascii=False, indent=1)
        os.replace(tmp, self.path)

    def artist_done(self, key: str) -> bool:
        return key in self._processed_artists

    def mark_artist_done(self, key: str) -> None:
        self._processed_artists.add(key)
        self.data["stats"]["artists_done"] = len(self._processed_artists)

    def topic_done(self, key: str) -> bool:
        return key in self._processed_topics

    def mark_topic_done(self, key: str) -> None:
        self._processed_topics.add(key)

    def album_done(self, key: str) -> bool:
        return key in self._processed_albums

    def mark_album_done(self, key: str) -> None:
        self._processed_albums.add(key)


def track_is_lossless_covered(isrc: str, base_matches: dict, state: State) -> bool:
    for c in (base_matches.get(isrc) or []):
        if c.get("lossless"):
            return True
    for c in ((state.data["matched_tracks"].get(isrc)) or []):
        if c.get("lossless"):
            return True
    return False


def add_candidate(state: State, log, track: dict, torrent: dict, cand: dict) -> bool:
    """Добавить lossless-кандидата в state (с дедупликацией по infohash+files)."""
    isrc = track["isrc"]
    lst = state.data["matched_tracks"].setdefault(isrc, [])
    if any((c.get("infohash"), c.get("files")) == (cand.get("infohash"), cand.get("files"))
           for c in lst):
        return False
    lst.append(cand)
    state.data["stats"]["matched_candidates"] += 1
    state.data["stats"]["matched_tracks"] = len(state.data["matched_tracks"])
    state.data["stats"]["per_tracker"][torrent["tracker"]]["matched_candidates"] += 1
    rel_key = f"{torrent['tracker']}:{torrent['topic_id']}:{torrent['infohash']}"
    releases = state.data["releases"]
    rel = releases.get(rel_key)
    if rel is None:
        rel = {
            "tracker": torrent["tracker"], "provider": torrent["provider"],
            "topic_id": torrent["topic_id"], "attach_id": torrent.get("attach_id"),
            "infohash": torrent["infohash"],
            "magnet": f"magnet:?xt=urn:btih:{torrent['infohash']}",
            "url": torrent["url"], "name": torrent.get("title") or torrent.get("name"),
            "seeders": torrent.get("seeders", 0), "leechers": torrent.get("leechers", 0),
            "size_b": torrent.get("size_b", 0),
            "files_total": torrent.get("files_total", 0),
            "tracks_matched": 0, "matched_isrcs": [], "quality_hints": [],
            "sample_files": [],
        }
        releases[rel_key] = rel
    if isrc not in rel["matched_isrcs"]:
        rel["matched_isrcs"].append(isrc)
        rel["tracks_matched"] = len(rel["matched_isrcs"])
    if cand["quality"] not in rel["quality_hints"]:
        rel["quality_hints"].append(cand["quality"])
    if len(rel["sample_files"]) < 5:
        rel["sample_files"].append(cand["files"][0])
    log("match_added", isrc=isrc, title=track.get("title"), artist=track.get("artists"),
        tracker=torrent["tracker"], topic_id=torrent["topic_id"],
        infohash=torrent["infohash"], quality=cand["quality"],
        file=cand["files"][0], album_match=cand.get("album_match"),
        match_type=cand.get("match_type"), trust=cand.get("trust"))
    return True


def topic_relevance(tp: dict, tracks: list[dict], artist_norm: str) -> tuple:
    tn = norm(tp.get("title") or "")
    album_norms = [norm(t.get("album") or "") for t in tracks]
    title_norms = [norm(t.get("title") or "") for t in tracks]
    artist_hit = artist_token_in(artist_norm, tn)
    album_hit = any(a and len(a) >= 3 and artist_token_in(a, tn) for a in album_norms)
    track_hit = any(t and len(t) >= 4 and artist_token_in(t, tn) for t in title_norms)
    discog = any(w in tn for w in ("дискограф", "discography", "collection", "антолог", "anthology"))
    lossless = is_lossless_title(tp.get("title") or "")
    return (
        int(lossless),
        int(album_hit or track_hit or discog),
        int(album_hit),
        int(track_hit),
        int(artist_hit),
        int(tp.get("seeders", 0) or 0),
        int(tp.get("size_b", 0) or 0),
    )


def select_topics(topics: list[dict], tracks: list[dict], artist: str, *,
                  max_topics: int, tracker: str, state: State,
                  base_topic_ids: set[int], log) -> list[dict]:
    artist_norm = norm(artist)
    out = []
    for tp in topics:
        title = tp.get("title") or ""
        if not is_lossless_title(title):
            continue
        state.data["stats"]["topics_lossless"] += 1
        tn = norm(title)
        attr_hit = artist_token_in(artist_norm, tn)
        albums = [norm(t.get("album") or "") for t in tracks]
        titles = [norm(t.get("title") or "") for t in tracks]
        other_hit = any(a and len(a) >= 3 and artist_token_in(a, tn) for a in albums) or \
            any(t and len(t) >= 4 and artist_token_in(t, tn) for t in titles) or \
            any(w in tn for w in ("дискограф", "discography", "collection", "антолог"))
        if not (attr_hit or other_hit):
            continue
        tid = int(tp["topic_id"])
        if tid in base_topic_ids:
            continue
        if state.topic_done(f"{tracker}:{tid}"):
            continue
        out.append(tp)
    out.sort(key=lambda tp: topic_relevance(tp, tracks, artist_norm), reverse=True)
    return out[:max_topics]


def process_topics_for_tracks(topic_fetcher: LosslessTopicFetcher, tracker: str,
                              topics: list[dict], tracks: list[dict], state: State,
                              log, deadline: float | None) -> tuple[int, bool]:
    added_total = 0
    interrupted = False
    for tp in topics:
        if deadline and time.monotonic() >= deadline:
            log("time_budget_hit", phase="topic", tracker=tracker, topic_id=tp.get("topic_id"))
            interrupted = True
            break
        tid = int(tp["topic_id"])
        tkey = f"{tracker}:{tid}"
        if state.topic_done(tkey):
            continue
        torrent = topic_fetcher.fetch(tracker, tp)
        state.mark_topic_done(tkey)
        state.data["stats"]["topics_fetched"] += 1
        state.data["stats"]["per_tracker"][tracker]["topics_fetched"] += 1
        if not torrent:
            log("torrent_failed", tracker=tracker, topic_id=tid, title=tp.get("title"))
            continue
        state.data["stats"]["torrents_parsed"] += 1
        index = build_file_index(torrent.get("files") or [])
        if not index.get("all_recs"):
            log("topic_no_audio", tracker=tracker, topic_id=tid, title=tp.get("title"))
            continue
        n_added = 0
        for track in tracks:
            artist_norms = [norm(a) for a in (track.get("artists") or []) if norm(a)]
            m = match_track_in_torrent(track, torrent, index, tp.get("title") or "",
                                       artist_norms)
            if not m or not m.get("lossless"):
                continue
            rec_path = m["files"][0]
            rec = next((r for r in index["all_recs"] if r["path"] == rec_path), None)
            if rec and is_alt_version(rec, track, tp.get("title") or ""):
                log("match_rejected_alt", isrc=track.get("isrc"), title=track.get("title"),
                    tracker=tracker, topic_id=tid, file=rec_path)
                continue
            cand = dict(m)
            cand.update({
                "type": "torrent", "provider": torrent["provider"], "tracker": tracker,
                "topic_id": torrent["topic_id"], "attach_id": torrent.get("attach_id"),
                "url": torrent["url"], "tracker_verified": True,
            })
            if add_candidate(state, log, track, torrent, cand):
                n_added += 1
        added_total += n_added
        log("topic_processed", tracker=tracker, topic_id=tid, title=tp.get("title"),
            files_total=torrent.get("files_total"), matched=n_added,
            infohash=torrent["infohash"])
    return added_total, interrupted


def run_search(searcher: TrackerSearcher, tracker: str, query: str, pages: int,
               state: State, log) -> list[dict]:
    all_topics = []
    seen = set()
    for page in range(1, pages + 1):
        res = _custom_search(searcher, tracker, query, page)
        state.data["stats"]["searches"] += 1
        state.data["stats"]["per_tracker"][tracker]["searches"] += 1
        topics = res.get("topics") or []
        state.data["stats"]["topics_seen"] += len(topics)
        log("search", tracker=tracker, query=query, page=page,
            total=res.get("total"), topics=len(topics))
        new = 0
        for tp in topics:
            if tp["topic_id"] in seen:
                continue
            seen.add(tp["topic_id"])
            all_topics.append(tp)
            new += 1
        total = res.get("total")
        if new == 0 or (total is not None and len(all_topics) >= int(total)) or not topics:
            break
    return all_topics


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--artifact-dir", default=os.path.join(
        ROOT, "artifacts", "lossless-search-" + datetime.now().strftime("%Y%m%d-%H%M%S")))
    ap.add_argument("--out", default=DEFAULT_OUT)
    ap.add_argument("--pause", type=float, default=1.2)
    ap.add_argument("--time-budget", type=float, default=0.0,
                    help="секунд на этот запуск (0 = без лимита); состояние сохраняется")
    ap.add_argument("--max-artists", type=int, default=0, help="0 = все артисты")
    ap.add_argument("--artists", default="", help="список артистов через запятую (фильтр)")
    ap.add_argument("--max-topics", type=int, default=5,
                    help="максимум lossless-тем на артиста/трекер (обычные)")
    ap.add_argument("--priority-topics", type=int, default=14,
                    help="максимум тем на артиста/трекер для приоритетных")
    ap.add_argument("--max-pages", type=int, default=2,
                    help="страниц поиска артиста (обычные)")
    ap.add_argument("--priority-pages", type=int, default=3)
    ap.add_argument("--max-album-topics", type=int, default=3)
    ap.add_argument("--max-album-queries", type=int, default=500,
                    help="лимит поисковых запросов 'артист альбом' на этот запуск (0 = без лимита)")
    ap.add_argument("--no-album-queries", action="store_true")
    ap.add_argument("--max-title-queries", type=int, default=30,
                    help="лимит запросов по треку для приоритетных артистов на запуск")
    ap.add_argument("--report-only", action="store_true",
                    help="только слить state в --out и напечатать статистику")
    args = ap.parse_args()

    artifact_dir = os.path.abspath(args.artifact_dir)
    raw_dir = os.path.join(artifact_dir, "raw")
    os.makedirs(raw_dir, exist_ok=True)
    for p in (RT_COOKIE, NNM_COOKIE):
        if not os.path.exists(p):
            raise SystemExit(f"cookie file not found: {p}")

    log_path = os.path.join(artifact_dir, "run_log.jsonl")
    log = make_logger(log_path)
    state_path = os.path.join(artifact_dir, "state.json")

    catalog = {e["id"]: e for e in load_jsonl(CATALOG)}
    source_rows = load_jsonl(SOURCES)
    base_raw = load_json(args.out, {}) or {}
    base_matches = base_raw.get("matched_tracks") or {}
    base_releases = base_raw.get("releases") or []
    base_release_keys = {(r.get("tracker"), int(r.get("topic_id") or 0), r.get("infohash"))
                         for r in base_releases}
    base_topic_ids_by_tracker = defaultdict(set)
    for tr, tid, _ih in base_release_keys:
        base_topic_ids_by_tracker[tr].add(tid)

    # backup старого tracker_matches.json (только при первом запуске в artifact-dir)
    backup_dir = os.path.join(artifact_dir, "backup")
    os.makedirs(backup_dir, exist_ok=True)
    backup_path = os.path.join(backup_dir, "tracker_matches.json")
    if os.path.exists(args.out) and not os.path.exists(backup_path):
        shutil.copy2(args.out, backup_path)
        log("backup_created", path=os.path.relpath(backup_path, ROOT))

    # цели: треки с coverage_class != lossless
    non_lossless_rows = [r for r in source_rows if r.get("coverage_class") != "lossless"]
    by_artist: dict[str, list[dict]] = defaultdict(list)
    for r in non_lossless_rows:
        e = catalog.get(r["id"]) or {}
        artists = e.get("artists") or r.get("artists") or [""]
        primary = artists[0] if artists else ""
        by_artist[primary].append({
            "id": e.get("id") or r["id"], "isrc": e.get("isrc") or r["isrc"],
            "title": e.get("title") or r.get("title"), "artists": artists,
            "album": e.get("album") or r.get("album"),
            "duration_ms": e.get("duration_ms") or r.get("duration_ms"),
        })

    priority_lower = {a.lower(): i for i, a in enumerate(PRIORITY_ARTISTS)}
    artist_keys = sorted(
        by_artist.keys(),
        key=lambda a: (0, priority_lower[a.lower()]) if a.lower() in priority_lower
        else (1, -len(by_artist[a]), a.lower()),
    )
    if args.artists.strip():
        wanted = {x.strip().lower() for x in args.artists.split(",") if x.strip()}
        artist_keys = [a for a in artist_keys if a.lower() in wanted]
    if args.max_artists > 0:
        artist_keys = artist_keys[:args.max_artists]

    state = State(state_path)
    state.data["stats"]["artists_total"] = len(artist_keys)
    log("run_start", artifact_dir=os.path.relpath(artifact_dir, ROOT), artists=len(artist_keys),
        non_lossless_tracks=len(non_lossless_rows), pause=args.pause,
        time_budget=args.time_budget, resume_processed=len(state._processed_artists))

    fetcher = RobustFetcher(raw_dir, args.pause, os.path.join(artifact_dir, "search_log.jsonl"))
    searcher = TrackerSearcher(fetcher, raw_dir)
    topic_fetcher = LosslessTopicFetcher(searcher)
    deadline = time.monotonic() + args.time_budget if args.time_budget > 0 else None
    album_queries_this_run = 0
    title_queries_this_run = 0
    started = time.monotonic()

    def out_of_time() -> bool:
        return bool(deadline and time.monotonic() >= deadline)

    if not args.report_only:
        for ai, artist in enumerate(artist_keys):
            if out_of_time():
                log("time_budget_hit", phase="artist_loop", artist=artist)
                break
            akey = artist.lower()
            if state.artist_done(akey):
                continue
            tracks = by_artist[artist]
            is_priority = artist.lower() in priority_lower
            log("artist_start", artist=artist, tracks=len(tracks), priority=is_priority,
                progress=f"{ai + 1}/{len(artist_keys)}")
            interrupted = False

            # --- Phase 1: поиск по артисту ---
            for tracker in ("rutracker", "nnmclub"):
                if out_of_time():
                    interrupted = True
                    break
                if (tracker == "nnmclub"
                        and all(track_is_lossless_covered(t["isrc"], base_matches, state)
                                for t in tracks)):
                    log("tracker_skipped_all_covered", artist=artist, tracker=tracker)
                    continue
                pages = args.priority_pages if is_priority else args.max_pages
                topics = run_search(searcher, tracker, artist, pages, state, log)
                selected = select_topics(
                    topics, tracks, artist,
                    max_topics=args.priority_topics if is_priority else args.max_topics,
                    tracker=tracker, state=state,
                    base_topic_ids=base_topic_ids_by_tracker[tracker], log=log,
                )
                log("topics_selected", artist=artist, tracker=tracker,
                    lossless=sum(1 for t in topics if is_lossless_title(t.get("title") or "")),
                    selected=len(selected), topics_total=len(topics))
                _added, interrupted = process_topics_for_tracks(
                    topic_fetcher, tracker, selected, tracks, state, log, deadline)
                if interrupted:
                    break

            # --- Phase 2: поиск по альбомам ---
            if not interrupted and not args.no_album_queries:
                album_groups = defaultdict(list)
                for t in tracks:
                    album_groups[(t.get("album") or "").strip()].append(t)
                album_items = sorted(
                    album_groups.items(),
                    key=lambda kv: (-len(kv[1]), kv[0].lower()),
                )
                for album, atracks in album_items:
                    if out_of_time():
                        interrupted = True
                        break
                    album_n = norm(album)
                    if not album_n or len(album_n) < 2:
                        continue
                    if len(atracks) < 2 and not is_priority:
                        continue
                    # если все треки альбома уже покрыты lossless — не ищем
                    if all(track_is_lossless_covered(t["isrc"], base_matches, state)
                           for t in atracks):
                        continue
                    for tracker in ("rutracker", "nnmclub"):
                        akey_album = f"{tracker}:{artist.lower()}|{album.lower()}"
                        if state.album_done(akey_album):
                            continue
                        if args.max_album_queries and album_queries_this_run >= args.max_album_queries:
                            break
                        if out_of_time():
                            interrupted = True
                            break
                        q = f"{artist} {album}".strip()
                        album_queries_this_run += 1
                        topics = run_search(searcher, tracker, q, 1, state, log)
                        selected = select_topics(
                            topics, atracks, artist,
                            max_topics=args.max_album_topics, tracker=tracker,
                            state=state, base_topic_ids=base_topic_ids_by_tracker[tracker],
                            log=log,
                        )
                        # для альбомного запроса требуем совпадение альбома или трека
                        selected = [
                            tp for tp in selected
                            if (artist_token_in(norm(artist), norm(tp.get("title") or ""))
                                and (artist_token_in(album_n, norm(tp.get("title") or ""))
                                     or any(artist_token_in(norm(t.get("title") or ""),
                                                            norm(tp.get("title") or ""))
                                            for t in atracks if len(norm(t.get("title") or "")) >= 4)
                                     or any(w in norm(tp.get("title") or "")
                                            for w in ("дискограф", "discography"))))
                        ]
                        _added, interrupted = process_topics_for_tracks(
                            topic_fetcher, tracker, selected, atracks, state, log, deadline)
                        if interrupted:
                            break
                        state.mark_album_done(akey_album)
                    if interrupted:
                        break

            # --- Phase 3: точечные запросы по треку (приоритетные, не покрытые) ---
            if not interrupted and is_priority and args.max_title_queries:
                for t in tracks:
                    if out_of_time() or title_queries_this_run >= args.max_title_queries:
                        if out_of_time():
                            interrupted = True
                        break
                    if track_is_lossless_covered(t["isrc"], base_matches, state):
                        continue
                    for tracker in ("rutracker", "nnmclub"):
                        if out_of_time() or title_queries_this_run >= args.max_title_queries:
                            if out_of_time():
                                interrupted = True
                            break
                        q = f"{artist} {t.get('title')}".strip()
                        title_queries_this_run += 1
                        topics = run_search(searcher, tracker, q, 1, state, log)
                        selected = select_topics(
                            topics, [t], artist,
                            max_topics=2, tracker=tracker, state=state,
                            base_topic_ids=base_topic_ids_by_tracker[tracker], log=log,
                        )
                        t_norm = norm(t.get("title") or "")
                        selected = [
                            tp for tp in selected
                            if artist_token_in(norm(artist), norm(tp.get("title") or ""))
                            and (len(t_norm) < 4 or artist_token_in(t_norm, norm(tp.get("title") or "")))
                        ]
                        _added, interrupted = process_topics_for_tracks(
                            topic_fetcher, tracker, selected, [t], state, log, deadline)
                        if interrupted:
                            break
                    if interrupted:
                        break

            if interrupted:
                state.save()
                log("artist_interrupted", artist=artist)
                break
            state.mark_artist_done(akey)
            state.save()
            if (ai + 1) % 10 == 0:
                print(f"[{ai + 1}/{len(artist_keys)}] {artist}: state saved "
                      f"(matches={len(state.data['matched_tracks'])}, "
                      f"requests={fetcher.requests}, elapsed={time.monotonic() - started:.0f}s)",
                      flush=True)

    # --- merge state -> out (без потери старых матчей/раздач и без дублей) ---
    merged_matches = {isrc: list(lst) for isrc, lst in base_matches.items()}
    new_isrcs = set()
    for isrc, lst in state.data["matched_tracks"].items():
        target = merged_matches.setdefault(isrc, [])
        for c in lst:
            if not any((x.get("infohash"), x.get("files")) == (c.get("infohash"), c.get("files"))
                       for x in target):
                target.append(c)
                new_isrcs.add(isrc)
    # releases: base + state, пересчёт счётчиков по merged_matches
    rel_by_key = {}
    for r in base_releases:
        k = (r.get("tracker"), int(r.get("topic_id") or 0), r.get("infohash"))
        rel_by_key[k] = copy.deepcopy(r)
    for rel_key, r in state.data["releases"].items():
        k = (r.get("tracker"), int(r.get("topic_id") or 0), r.get("infohash"))
        if k not in rel_by_key:
            rel_by_key[k] = copy.deepcopy(r)
    counts = Counter()
    isrc_sets = defaultdict(set)
    for isrc, lst in merged_matches.items():
        for c in lst:
            k = (c.get("tracker"), int(c.get("topic_id") or 0), c.get("infohash"))
            if k[0] and k[1] and k[2] and k in rel_by_key:
                counts[k] += 1
                isrc_sets[k].add(isrc)
    for k, r in rel_by_key.items():
        if k in counts:
            r["tracks_matched"] = counts[k]
            r["matched_isrcs"] = sorted(isrc_sets[k])
    merged_releases = sorted(rel_by_key.values(),
                             key=lambda r: (-int(r.get("tracks_matched") or 0),
                                            -int(r.get("seeders") or 0)))

    stats = dict(base_raw.get("stats") or {})
    stats.update({
        "lossless_search_finished_at": now_iso(),
        "lossless_search_stats": state.data["stats"],
        "lossless_search_http_requests_total": (stats.get("lossless_search_http_requests_total", 0)
                                                + fetcher.requests),
    })
    out_obj = {
        "generated_at": now_iso(),
        "source": ("tracker_cookie_search.py + tracker_lossless_search.py "
                   "(RuTracker/NNM-Club cookies via curl -b; cookies not logged)"),
        "matched_tracks": merged_matches,
        "releases": merged_releases,
        "stats": stats,
    }
    os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
    tmp = args.out + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(out_obj, f, ensure_ascii=False, indent=1)
    os.replace(tmp, args.out)
    state.save()

    # сводка
    new_lossless_by_artist = Counter()
    new_lossless_quality = Counter()
    base_isrc_lossless = {isrc for isrc, lst in base_matches.items()
                          if any(c.get("lossless") for c in lst)}
    final_isrc_lossless = {isrc for isrc, lst in merged_matches.items()
                           if any(c.get("lossless") for c in lst)}
    added_lossless_isrcs = final_isrc_lossless - base_isrc_lossless
    for isrc in added_lossless_isrcs:
        cands = [c for c in merged_matches[isrc] if c.get("lossless")]
        best = max(cands, key=lambda c: c.get("trust", 0))
        new_lossless_quality[best.get("quality")] += 1
    isrc_to_track = {e["isrc"]: e for e in catalog.values()}
    for isrc in added_lossless_isrcs:
        e = isrc_to_track.get(isrc)
        if e:
            new_lossless_by_artist[(e.get("artists") or [""])[0]] += 1
    summary = {
        "finished_at": now_iso(),
        "artists_done": len(state._processed_artists),
        "http_requests_this_run": fetcher.requests,
        "total_tracker_matches_tracks": len(merged_matches),
        "total_tracker_releases": len(merged_releases),
        "base_lossless_tracks": len(base_isrc_lossless),
        "final_lossless_tracks": len(final_isrc_lossless),
        "new_lossless_tracks": len(added_lossless_isrcs),
        "new_lossless_quality": dict(new_lossless_quality),
        "new_lossless_by_artist": dict(new_lossless_by_artist.most_common()),
    }
    with open(os.path.join(artifact_dir, "summary.json"), "w", encoding="utf-8") as f:
        json.dump(summary, f, ensure_ascii=False, indent=1)
    log("run_end", **{k: v for k, v in summary.items() if k != "new_lossless_by_artist"})
    print(json.dumps({k: v for k, v in summary.items()
                      if k != "new_lossless_by_artist"}, ensure_ascii=False, indent=1), flush=True)
    print(f"written: {args.out} ({len(merged_matches)} tracks, {len(merged_releases)} releases)")
    if summary["new_lossless_by_artist"]:
        print("new lossless by artist:", summary["new_lossless_by_artist"], flush=True)


if __name__ == "__main__":
    main()
