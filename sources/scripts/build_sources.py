#!/usr/bin/env python3
"""Сборка карты источников Spotik:
  - /home/alex/dev/spotik/sources/sources.jsonl  (одна строка на трек)
  - /home/alex/dev/spotik/sources/coverage.json   (сводка покрытия)
Не качает аудио, не меняет catalog.jsonl/server/tools/fetcher.
"""
from __future__ import annotations

import json
import os
import re
import difflib
import urllib.parse
from collections import defaultdict, Counter
from datetime import datetime, timezone

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, "..", ".."))
WORK = os.environ.get("SPOTIK_WORK", os.path.abspath(os.path.join(HERE, "..", "work")))
CATALOG = f"{ROOT}/catalog.jsonl"
MATCHES = f"{WORK}/matches_v2.json"
TRACKER_MATCHES = f"{WORK}/tracker_matches.json"
DEEZER_ISRC = f"{WORK}/deezer_isrc.jsonl"
DEEZER_META = f"{WORK}/deezer_meta.jsonl"
DEEZER_ALBUMS = f"{WORK}/deezer_albums_v2.json"
YT_FILES = [f"{WORK}/youtube_hits_api.jsonl", f"{WORK}/youtube_hits_html.jsonl", f"{WORK}/youtube_hits.jsonl"]
OUT_DIR = f"{ROOT}/sources"
OUT_JSONL = f"{OUT_DIR}/sources.jsonl"
OUT_ROOT = f"{ROOT}/sources.jsonl"
OUT_COV = f"{OUT_DIR}/coverage.json"
LEGACY = f"{OUT_DIR}/legacy_other_agent_sources.jsonl"

# Проверенные темы RuTracker из TORRENTS.md (найдены через DDG-индекс; файл-лист не проверен без входа)
RUTRACKER_TOPICS = [
    {"topic_id": 4513641, "title": "Kunteynir — 5 лет (2013) + Основа (2014) [FLAC (tracks+.cue)]",
     "quality": "flac", "lossless": True, "trust": 0.92, "albums": ["5 лет", "основа"]},
    {"topic_id": 3845537, "title": "Kunteynir — Дискография 2004–2007 (оригинал) [ALAC, lossless]",
     "quality": "alac", "lossless": True, "trust": 0.90, "years": (2004, 2007)},
    {"topic_id": 4815146, "title": "Kunteynir — Дискография (8 альбомов) [Abstract Hip-Hop, Underground Hip-Hop]",
     "quality": "unknown (дискография, 8 альбомов; проверить после входа)", "lossless": False, "trust": 0.80},
    {"topic_id": 6782767, "title": "Kunteynir — Побочки (при уч. Бразилец, Слава КПСС…) [Underground Hip-Hop]",
     "quality": "unknown (проверить после входа; вероятно FLAC/MP3)", "lossless": False, "trust": 0.82,
     "albums": ["побочки"]},
    {"topic_id": 5160182, "title": "Kunteynir — Последняя запись [Abstract Hip-Hop]",
     "quality": "unknown (проверить после входа; вероятно FLAC/MP3)", "lossless": False, "trust": 0.82,
     "albums": ["последняя запись"]},
    {"topic_id": 5925644, "title": "Kunteynir — Дорога в облака [Abstract Hip-Hop]",
     "quality": "unknown (проверить после входа; вероятно FLAC/MP3)", "lossless": False, "trust": 0.80,
     "albums": ["дорога в облака"]},
    {"topic_id": 5503411, "title": "Паша Техник (Kunteynir) — Крыса (2015) [MP3]",
     "quality": "mp3 (битрейт уточнить после входа)", "lossless": False, "trust": 0.62,
     "albums": ["крыса"], "artists": ["pasha technique", "kunteynir"]},
    {"topic_id": 6529153, "title": "Kunteynir († Паша Техник) — [CD] [CD-R] [Rap/Hip-Hop]",
     "quality": "unknown (CD-R; проверить после входа)", "lossless": False, "trust": 0.64},
]

BASE_TRUST = {
    "flac": 0.86, "alac": 0.84, "wav": 0.80, "ape": 0.82, "wv": 0.82,
    "mp3_320": 0.72, "mp3_vbr0": 0.65, "mp3_256": 0.58, "mp3_192": 0.48,
    "mp3_128": 0.40, "mp3_unknown": 0.50, "aac": 0.45, "opus": 0.52,
}


def norm_title(s: str) -> str:
    s = (s or "").lower()
    s = re.sub(r"\.(mp3|flac|m4a|aac|opus|ogg|wav|alac|ape|wv)$", "", s)
    s = re.sub(r"\b(feat|ft|featuring|prod|при уч)\b.*$", "", s)
    s = re.sub(r"\s*[-–—]?\s*\b(?:19|20)\d{2}\s+remaster(?:ed)?(?:\s+version)?\b", " ", s)
    s = re.sub(r"\s*[-–—]?\s*\bremaster(?:ed)?(?:\s+version)?\b", " ", s)
    s = re.sub(r"[\[\]\(\){}_'\"`~?!.,;:—–\-|/\\]+", " ", s)
    s = re.sub(r"\s+", " ", s).strip()
    return s


def load_jsonl(path):
    out = []
    if not os.path.exists(path):
        return out
    for line in open(path):
        line = line.strip()
        if not line:
            continue
        try:
            out.append(json.loads(line))
        except Exception:
            pass
    return out


def main():
    cat = load_jsonl(CATALOG)
    hits_all = load_jsonl(f"{WORK}/torrent_hits.jsonl")
    apibay_hits_n = len({h["info_hash"] for h in hits_all if h.get("src") == "apibay" and h.get("info_hash")})
    apibay_filelists_n = len({r["info_hash"] for r in load_jsonl(f"{WORK}/apibay_files_v2.jsonl") if r.get("files")}
                             | {r["info_hash"] for r in load_jsonl(f"{WORK}/apibay_files.jsonl") if r.get("files")})
    cov_tor = json.load(open(MATCHES))
    tor_matches: dict[str, list[dict]] = cov_tor["matched_tracks"]
    tor_releases = cov_tor["releases"]
    # Проверенные по авторизованной cookie-сессии раздачи RuTracker/NNM-Club
    # (tracker_cookie_search.py; секретов/cookie в файле нет).
    tracker_data = {}
    if os.path.exists(TRACKER_MATCHES):
        try:
            tracker_data = json.load(open(TRACKER_MATCHES))
        except Exception:
            tracker_data = {}
    tr_matches: dict[str, list[dict]] = tracker_data.get("matched_tracks") or {}
    tr_releases: list[dict] = tracker_data.get("releases") or []
    tr_stats: dict = tracker_data.get("stats") or {}

    dz_isrc = {}
    for r in load_jsonl(DEEZER_ISRC):
        isrc = (r.get("isrc") or "").upper()
        if isrc and (isrc not in dz_isrc or r.get("deezer_id")):
            dz_isrc[isrc] = r
    dz_meta = {}
    for r in load_jsonl(DEEZER_META):
        if r.get("deezer_id"):
            dz_meta[r["deezer_id"]] = r
    dz_albums = {}
    if os.path.exists(DEEZER_ALBUMS):
        try:
            dz_albums = json.load(open(DEEZER_ALBUMS))
        except Exception:
            dz_albums = {}

    # YouTube: строгая проверка. Верифицировано только если |Δ длительности| <= 3с
    # И title_ratio >= 0.5. Иначе кандидат остаётся low/search_only (needs_manual).
    yt_entries = {}
    for i, path in enumerate(YT_FILES):
        method = ["innertube_api", "html_search", "yt-dlp_search"][i]
        for r in load_jsonl(path):
            isrc = r.get("isrc")
            if not isrc:
                continue
            best_rec = r.get("best")
            items = []
            if best_rec and best_rec.get("video_id"):
                cc = dict(best_rec); cc["_was_best"] = True
                items.append(cc)
            for c in (r.get("candidates") or []):
                if c and c.get("video_id"):
                    cc = dict(c); cc["_was_best"] = False
                    items.append(cc)
            for cc in items:
                cc["_method"] = method
                cc["_query"] = r.get("query")
                prev = yt_entries.setdefault(isrc, {})
                vid = cc["video_id"]
                old = prev.get(vid)
                # сохраняем признак _was_best и максимальный score
                if old is None:
                    prev[vid] = cc
                else:
                    if cc.get("score", 0) > old.get("score", 0):
                        cc["_was_best"] = bool(cc.get("_was_best") or old.get("_was_best"))
                        prev[vid] = cc
                    else:
                        old["_was_best"] = bool(old.get("_was_best") or cc.get("_was_best"))

    def yt_is_verified(c):
        if not c.get("duration_ok_3s"):
            return False
        if float(c.get("title_ratio") or 0.0) < 0.5:
            return False
        return True

    yt_best = {}
    for isrc, by_vid in yt_entries.items():
        allc = list(by_vid.values())
        ver = [c for c in allc if yt_is_verified(c)]
        if ver:
            b = max(ver, key=lambda c: c.get("score", 0))
            yt_best[isrc] = {"best": b, "verified": True, "query": b.get("_query"), "method": b.get("_method")}
        else:
            raw = [c for c in allc if c.get("_was_best")]
            if raw:
                b = max(raw, key=lambda c: c.get("score", 0))
                yt_best[isrc] = {"best": b, "verified": False, "query": b.get("_query"), "method": b.get("_method")}

    # альбомные группы (первичный артист + альбом)
    album_groups: dict[tuple, list[dict]] = defaultdict(list)
    for e in cat:
        primary = (e.get("artists") or [""])[0]
        key = (primary.lower().strip(), (e.get("album") or "").strip().lower())
        album_groups[key].append(e)

    # метаданные альбомов из Deezer
    album_info = {}
    for key, tracks in album_groups.items():
        album_ids = Counter()
        nb_tracks_c = Counter()
        for e in tracks:
            dzr = dz_isrc.get(e["isrc"].upper()) or {}
            did = dzr.get("deezer_id")
            if did and did in dz_meta:
                m = dz_meta[did]
                if m.get("album_id"):
                    album_ids[m["album_id"]] += 1
                if m.get("nb_tracks"):
                    nb_tracks_c[int(m["nb_tracks"])] += 1
        album_id = album_ids.most_common(1)[0][0] if album_ids else None
        al = dz_albums.get(str(album_id)) if album_id else None
        total = None
        if al and al.get("nb_tracks"):
            total = int(al["nb_tracks"])
        elif nb_tracks_c:
            total = nb_tracks_c.most_common(1)[0][0]
        album_info[key] = {"album_id": album_id, "total_tracks": total, "album_meta": al}

    # треки по isrc для альбомных missing/releases
    tracks_by_isrc = {e["isrc"]: e for e in cat}

    def build_album_download(key, tracks):
        info = album_info[key]
        total = info["total_tracks"]
        n = len(tracks)
        # Аномалия Deezer: в каталоге >1 трек этой группы, а nb_tracks=1.
        # Не считаем такой альбом "синглом 1/1": single_track_album=false, flag=true,
        # reason=deezer_total_tracks_anomaly (в отчёте идут отдельной подгруппой).
        anomaly = bool(total is not None and total < 2 and n > 1)
        single = bool(total == 1 and n == 1)
        share = round(n / total, 3) if total else None
        flag = True if anomaly else bool(total and n * 2 > total)
        if total is None:
            reason = "deezer_album_metadata_missing"
        elif anomaly:
            reason = "deezer_total_tracks_anomaly"
        elif flag:
            reason = "catalog_share_gt_50pct"
        else:
            reason = "catalog_share_le_50pct"
        obj = {
            "flag": flag,
            "album": tracks[0].get("album"),
            "album_artist": (tracks[0].get("artists") or [None])[0],
            "catalog_tracks": n,
            "total_tracks": total,
            "catalog_share": share,
            "single_track_album": single,
            "deezer_total_tracks_anomaly": anomaly,
            "album_completion": bool(flag and not single),
            "rule": "catalog_tracks > total_tracks/2 (по метаданным Deezer)",
            "reason": reason,
            "deezer_album_id": info["album_id"],
        }
        if not flag and n < 2:
            return obj
        # файлы/релизы, покрывающие треки альбома
        rel_map = {}
        files = []
        for e in tracks:
            tms = sorted(tor_matches.get(e["isrc"], []), key=lambda c: -c["trust"])
            if tms:
                best = tms[0]
                files.append({"isrc": e["isrc"], "title": e["title"],
                              "file": best["files"][0], "quality": best["quality"],
                              "infohash": best["infohash"], "trust": best["trust"]})
                for c in tms:
                    k = c["infohash"]
                    r = rel_map.setdefault(k, {"infohash": k, "name": c["name"], "seeders": c["seeders"],
                                               "size_b": c["size_b"], "magnet": c["magnet"],
                                               "files": [], "quality_hints": set()})
                    r["files"].append({"isrc": e["isrc"], "title": e["title"], "file": c["files"][0]})
                    r["quality_hints"].add(c["quality"])
        releases = []
        for r in rel_map.values():
            r["quality_hints"] = sorted(r["quality_hints"])
            r["tracks_matched"] = len(r["files"])
            releases.append(r)
        releases.sort(key=lambda r: (-r["tracks_matched"], -r["seeders"]))
        if flag:
            obj["files"] = files
            obj["torrent_releases"] = releases[:5]
            obj["missing_tracks"] = None
            al = info.get("album_meta")
            if al and al.get("tracks"):
                cat_norms = [(norm_title(e["title"]), e.get("duration_ms") or 0) for e in tracks]
                missing = []
                for tr in al["tracks"]:
                    tn = norm_title(tr.get("title") or "")
                    dur = (tr.get("duration_s") or tr.get("duration") or 0) * 1000
                    found = False
                    for cn, cd in cat_norms:
                        if tn and (tn == cn or difflib.SequenceMatcher(None, tn, cn).ratio() >= 0.9) and (not dur or not cd or abs(dur - cd) <= 5000):
                            found = True
                            break
                    if not found:
                        missing.append({"position": tr.get("track_position"), "disk": tr.get("disk_number"),
                                        "title": tr.get("title"), "duration_s": tr.get("duration")})
                obj["missing_tracks"] = missing
            obj["recommendation"] = "Скачать альбом целиком из лучшей раздачи (filePrio=0 для лишних файлов) или собрать по трекам; проверить ffprobe."
        return obj

    album_dl_cache = {key: build_album_download(key, tracks) for key, tracks in album_groups.items()}

    # --- формируем строки sources.jsonl ---
    out_rows = []
    for e in cat:
        isrc = e["isrc"]; isrc_u = isrc.upper()
        artists = e.get("artists") or []
        cands = []

        # 1) публичные торренты apibay
        for c in sorted(tor_matches.get(isrc, []), key=lambda c: -c["trust"]):
            cands.append({
                "type": "torrent", "provider": "apibay",
                "infohash": c["infohash"], "magnet": c["magnet"], "name": c["name"],
                "files": c["files"], "quality": c["quality"], "lossless": c["lossless"],
                "seeders": c["seeders"], "leechers": c.get("leechers"), "size_b": c["size_b"],
                "match_type": c.get("match_type"), "album_match": c.get("album_match"),
                "bitrate_kbps_est": c.get("bitrate_kbps_est"),
                "duration_est_delta_ms": c.get("duration_est_delta_ms"),
                "ambiguous_in_release": c.get("ambiguous_in_release"),
                "trust": c["trust"], "confidence": c["confidence"],
                "found": True, "needs_account": False, "search_only": False,
            })

        # 1b) проверенные торренты RuTracker/NNM-Club/apibay (файл-лист из .torrent)
        # и прямые http-файлы archive.org (type=http, без infohash/magnet).
        tracker_cands = tr_matches.get(isrc) or []
        for c in tracker_cands:
            ctype = c.get("type") or "torrent"
            if ctype == "http":
                file_url = c.get("file_url")
                cands.append({
                    "type": "http", "provider": c.get("provider"), "tracker": c.get("tracker"),
                    "identifier": c.get("identifier"),
                    "url": file_url or c.get("url"), "details_url": c.get("url"),
                    "file_url": file_url, "download_urls": c.get("download_urls") or ([file_url] if file_url else []),
                    "name": c.get("name"), "files": c.get("files") or [],
                    "file_size_b": c.get("file_size_b"), "size_b": c.get("size_b"),
                    "item_total_size_b": c.get("item_total_size_b"),
                    "files_total": c.get("files_total"), "files_lossless": c.get("files_lossless"),
                    "format": c.get("format"), "quality": c.get("quality"), "lossless": c.get("lossless"),
                    "bitrate_kbps_est": c.get("bitrate_kbps_est"),
                    "duration_s": c.get("duration_s"), "duration_delta_ms": c.get("duration_delta_ms"),
                    "match_type": c.get("match_type"), "album_match": c.get("album_match"),
                    "ambiguous_in_release": c.get("ambiguous_in_release"),
                    "source_verified": True,
                    "trust": c.get("trust"), "confidence": c.get("confidence"),
                    "found": True, "needs_account": False, "search_only": False,
                })
            else:
                cands.append({
                    "type": ctype, "provider": c.get("provider"), "tracker": c.get("tracker"),
                    "infohash": c.get("infohash"), "magnet": c.get("magnet"), "name": c.get("name"),
                    "files": c.get("files"), "quality": c.get("quality"), "lossless": c.get("lossless"),
                    "seeders": c.get("seeders"), "leechers": c.get("leechers"), "size_b": c.get("size_b"),
                    "match_type": c.get("match_type"), "album_match": c.get("album_match"),
                    "bitrate_kbps_est": c.get("bitrate_kbps_est"),
                    "ambiguous_in_release": c.get("ambiguous_in_release"),
                    "topic_id": c.get("topic_id"), "attach_id": c.get("attach_id"), "url": c.get("url"),
                    "tracker_verified": True,
                    "trust": c.get("trust"), "confidence": c.get("confidence"),
                    "found": True, "needs_account": False, "search_only": False,
                })

        # 2) подтверждённые темы RuTracker (Kunteynir / Pasha Technique)
        # Если для трека есть проверенный файл-лист (tracker_matches.json),
        # старые непроверенные темы-кандидаты не добавляем.
        arts_l = [a.lower() for a in artists]
        primary_l = arts_l[0] if arts_l else ""
        if not tracker_cands and any(a in ("kunteynir", "pasha technique") for a in arts_l):
            album_n = (e.get("album") or "").lower().strip()
            title_n = (e.get("title") or "").lower()
            rel_year = None
            m = re.match(r"(\d{4})", e.get("release_date") or "")
            if m:
                rel_year = int(m.group(1))
            for tp in RUTRACKER_TOPICS:
                if tp.get("artists") and not any(a in tp["artists"] for a in arts_l):
                    continue
                album_hit = bool(tp.get("albums") and any(al in album_n or al in title_n for al in tp["albums"]))
                if tp.get("albums") and not album_hit:
                    continue
                if tp.get("years"):
                    # тема-дискография по годам — только для треков самого Kunteynir
                    if primary_l != "kunteynir" or not (rel_year and tp["years"][0] <= rel_year <= tp["years"][1]):
                        continue
                if not tp.get("albums") and not tp.get("years"):
                    # общая дискография/CD-R — только для треков, где Kunteynir основной артист
                    if primary_l != "kunteynir":
                        continue
                match_kind = "album_topic" if album_hit else "artist_discography"
                trust = tp["trust"] + (0.02 if match_kind == "album_topic" else 0.0)
                cands.append({
                    "type": "rutracker", "provider": "rutracker", "topic_id": tp["topic_id"],
                    "url": f"https://rutracker.org/forum/viewtopic.php?t={tp['topic_id']}",
                    "title": tp["title"], "quality": tp["quality"], "lossless": tp["lossless"],
                    "trust": round(min(0.99, trust), 3),
                    "confidence": "high" if tp["lossless"] else "medium",
                    "needs_account": True, "needs_vpn": True, "found": True, "search_only": False,
                    "match": match_kind,
                    "note": "Тема из индекса TORRENTS.md/DDG; файл-лист не проверен без входа. Нужны аккаунт RuTracker + VPN.",
                    "source_data": "TORRENTS.md",
                })

        # 3) YouTube (строгая проверка: |Δ|<=3с и title_ratio>=0.5)
        yt = yt_best.get(isrc)
        yt_query = f"{' '.join(artists)} {e['title']}"
        if yt:
            b = yt["best"]
            delta = b.get("delta_ms")
            dur_ok = bool(b.get("duration_ok_3s"))
            ratio = float(b.get("title_ratio") or 0.0)
            verified = bool(yt.get("verified"))
            if verified:
                trust = round(min(0.46, 0.38 + max(0.0, (b.get("score", 0) - 0.6)) * 0.2), 3)
                if ratio < 0.8 or not b.get("artist_hit"):
                    trust = min(trust, 0.42)
                conf = "high" if (dur_ok and ratio >= 0.8 and b.get("artist_hit")) else "medium"
                reasons = []
                found_flag = True
                search_only = False
                note = "Подтверждён: |Δ|<=3с и title_ratio>=0.5. Fallback lossy ~128-160k Opus (yt-dlp -x --audio-format opus); проверить длительность ±3с."
            else:
                reasons = []
                if not dur_ok:
                    reasons.append(f"|Δ длительности|={abs(delta) if delta is not None else '?'} мс > 3000")
                if ratio < 0.5:
                    reasons.append(f"title_ratio={ratio:.3f} < 0.5")
                if not reasons:
                    reasons.append("не прошло строгую проверку")
                trust = 0.20
                conf = "low"
                found_flag = False
                search_only = True
                note = "Видео найдено, но НЕ подтверждено (" + "; ".join(reasons) + "); проверить вручную."
            cands.append({
                "type": "youtube", "provider": "youtube", "video_id": b["video_id"],
                "url": b["url"], "query": yt.get("query") or yt_query,
                "title": b.get("title"), "channel": b.get("channel"),
                "duration_s": b.get("duration_s"), "delta_ms": delta,
                "duration_ok_3s": dur_ok, "title_ratio": round(ratio, 3),
                "verified": verified, "mismatch_reasons": reasons,
                "quality": "opus_128_160", "lossless": False,
                "trust": trust, "confidence": conf,
                "found": found_flag, "needs_account": False, "search_only": search_only,
                "method": f"youtube_{yt['method']}",
                "note": note,
            })
        else:
            cands.append({
                "type": "youtube", "provider": "youtube", "video_id": None,
                "query": yt_query, "url": f"ytsearch1:{yt_query}",
                "quality": "opus_128_160", "lossless": False,
                "trust": 0.15, "confidence": "search_only",
                "verified": False, "found": False, "needs_account": False, "search_only": True,
                "note": "Видео не подтверждено (поиск не дал совпадения ±3с/по названию); искать вручную через yt-dlp ytsearch.",
            })

        # 4) Soulseek (поиск; slskd на Linux / Seeker вручную на Android)
        cands.append({
            "type": "soulseek", "provider": "soulseek",
            "query": f"{' '.join(artists)} {e['title']}",
            "quality": "flac (искать FLAC; при отсутствии — mp3_320)", "lossless": None,
            "trust": 0.32, "confidence": "search_only",
            "found": False, "needs_account": False, "search_only": True,
            "manual_android": True,
            "note": "Soulseek/slskd: поиск по имени (не по ISRC); на Android — вручную через Seeker. Кандидат на FLAC, если найдётся.",
        })

        # 5) Поисковые кандидаты на трекеры с аккаунтом (без подтверждённой темы)
        q = f"{' '.join(artists)} {e['title']}"
        cands.append({
            "type": "rutracker", "provider": "rutracker", "search_only": True, "found": False,
            "query": q, "url": "https://rutracker.org/forum/tracker.php?nm=" + urllib.parse.quote(q),
            "quality": "flac (поиск по раздачам; нужен аккаунт+VPN)", "lossless": None,
            "trust": 0.28, "confidence": "search_only",
            "needs_account": True, "needs_vpn": True,
            "note": "Поиск по RuTracker под аккаунтом (доступы пока не переданы).",
        })
        cands.append({
            "type": "losslessclub", "provider": "losslessclub", "search_only": True, "found": False,
            "query": q, "url": "https://losslessclub.com",
            "quality": "flac (lossless-трекер; нужен аккаунт)", "lossless": None,
            "trust": 0.30, "confidence": "search_only",
            "needs_account": True,
            "note": "Поиск на LosslessClub под аккаунтом; гостевой поиск недоступен (404).",
        })
        cands.append({
            "type": "nnmclub", "provider": "nnm-club", "search_only": True, "found": False,
            "query": q, "url": "https://nnmclub.to",
            "quality": "flac/mp3 (поиск; нужен аккаунт)", "lossless": None,
            "trust": 0.25, "confidence": "search_only",
            "needs_account": True,
            "note": "Поиск на NNM-Club под аккаунтом (гостевой поиск не отдаёт результаты).",
        })

        # 6) Deezer — только метаданные
        dzr = dz_isrc.get(isrc_u) or {}
        did = dzr.get("deezer_id")
        if did:
            m = dz_meta.get(did) or {}
            cands.append({
                "type": "deezer", "provider": "deezer", "role": "metadata",
                "deezer_id": did, "url": f"https://www.deezer.com/track/{did}",
                "album_id": m.get("album_id"), "album_title": m.get("album_title"),
                "duration_s": m.get("duration") or dzr.get("duration"),
                "track_position": m.get("track_position"),
                "quality": "flac (только с ARL/Premium)", "lossless": True,
                "trust": 0.0, "confidence": "metadata",
                "found": False, "downloadable": False, "needs_account": True,
                "search_only": False, "account_type": "deezer_arl_premium",
                "note": "Только метаданные/обложка/подсказка; полный трек без ARL не скачать.",
            })
        else:
            cands.append({
                "type": "deezer", "provider": "deezer", "role": "metadata",
                "deezer_id": None, "found": False, "downloadable": False,
                "quality": None, "trust": 0.0, "confidence": "not_found",
                "search_only": False,
                "note": "ISRC не найден в Deezer API (трек может быть удалён/регион).",
            })

        # сортировка: найденные по trust desc, затем поисковые/метаданные
        def sort_key(c):
            is_meta = c.get("role") == "metadata"
            return (is_meta, not c.get("found"), -float(c.get("trust") or 0.0))
        cands.sort(key=sort_key)

        found_c = [c for c in cands if c.get("found") and c.get("role") != "metadata"]
        best = found_c[0] if found_c else None
        has_public_fallback = any(
            c.get("found") and not c.get("needs_account") and c.get("type") in ("torrent", "youtube", "http")
            for c in cands
        )
        if best is None:
            coverage_class = "unresolved"
            detail = "unresolved"
        elif best.get("needs_account"):
            coverage_class = "needs_account"
            detail = "needs_account_topic"
        elif best.get("lossless"):
            coverage_class = "lossless"
            detail = "lossless_torrent" if best["type"] == "torrent" else "lossless_other"
        else:
            coverage_class = "lossy"
            detail = "lossy_torrent" if best["type"] == "torrent" else "youtube_verified"

        quality = best.get("quality") if best else "none"
        if best and best.get("type") == "youtube":
            quality = "opus_128_160"
        needs_account = bool(best and best.get("needs_account"))
        needs_manual = coverage_class == "unresolved" or bool(best and best.get("confidence") == "low")
        primary = (artists or [""])[0]
        album_key = (primary.lower().strip(), (e.get("album") or "").strip().lower())
        album_dl = album_dl_cache[album_key]
        if coverage_class == "unresolved":
            if yt and not yt.get("verified"):
                rec = "Нет подтверждённого источника; найденное YouTube-видео не прошло проверку (|Δ|>3с или title_ratio<0.5) — проверить вручную. Также Soulseek (FLAC), RuTracker/LosslessClub/NNM под аккаунтом; при неудаче — ручной поиск/покупка."
            else:
                rec = "Нет подтверждённого источника. Проверить Soulseek (FLAC), YouTube (поиск вручную), RuTracker/LosslessClub/NNM под аккаунтом; при неудаче — ручной поиск/покупка."
        elif coverage_class == "needs_account":
            rec = "Целевой источник требует аккаунта (передать доступы позже). Fallback: YouTube/Soulseek. После входа проверить файл-лист темы, скачать нужные файлы (filePrio)."
        elif coverage_class == "lossless":
            if best and best.get("type") == "http":
                rec = "Скачать lossless-файл (FLAC/WAV) archive.org по прямой ссылке (url/file_url); проверить ffprobe/flac -t и длительность ±3с."
            elif best and best.get("type") == "torrent" and best.get("provider") == "apibay":
                rec = "Скачать FLAC/ALAC из apibay-раздачи (magnet, files[]); проверить ffprobe/flac -t и длительность ±3с."
            elif best and best.get("tracker_verified"):
                rec = "Скачать FLAC/ALAC из торрент-раздачи RuTracker/NNM (magnet, files[]); проверить ffprobe/flac -t и длительность ±3с."
            else:
                rec = "Скачать FLAC/ALAC из торрент-раздачи (magnet, files[]); проверить ffprobe/flac -t и длительность ±3с."
        else:
            if best and best.get("type") == "torrent" and best.get("tracker_verified"):
                rec = "Есть публичный lossy-источник (трекер/YouTube). Для FLAC — проверить Soulseek/LosslessClub/RuTracker."
            else:
                rec = "Есть публичный lossy-источник (apibay MP3/YouTube). Для FLAC — проверить Soulseek/LosslessClub/RuTracker."
        notes = []
        if best and best["type"] == "torrent":
            if best.get("provider") == "apibay":
                notes.append(f"apibay: файл-лист сверен по .torrent (topic_id={best.get('topic_id')}, infohash={best.get('infohash')}); проверить ffprobe после скачивания.")
            elif best.get("tracker_verified"):
                tracker_label = "RuTracker" if best.get("provider") == "rutracker" else "NNM-Club"
                notes.append(f"{tracker_label}: файл-лист сверен по .torrent (topic_id={best.get('topic_id')}, infohash={best.get('infohash')}); проверить ffprobe после скачивания.")
            else:
                notes.append("Торрент: сопоставление по имени файла; длительность не из файл-листа"
                             + (f", оценка по размеру/битрейту Δ={best.get('duration_est_delta_ms')} мс" if best.get("duration_est_delta_ms") is not None else "")
                             + "; проверить ffprobe после скачивания.")
        if best and best["type"] == "rutracker":
            notes.append("RuTracker: тема найдена через индекс, не проверена без входа; нужны аккаунт+VPN.")
        if best and best["type"] == "http":
            best_file = (best.get("files") or [None])[0]
            notes.append(f"archive.org: файл из metadata item (identifier={best.get('identifier')}, file={best_file}); скачать по прямой ссылке (url/file_url), проверить ffprobe/flac -t.")
        if yt:
            if yt.get("verified"):
                notes.append(f"YouTube подтверждён: video_id={yt['best'].get('video_id')}, score={yt['best'].get('score')}, Δ={yt['best'].get('delta_ms')} мс, title_ratio={yt['best'].get('title_ratio')}, метод={yt['method']}.")
            else:
                notes.append(f"YouTube НЕ подтверждён: video_id={yt['best'].get('video_id')}, score={yt['best'].get('score')}, Δ={yt['best'].get('delta_ms')} мс, title_ratio={yt['best'].get('title_ratio')}, метод={yt['method']} — требуется ручная проверка.")
        elif coverage_class == "unresolved":
            notes.append("YouTube-видео с совпадением не найдено.")
        if not did:
            notes.append("Deezer: ISRC не найден.")
        if album_dl.get("reason") == "deezer_album_metadata_missing":
            notes.append("Deezer album metadata отсутствует — правило >50% для альбома не оценено.")
        if best and best.get("ambiguous_in_release"):
            notes.append("В раздаче несколько файлов с тем же названием — выбрать нужный вручную.")
        if coverage_class == "needs_account" and has_public_fallback:
            notes.append("Есть публичный lossy-fallback (YouTube/Soulseek).")
        if album_dl.get("flag"):
            notes.append(f"Альбом '{e['album']}': в каталоге {album_dl['catalog_tracks']} из {album_dl['total_tracks']} треков (>50%) — можно скачать альбом целиком.")

        row = {
            "id": e["id"], "isrc": isrc, "title": e["title"], "artists": artists,
            "album": e["album"], "release_date": e.get("release_date"),
            "duration_ms": e.get("duration_ms"),
            "spotify_track_id": e.get("spotify_track_id"), "spotify_uri": e.get("spotify_uri"),
            "coverage_class": coverage_class, "coverage_detail": detail,
            "quality": quality, "needs_account": needs_account,
            "unresolved": coverage_class == "unresolved",
            "needs_manual": needs_manual,
            "has_public_fallback": has_public_fallback,
            "best_candidate": best,
            "candidates": cands,
            "album_download": album_dl,
            "recommendation": rec,
            "notes": " ".join(notes),
        }
        out_rows.append(row)

    os.makedirs(OUT_DIR, exist_ok=True)
    # Слияние с legacy-картой другого агента: сохраняем источник старой строки.
    legacy = {}
    if os.path.exists(LEGACY):
        for lg in load_jsonl(LEGACY):
            if lg.get("isrc"):
                legacy[lg["isrc"]] = lg
    for row in out_rows:
        lg = legacy.get(row["isrc"])
        if lg:
            row["merged_from"] = {
                "legacy_file": "sources/legacy_other_agent_sources.jsonl",
                "legacy_primary": lg.get("primary"),
                "legacy_deezer_id": next((s.get("id") for s in lg.get("sources", []) if s.get("type") == "deezer" and s.get("id")), None),
            }
    for out_path in (OUT_JSONL, OUT_ROOT):
        tmp = out_path + ".tmp"
        with open(tmp, "w") as f:
            for row in out_rows:
                f.write(json.dumps(row, ensure_ascii=False) + "\n")
        os.replace(tmp, out_path)

    # --- coverage.json ---
    class_c = Counter(r["coverage_class"] for r in out_rows)
    detail_c = Counter(r["coverage_detail"] for r in out_rows)
    qual_c = Counter(r["quality"] for r in out_rows)
    yt_verified = sum(1 for r in out_rows if any(c["type"] == "youtube" and c.get("found") and c.get("verified") for c in r["candidates"]))
    yt_unverified = sum(1 for r in out_rows if any(c["type"] == "youtube" and c.get("video_id") and not c.get("found") for c in r["candidates"]))
    yt_no_video = sum(1 for r in out_rows if not any(c["type"] == "youtube" and c.get("video_id") for c in r["candidates"]))
    yt_notfound = len(out_rows) - yt_verified
    deezer_found = sum(1 for r in out_rows if any(c["type"] == "deezer" and c.get("deezer_id") for c in r["candidates"]))
    apibay_torrent_tracks = sum(1 for r in out_rows if tor_matches.get(r["isrc"]))
    tracker_torrent_tracks = sum(1 for r in out_rows if any(
        c.get("type") == "torrent" and c.get("tracker_verified")
        and c.get("provider") in ("rutracker", "nnm-club") for c in r["candidates"]))
    apibay_lossless_tracks = sum(1 for r in out_rows if any(
        c.get("type") == "torrent" and c.get("provider") == "apibay" and c.get("lossless")
        for c in r["candidates"]))
    archiveorg_tracks = sum(1 for r in out_rows if any(
        c.get("type") == "http" and c.get("provider") == "archive.org" for c in r["candidates"]))
    torrent_tracks = sum(1 for r in out_rows if any(c.get("type") == "torrent" and c.get("found") for c in r["candidates"]))
    tr_rel_by_provider = Counter(r.get("provider") for r in tr_releases)
    tracker_rel_n = tr_rel_by_provider.get("rutracker", 0) + tr_rel_by_provider.get("nnm-club", 0)
    apibay_rel_n = tr_rel_by_provider.get("apibay", 0)
    archive_rel_n = tr_rel_by_provider.get("archive.org", 0)
    lossless_public = sum(1 for r in out_rows if r["coverage_class"] == "lossless")
    lossy_public = sum(1 for r in out_rows if r["coverage_class"] == "lossy")
    needs_account_n = sum(1 for r in out_rows if r["coverage_class"] == "needs_account")
    needs_account_only = sum(1 for r in out_rows if r["needs_account"] and not r["has_public_fallback"])
    needs_account_lossless = sum(1 for r in out_rows if r["coverage_class"] == "needs_account" and r["best_candidate"] and r["best_candidate"].get("lossless"))
    unresolved_n = sum(1 for r in out_rows if r["coverage_class"] == "unresolved")
    manual_n = sum(1 for r in out_rows if r["needs_manual"])

    # по артистам (первичный артист)
    by_artist = defaultdict(lambda: Counter())
    album_display = {}
    for key, tracks in album_groups.items():
        p = (tracks[0].get("artists") or [""])[0]
        album_display[key] = f"{p} — {tracks[0].get('album')}"
    by_album = defaultdict(lambda: Counter())
    for r in out_rows:
        a = (r["artists"] or [""])[0]
        by_artist[a]["tracks"] += 1
        by_artist[a][r["coverage_class"]] += 1
        akey = (a.lower().strip(), (r.get("album") or "").strip().lower())
        al = album_display.get(akey, f"{a} — {r['album']}")
        by_album[al]["tracks"] += 1
        by_album[al][r["coverage_class"]] += 1
    artists_summary = {}
    for a, c in sorted(by_artist.items(), key=lambda kv: (-kv[1]["tracks"], kv[0].lower())):
        artists_summary[a] = {
            "tracks": c["tracks"], "lossless": c["lossless"], "lossy": c["lossy"],
            "needs_account": c["needs_account"], "unresolved": c["unresolved"],
        }
    albums_summary = {al: {"tracks": c["tracks"], "lossless": c["lossless"], "lossy": c["lossy"],
                           "needs_account": c["needs_account"], "unresolved": c["unresolved"]}
                      for al, c in sorted(by_album.items(), key=lambda kv: (-kv[1]["tracks"], kv[0]))}

    # альбомы >50%
    over50 = []
    seen_alb = set()
    for r in out_rows:
        ad = r["album_download"]
        ak = (ad["album_artist"] or "") + "\x00" + (ad["album"] or "")
        if ak in seen_alb:
            continue
        seen_alb.add(ak)
        if ad.get("flag"):
            over50.append({
                "album": ad["album"], "album_artist": ad["album_artist"],
                "catalog_tracks": ad["catalog_tracks"], "total_tracks": ad["total_tracks"],
                "catalog_share": ad["catalog_share"],
                "single_track_album": ad.get("single_track_album"),
                "files": ad.get("files") or [],
                "missing_tracks": ad.get("missing_tracks"),
                "torrent_releases": ad.get("torrent_releases") or [],
            })
    over50.sort(key=lambda x: (-(x["catalog_tracks"] or 0), x["album_artist"] or "", x["album"] or ""))
    over50_multi = [x for x in over50 if not x["single_track_album"]]
    multi_track_albums = sum(1 for k, v in album_groups.items() if len(v) > 1)
    multi_over50 = sum(1 for k, v in album_groups.items() if len(v) > 1 and album_info[k]["total_tracks"]
                       and len(v) * 2 > album_info[k]["total_tracks"])
    over50_multi_ge2 = [x for x in over50_multi if (x.get("total_tracks") or 0) >= 2]
    over50_multi_anomaly = [x for x in over50_multi if (x.get("total_tracks") or 0) < 2]
    over50_singles = [x for x in over50 if x.get("single_track_album")]
    flagged_with_files = [x for x in over50 if x.get("files")]
    flagged_multi_with_files = [x for x in over50_multi if x.get("files")]

    # топ проблем: артисты без покрытия
    uncovered = []
    for a, s in artists_summary.items():
        if s["lossless"] + s["lossy"] + s["needs_account"] == 0:
            uncovered.append({"artist": a, "tracks": s["tracks"]})
    uncovered.sort(key=lambda x: (-x["tracks"], x["artist"].lower()))

    release_top = sorted(tor_releases, key=lambda r: (-r["tracks_matched"], -r["seeders"]))[:30]

    cov = {
        "generated_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "catalog_tracks": len(out_rows),
        "data_sources": {
            "apibay": {"releases_scanned_hits": apibay_hits_n, "releases_with_filelist": apibay_filelists_n,
                       "matched_releases": len(tor_releases), "matched_tracks": apibay_torrent_tracks},
            "apibay_lossless": {
                "matched_releases": apibay_rel_n,
                "matched_tracks": apibay_lossless_tracks,
                "file": TRACKER_MATCHES,
                "note": "apibay lossless-матчи (FLAC/ALAC) смержены в tracker_matches.json; дедуп раздач/кандидатов по infohash.",
            },
            "tracker_cookie": {
                "matched_releases": tracker_rel_n,
                "matched_tracks": tracker_torrent_tracks,
                "stats": tr_stats,
                "file": TRACKER_MATCHES,
                "note": "RuTracker/NNM-Club: файл-листы сверены по .torrent (cookie через curl -b; значения cookie не сохраняются).",
            },
            "archive_org": {
                "matched_releases": archive_rel_n,
                "matched_tracks": archiveorg_tracks,
                "file": TRACKER_MATCHES,
                "note": "archive.org: type=http, прямые file_url из metadata; смержены только studio matched_tracks/releases (live/demo/bootleg исключены).",
            },
            "deezer": {"isrc_metadata_found": deezer_found, "isrc_metadata_missing": len(out_rows) - deezer_found,
                       "album_metadata_albums": sum(1 for v in album_info.values() if v["total_tracks"]),
                       "albums_total": len(album_groups)},
            "youtube": {"verified_tracks": yt_verified,
                        "unverified_candidate_tracks": yt_unverified,
                        "no_video_candidate_tracks": yt_no_video,
                        "no_verified_video": yt_notfound,
                        "strict_rule": "verified = duration_ok_3s (|delta|<=3000ms) AND title_ratio>=0.5; иначе low/search_only + needs_manual",
                        "methods": ["youtube_innertube_api (основной, ~1700 запросов)", "yt-dlp ytsearch (первичная проверка)"]},
            "rutracker_known_topics": len(RUTRACKER_TOPICS),
            "torrent_hits_file": f"{WORK}/torrent_hits.jsonl",
            "matches_file": MATCHES,
        },
        "coverage": {
            "lossless": lossless_public,
            "lossy": lossy_public,
            "needs_account": needs_account_n,
            "unresolved": unresolved_n,
            "needs_account_only_no_public_fallback": needs_account_only,
            "needs_account_lossless": needs_account_lossless,
            "needs_account_lossless_unknown": needs_account_n - needs_account_lossless,
            "needs_manual": manual_n,
            "by_detail": dict(detail_c),
            "by_quality": dict(qual_c),
            "with_public_found_source": lossless_public + lossy_public,
            "with_torrent_match": torrent_tracks,
            "with_http_archiveorg_match": archiveorg_tracks,
            "with_youtube_verified": yt_verified,
            "with_youtube_unverified_candidate": yt_unverified,
            "unresolved_with_unverified_youtube": sum(1 for r in out_rows if r["coverage_class"] == "unresolved" and any(c["type"] == "youtube" and c.get("video_id") and not c.get("found") for c in r["candidates"])),
            "with_deezer_metadata": deezer_found,
            "with_soulseek_query": len(out_rows),
            "with_account_search_query": sum(1 for r in out_rows if any(c.get("needs_account") and c.get("search_only") for c in r["candidates"])),
        },
        "torrents": {
            "matched_releases": len({
                str(r.get("infohash") or "").lower() for r in tor_releases if r.get("infohash")
            } | {
                str(r.get("infohash") or "").lower() for r in tr_releases
                if r.get("infohash") and r.get("provider") != "archive.org"
            }),
            "matched_tracks": torrent_tracks,
            "apibay_tracks": apibay_torrent_tracks,
            "apibay_lossless_tracks": apibay_lossless_tracks,
            "tracker_cookie_tracks": tracker_torrent_tracks,
            "archive_org_tracks": archiveorg_tracks,
            "lossless_tracks": sum(1 for r in out_rows if r["coverage_detail"] == "lossless_torrent"),
            "lossy_tracks": sum(1 for r in out_rows if r["coverage_detail"] == "lossy_torrent"),
            "top_releases": release_top,
        },
        "accounts": {
            "needs_account_notes": "RuTracker и NNM-Club проверены через cookie-сессии (~/.config/ponify/cookies; значения cookie не сохраняются и не логируются); файл-листы сверены по .torrent. LosslessClub остаётся неавторизованным (анонимные cookies).",
            "rutracker_verified_topics": [
                {"topic_id": t["topic_id"], "title": t["title"], "quality": t["quality"], "lossless": t["lossless"],
                 "url": f"https://rutracker.org/forum/viewtopic.php?t={t['topic_id']}"}
                for t in RUTRACKER_TOPICS
            ],
            "rutracker_cookie_verified_releases": [
                {"tracker": r.get("tracker"), "topic_id": r.get("topic_id"),
                 "attach_id": r.get("attach_id"), "infohash": r.get("infohash"),
                 "url": r.get("url"), "name": r.get("name"),
                 "seeders": r.get("seeders"), "files_total": r.get("files_total"),
                 "tracks_matched": r.get("tracks_matched"), "quality_hints": r.get("quality_hints")}
                for r in tr_releases if r.get("provider") in ("rutracker", "nnm-club")
            ],
            "tracks_with_account_gated_best": needs_account_n,
        },
        "albums": {
            "albums_total": len(album_groups),
            "multi_track_albums_in_catalog": multi_track_albums,
            "single_track_albums_in_catalog": len(album_groups) - multi_track_albums,
            "over_50pct_strict_including_singles": len(over50),
            "over_50pct_multitrack": len(over50_multi),
            "over_50pct_multitrack_total_ge2": len(over50_multi_ge2),
            "over_50pct_multitrack_anomalies_total_lt2": len(over50_multi_anomaly),
            "over_50pct_multitrack_anomaly_list": [
                {"album_artist": x["album_artist"], "album": x["album"], "catalog_tracks": x["catalog_tracks"],
                 "total_tracks": x["total_tracks"], "reason": "deezer_total_tracks_anomaly"}
                for x in over50_multi_anomaly
            ],
            "single_track_albums_flagged_1_of_1": len(over50_singles),
            "flagged_groups_with_apibay_files": len(flagged_with_files),
            "flagged_multitrack_with_apibay_files": len(flagged_multi_with_files),
            "over_50pct_multitrack_no_torrent_files": sum(1 for x in over50_multi if not x["files"]),
            "over_50pct_list": over50,
            "rule": "catalog_tracks > total_tracks/2, total_tracks из Deezer album nb_tracks; при catalog_tracks>1 и total_tracks<2 — аномалия Deezer: flag=true, single_track_album=false, reason=deezer_total_tracks_anomaly; синглы 1/1: flag=true, single_track_album=true, album_completion=false (T2 v2 не должен считать их полными альбомами)",
        },
        "unresolved_tracks": [
            {"id": r["id"], "isrc": r["isrc"], "title": r["title"], "artists": r["artists"],
             "album": r["album"], "duration_ms": r["duration_ms"],
             "deezer_id": next((c.get("deezer_id") for c in r["candidates"] if c["type"] == "deezer"), None)}
            for r in out_rows if r["coverage_class"] == "unresolved"
        ],
        "needs_account_tracks": [
            {"id": r["id"], "title": r["title"], "artists": r["artists"], "album": r["album"],
             "topic_id": r["best_candidate"].get("topic_id") if r["best_candidate"] else None,
             "quality": r["quality"]}
            for r in out_rows if r["coverage_class"] == "needs_account"
        ],
        "by_artist": artists_summary,
        "by_album": albums_summary,
        "top_uncovered_artists": uncovered[:50],
        "issues": [
            f"Deezer: ISRC не найден у {len(out_rows) - deezer_found} треков; для {sum(1 for v in album_info.values() if not v['total_tracks'])} альбомов нет total_tracks (правило >50% не оценено).",
            f"YouTube: строго подтверждённое видео (|Δ|<=3с и title_ratio>=0.5) не найдено у {yt_notfound} треков (из них {yt_unverified} имеют неподтверждённого кандидата, {yt_no_video} — без видео).",
            f"Публичные торренты apibay покрывают {apibay_torrent_tracks} треков ({len(tor_releases)} раздач с матчами); большинство артистов — русский андеграунд, которого на TPB нет.",
            f"RuTracker/NNM-Club (cookie-сессия): проверено {tracker_rel_n} раздач, файл-листы совпали для {tracker_torrent_tracks} треков; apibay lossless: {apibay_rel_n} раздач / {apibay_lossless_tracks} треков; archive.org: {archive_rel_n} studio items / {archiveorg_tracks} треков (type=http); LosslessClub не авторизован; осталось needs_account: {needs_account_n} треков.",
            "apibay f.php для части раздач отдаёт 'Filelist not found' — матчинг возможен только по раздачам с файл-листом.",
            "Длительность в apibay-файл-листах отсутствует; для MP3 320 оценена по размеру файла, после скачивания обязателен ffprobe ±3с.",
        ],
    }
    with open(OUT_COV + ".tmp", "w") as f:
        json.dump(cov, f, ensure_ascii=False, indent=1)
    os.replace(OUT_COV + ".tmp", OUT_COV)
    # краткий отчёт в stdout
    print("sources:", len(out_rows), "->", OUT_JSONL)
    print("coverage:", dict(class_c), "detail:", dict(detail_c))
    print("youtube verified:", yt_verified, "unverified:", yt_unverified, "no video:", yt_no_video,
          "deezer meta:", deezer_found,
          "albums over50 strict:", len(over50), "multitrack:", len(over50_multi),
          "(ge2:", len(over50_multi_ge2), "anomaly:", len(over50_multi_anomaly), ") singles:", len(over50_singles),
          "flagged_with_files:", len(flagged_with_files), "needs_manual:", manual_n,
          "by_album:", len(by_album))


if __name__ == "__main__":
    main()
