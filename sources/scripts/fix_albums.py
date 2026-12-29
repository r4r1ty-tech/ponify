#!/usr/bin/env python3
"""Дозагрузка/починка Albumn метаданных Deezer: битые/отсутствующие альбомы + трек-листы для альбомов >50%."""
import json, os, subprocess, threading, time
from concurrent.futures import ThreadPoolExecutor, as_completed
from collections import defaultdict, Counter

WORK = "/home/alex/dev/spotik/sources/work"
ALBUMS = f"{WORK}/deezer_albums_v2.json"
META = f"{WORK}/deezer_meta.jsonl"
CATALOG = "/home/alex/dev/spotik/catalog.jsonl"
UA = "spotik-sources/1.0"
LOCK = threading.Lock()

albums = json.load(open(ALBUMS)) if os.path.exists(ALBUMS) else {}

dz_isrc = {}
for l in open("/home/alex/dev/spotik/sources/work/deezer_isrc.jsonl"):
    r = json.loads(l)
    if r.get("deezer_id"):
        dz_isrc[r["isrc"].upper()] = r["deezer_id"]

meta = {}
for l in open(META):
    try:
        r = json.loads(l)
        if r.get("deezer_id") and r.get("album_id"):
            meta[r["deezer_id"]] = r
    except Exception:
        pass

cat = [json.loads(l) for l in open(CATALOG)]
groups = defaultdict(list)
for e in cat:
    groups[((e.get("artists") or [""])[0].lower().strip(), (e.get("album") or "").strip().lower())].append(e)

needed = set()
# 1) альбомы, где нет nb_tracks в кэше
for tid, r in meta.items():
    aid = r.get("album_id")
    if not aid:
        continue
    al = albums.get(str(aid))
    if not al or al.get("error") or not al.get("nb_tracks"):
        needed.add(int(aid))
# 2) трек-листы для альбомов >50% (total>=2)
for key, tracks in groups.items():
    counts = Counter()
    aids = Counter()
    for e in tracks:
        did = dz_isrc.get(e["isrc"].upper())
        m = meta.get(did) if did else None
        if not m:
            continue
        aid = m.get("album_id")
        if aid:
            aids[aid] += 1
            al = albums.get(str(aid))
            if al and al.get("nb_tracks"):
                counts[int(al["nb_tracks"])] += 1
            elif m.get("nb_tracks"):
                counts[int(m["nb_tracks"])] += 1
    if not aids or not counts:
        continue
    total = counts.most_common(1)[0][0]
    if len(tracks) * 2 > total and total >= 2:
        aid = aids.most_common(1)[0][0]
        al = albums.get(str(aid))
        if not al or al.get("error") or not al.get("tracks"):
            needed.add(int(aid))

print("needed albums", len(needed), flush=True)


def curl_json(url, timeout=10):
    for attempt in range(3):
        try:
            p = subprocess.run(["curl", "-s", "-m", str(timeout), "-A", UA, url],
                               capture_output=True, text=True, timeout=timeout + 3)
            if p.returncode == 0 and p.stdout.strip():
                d = json.loads(p.stdout)
                if isinstance(d, dict) and "error" in d:
                    if d["error"].get("code") == 4:
                        time.sleep(1.2)
                        continue
                    return d
                return d
        except Exception:
            pass
        time.sleep(0.8)
    return None


def fetch(aid):
    a = curl_json(f"https://api.deezer.com/album/{aid}")
    if isinstance(a, dict) and "error" not in a:
        return aid, {
            "id": aid, "title": a.get("title"), "nb_tracks": a.get("nb_tracks"),
            "release_date": a.get("release_date"),
            "artist": (a.get("artist") or {}).get("name"),
            "tracks": [
                {"id": tr.get("id"), "title": tr.get("title"), "duration": tr.get("duration"),
                 "track_position": tr.get("track_position"), "disk_number": tr.get("disk_number")}
                for tr in (a.get("tracks") or {}).get("data", [])
            ],
        }
    return aid, None


start = time.time(); n = 0; ok = 0
with ThreadPoolExecutor(max_workers=6) as ex:
    futs = [ex.submit(fetch, a) for a in needed]
    for fut in as_completed(futs):
        aid, rec = fut.result()
        with LOCK:
            n += 1
            if rec:
                albums[str(aid)] = rec
                ok += 1
            if n % 25 == 0:
                print(f"{n}/{len(needed)} ok={ok} elapsed={time.time()-start:.0f}s", flush=True)
            if n % 50 == 0:
                json.dump(albums, open(ALBUMS + ".tmp", "w"), ensure_ascii=False)
                os.replace(ALBUMS + ".tmp", ALBUMS)
json.dump(albums, open(ALBUMS + ".tmp", "w"), ensure_ascii=False)
os.replace(ALBUMS + ".tmp", ALBUMS)
print(f"DONE {n} ok={ok} albums={len(albums)} elapsed={time.time()-start:.0f}s", flush=True)
