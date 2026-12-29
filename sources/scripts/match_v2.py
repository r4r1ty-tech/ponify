#!/usr/bin/env python3
"""Улучшенный матчинг apibay-раздач (файл-листы v1+v2) с каталогом.

Выход: /home/alex/dev/spotik/sources/work/matches_v2.json (candidates по каждому ISRC + статистика раздач).
"""
from __future__ import annotations
import json, re, difflib, html, os
from collections import defaultdict

CATALOG = "/home/alex/dev/spotik/catalog.jsonl"
HITS = "/home/alex/dev/spotik/sources/work/torrent_hits.jsonl"
FILELISTS = ["/home/alex/dev/spotik/sources/work/apibay_files.jsonl", "/home/alex/dev/spotik/sources/work/apibay_files_v2.jsonl"]
OUT = "/home/alex/dev/spotik/sources/work/matches_v2.json"

AUDIO_EXT = {"mp3", "flac", "m4a", "aac", "opus", "ogg", "wav", "alac", "ape", "wv", "aiff", "aif"}
LOSSLESS_EXT = {"flac", "alac", "wav", "ape", "wv", "aiff", "aif"}
GENERIC_TITLES = {"intro", "outro", "skit", "interlude", "bonus", "untitled", "intro skit", "outro skit"}

def norm(s: str) -> str:
    s = html.unescape(s or "")
    s = s.lower()
    s = re.sub(r"\.(mp3|flac|m4a|aac|opus|ogg|wav|alac|ape|wv|aiff|aif)$", "", s)
    s = re.sub(r"^[\s\d]{1,4}[\s\-_.)]+", "", s)
    s = re.sub(r"^[\s#]*\d{1,3}\s*[-–—.]\s*", "", s)
    # убрать feat/prod-хвост (в названиях треков и файлов)
    s = re.sub(r"\b(feat|ft|featuring|prod|при уч)\b.*$", "", s)
    # убрать типичные бракет-теги качества
    s = re.sub(r"[\[\(]\s*(?:feat|ft|prod|official|video|audio|lyrics?|hd|hq|mp3|flac|320\s*kbps|320|kbps|explicit|clean|deluxe(?: edition)?)\s*[\]\)]", " ", s)
    # убрать пометки ремастера (в т.ч. с годом), чтобы "Title - 2007 Remaster" == "Title"
    s = re.sub(r"\s*[-–—]?\s*\b(?:19|20)\d{2}\s+remaster(?:ed)?(?:\s+version)?\b", " ", s)
    s = re.sub(r"\s*[-–—]?\s*\bremaster(?:ed)?(?:\s+version)?\b", " ", s)
    s = re.sub(r"[\[\]\(\){}_'\"`~?!.,;:—–\-|/\\]+", " ", s)
    s = re.sub(r"\s+", " ", s).strip()
    return s

def strip_artist(name: str, artists: list[str]) -> str:
    n = norm(name)
    for a in sorted(artists, key=len, reverse=True):
        an = norm(a)
        if an and n.startswith(an + " "):
            n = n[len(an) + 1:]
            break
    return n.strip()

def album_norm(s: str) -> str:
    return norm(s)

def parse_quality(ext: str, release_name: str, size_b: int, duration_ms: int) -> tuple[str, bool, float | None]:
    ext = ext.lower()
    rn = html.unescape(release_name or "").lower()
    est_kbps = None
    if size_b and duration_ms:
        est_kbps = round(size_b * 8 / (duration_ms / 1000) / 1000, 1)
    if ext == "flac": return "flac", True, est_kbps
    if ext == "alac": return "alac", True, est_kbps
    if ext in ("wav", "aiff", "aif"): return "wav", True, est_kbps
    if ext in ("ape", "wv"): return ext, True, est_kbps
    if ext in ("m4a", "aac"): return "aac", False, est_kbps
    if ext in ("opus", "ogg"): return "opus", False, est_kbps
    # mp3: битрейт из названия раздачи либо из оценки size/duration
    m = re.search(r"\b(320|256|192|160|128)\s*kbps", rn) or re.search(r"\b(320|256|192|160|128)\s*_?kbps", rn)
    if re.search(r"320", rn):
        return "mp3_320", False, est_kbps
    if re.search(r"\bvbr\b|\bv0\b|\bv-?0\b", rn):
        return "mp3_vbr0", False, est_kbps
    if m:
        return f"mp3_{m.group(1)}", False, est_kbps
    if est_kbps is not None:
        if est_kbps >= 290: return "mp3_320", False, est_kbps
        if est_kbps >= 215: return "mp3_vbr0", False, est_kbps
        if est_kbps >= 170: return "mp3_192", False, est_kbps
        if est_kbps >= 90: return "mp3_128", False, est_kbps
    return "mp3_unknown", False, est_kbps

BASE_TRUST = {
    "flac": 0.86, "alac": 0.84, "wav": 0.80, "ape": 0.82, "wv": 0.82,
    "mp3_320": 0.72, "mp3_vbr0": 0.65, "mp3_256": 0.58, "mp3_192": 0.48,
    "mp3_128": 0.40, "mp3_unknown": 0.50, "aac": 0.45, "opus": 0.52,
}

def main():
    cat = [json.loads(l) for l in open(CATALOG)]
    tracks = []
    for e in cat:
        tracks.append({
            "isrc": e["isrc"], "id": e["id"], "title": e["title"],
            "artists_l": [a.lower() for a in e["artists"]],
            "title_n": norm(e["title"]), "album_n": album_norm(e["album"]),
            "duration_ms": e["duration_ms"], "album": e["album"],
        })
    tracks_by_artist = defaultdict(list)
    for t in tracks:
        for a in set(t["artists_l"]):
            tracks_by_artist[a].append(t)

    releases = {}
    for line in open(HITS):
        h = json.loads(line)
        if h.get("src") == "apibay" and h.get("info_hash") and h["info_hash"] not in releases:
            releases[h["info_hash"]] = h
    fl = {}
    for p in FILELISTS:
        if not os.path.exists(p):
            continue
        for line in open(p):
            r = json.loads(line)
            if r.get("files"):
                fl[r["info_hash"]] = r["files"]
    print(f"tracks={len(cat)}, releases={len(releases)}, with_filelist={len(fl)}")

    matched: dict[str, list[dict]] = defaultdict(list)
    rel_stats = []
    for key, h in releases.items():
        files = fl.get(key) or []
        if not files:
            continue
        artist_l = (h.get("artist") or "").lower()
        cand_tracks = tracks_by_artist.get(artist_l)
        if not cand_tracks:
            # на всякий случай: артист мог быть записан иначе
            continue
        rel_norm_name = norm(h.get("name", ""))
        # индексируем аудиофайлы раздачи
        findex: dict[str, list[dict]] = defaultdict(list)
        audio_files = []
        for f in files:
            fname = str(f.get("name", "")).replace("\\", "/")
            base = fname.split("/")[-1]
            ext = base.rsplit(".", 1)[-1].lower() if "." in base else ""
            if ext not in AUDIO_EXT:
                continue
            try:
                size_b = int(float(f.get("size", 0) or 0))
            except Exception:
                size_b = 0
            core = base
            # убрать префикс артиста из имени файла ("Artist - Title.mp3", "01 - Artist - Title.mp3")
            # после нормализации (номер трека уже срезан, пунктуация -> пробелы)
            core_n = norm(core)
            for a in sorted(set(x for t in cand_tracks for x in t["artists_l"]), key=len, reverse=True):
                an = norm(a)
                if an and core_n.startswith(an + " "):
                    core_n = core_n[len(an) + 1:]
                    break
            # а также "artist - title" в исходном имени (на случай спецсимволов)
            tn = norm(core_n)
            if not tn:
                continue
            # папки для проверки альбома
            folders = "/".join(fname.split("/")[:-1]).lower()
            rec = {"path": fname, "base": base, "ext": ext, "size_b": size_b, "norm": tn, "folders": folders}
            findex[tn].append(rec)
            audio_files.append(rec)

        n_matched = 0
        for t in cand_tracks:
            t_n = t["title_n"]
            if not t_n:
                continue
            hits_files = findex.get(t_n, [])
            match_type = "exact"
            if not hits_files:
                # нечёткий поиск только по близким названиям
                if len(t_n) <= 5 or t_n in GENERIC_TITLES:
                    continue
                keys = [k for k in findex if abs(len(k) - len(t_n)) <= max(6, len(t_n) // 3)]
                cands = difflib.get_close_matches(t_n, keys, n=3, cutoff=0.9)
                if not cands:
                    continue
                hits_files = findex[cands[0]]
                match_type = "fuzzy"
            if t_n in GENERIC_TITLES and not (t["album_n"] and (t["album_n"] in rel_norm_name or any(t["album_n"] in hf["folders"] for hf in hits_files))):
                continue
            # выбрать лучший файл среди совпадений: альбом в папке/имени, затем lossless, затем точное имя
            def fscore(hf):
                alb = t["album_n"] and (t["album_n"] in hf["folders"] or t["album_n"] in rel_norm_name)
                return (alb, hf["ext"] in LOSSLESS_EXT, hf["base"].lower().startswith(t["title"].lower()))
            hits_files = sorted(hits_files, key=fscore, reverse=True)
            hf = hits_files[0]
            ambiguous = len(hits_files) > 1
            album_match = bool(t["album_n"] and (t["album_n"] in rel_norm_name or t["album_n"] in hf["folders"]))
            quality, lossless, est_kbps = parse_quality(hf["ext"], h["name"], hf["size_b"], t["duration_ms"])
            # оценка длительности для mp3, если явно 320 в названии
            rn = html.unescape(h.get("name", "")).lower()
            dur_est_delta_ms = None
            if hf["ext"] == "mp3" and re.search(r"320", rn) and hf["size_b"]:
                est_s = hf["size_b"] * 8 / 320000
                dur_est_delta_ms = int(est_s * 1000 - t["duration_ms"])
            trust = BASE_TRUST.get(quality, 0.5)
            seeders = int(h.get("seeders", 0) or 0)
            if seeders >= 10: trust += 0.06
            elif seeders >= 3: trust += 0.04
            elif seeders >= 1: trust += 0.02
            else: trust -= 0.20
            if match_type == "exact": trust += 0.02
            if album_match: trust += 0.03
            if ambiguous:
                trust -= 0.04
            if dur_est_delta_ms is not None:
                if abs(dur_est_delta_ms) <= 6000: trust += 0.03
                elif abs(dur_est_delta_ms) > 25000: trust -= 0.12
            # sanity: битрейт для mp3 за пределами разумного — вероятно не тот файл
            if hf["ext"] == "mp3" and est_kbps is not None and (est_kbps > 420 or est_kbps < 64):
                trust -= 0.15
            trust = round(max(0.0, min(0.99, trust)), 3)
            if trust >= 0.68 and seeders > 0:
                confidence = "high"
            elif trust >= 0.42:
                confidence = "medium"
            else:
                confidence = "low"
            n_matched += 1
            matched[t["isrc"]].append({
                "type": "torrent", "provider": "apibay", "infohash": key,
                "magnet": h.get("magnet"), "name": h.get("name"),
                "seeders": seeders, "leechers": int(h.get("leechers", 0) or 0),
                "size_b": int(h.get("size_b", 0) or 0),
                "files": [hf["path"]],
                "file_size_b": hf["size_b"],
                "quality": quality, "lossless": lossless,
                "bitrate_kbps_est": est_kbps,
                "duration_est_delta_ms": dur_est_delta_ms,
                "match_type": match_type, "album_match": album_match,
                "ambiguous_in_release": ambiguous,
                "trust": trust, "confidence": confidence,
                "needs_account": False, "found": True,
            })
        if n_matched:
            rel_stats.append({
                "infohash": key, "provider": "apibay", "artist": artist_l,
                "name": h.get("name"), "seeders": int(h.get("seeders", 0) or 0),
                "size_b": int(h.get("size_b", 0) or 0), "files_total": len(audio_files),
                "tracks_matched": n_matched, "magnet": h.get("magnet"),
                "quality_hint": parse_quality("mp3", h.get("name", ""), 0, 0)[0],
            })

    rel_stats.sort(key=lambda r: (-r["tracks_matched"], -r["seeders"]))
    json.dump({"matched_tracks": matched, "releases": rel_stats}, open(OUT, "w"), ensure_ascii=False)
    print(f"Треков с торрент-кандидатами: {len(matched)} из {len(cat)}; раздач с матчами: {len(rel_stats)}")
    print("Топ раздач:")
    for r in rel_stats[:15]:
        print(f"  {r['tracks_matched']:3d}/{r['files_total']:3d} seed={r['seeders']:3d} {r['name'][:80]}")
    # качество
    from collections import Counter
    q = Counter()
    for isrc, lst in matched.items():
        best = max(lst, key=lambda c: c["trust"])
        q[best["quality"]] += 1
    print("Лучшее качество по трекам:", dict(q))

if __name__ == "__main__":
    main()
