#!/usr/bin/env python3
"""Deezer meta via curl (надёжнее urllib на медленной сети): track -> album -> nb_tracks."""
import json, os, subprocess, threading, time
from concurrent.futures import ThreadPoolExecutor, as_completed

DZ = "/home/alex/dev/spotik/sources/work/deezer_isrc.jsonl"
OUT = "/home/alex/dev/spotik/sources/work/deezer_meta.jsonl"
ALBUMS = "/home/alex/dev/spotik/sources/work/deezer_albums_v2.json"
UA = "spotik-sources/1.0"

tracks = {}
for line in open(DZ):
    r = json.loads(line)
    if r.get("deezer_id") and r.get("isrc"):
        tracks[r["deezer_id"]] = r["isrc"]

done = {}
if os.path.exists(OUT):
    for line in open(OUT):
        try:
            r = json.loads(line)
            if r.get("deezer_id") and r.get("album_id") and r.get("nb_tracks"):
                done[r["deezer_id"]] = r
        except Exception:
            pass

albums = {}
if os.path.exists(ALBUMS):
    try:
        albums = json.load(open(ALBUMS))
    except Exception:
        albums = {}

lock = threading.Lock()
todo = [tid for tid in tracks if tid not in done]
print(f"unique tracks {len(tracks)}, done {len(done)}, todo {len(todo)}, albums cached {len(albums)}", flush=True)


def curl_json(url, timeout=8):
    for attempt in range(2):
        try:
            p = subprocess.run(
                ["curl", "-s", "-m", str(timeout), "-A", UA, url],
                capture_output=True, text=True, timeout=timeout + 3,
            )
            if p.returncode == 0 and p.stdout.strip():
                d = json.loads(p.stdout)
                if isinstance(d, dict) and "error" in d and d["error"].get("code") == 4:
                    time.sleep(1.0)
                    continue
                return d
        except Exception:
            pass
        time.sleep(0.7)
    return None


def fetch_album(aid):
    with lock:
        if str(aid) in albums:
            return
    a = curl_json(f"https://api.deezer.com/album/{aid}")
    rec = None
    if isinstance(a, dict) and "error" not in a:
        rec = {
            "id": aid, "title": a.get("title"), "nb_tracks": a.get("nb_tracks"),
            "release_date": a.get("release_date"),
            "artist": (a.get("artist") or {}).get("name"),
            "tracks": [
                {"id": tr.get("id"), "title": tr.get("title"), "duration": tr.get("duration"),
                 "track_position": tr.get("track_position"), "disk_number": tr.get("disk_number")}
                for tr in (a.get("tracks") or {}).get("data", [])
            ],
        }
    else:
        rec = {"id": aid, "error": "failed"}
    with lock:
        albums[str(aid)] = rec


start = time.time()
n = 0
fo = open(OUT, "a")


def work(tid):
    t = curl_json(f"https://api.deezer.com/track/{tid}")
    if not isinstance(t, dict) or "error" in t:
        return {"deezer_id": tid, "isrc": tracks.get(tid), "error": "failed"}
    al = t.get("album") or {}
    aid = al.get("id")
    if aid:
        fetch_album(aid)
    rec = {
        "deezer_id": tid, "isrc": tracks.get(tid), "album_id": aid,
        "album_title": al.get("title"), "track_position": t.get("track_position"),
        "disk_number": t.get("disk_number"), "duration": t.get("duration"),
        "release_date": t.get("release_date"),
        "nb_tracks": (albums.get(str(aid)) or {}).get("nb_tracks") if aid else None,
    }
    return rec


with ThreadPoolExecutor(max_workers=25) as ex:
    futs = [ex.submit(work, tid) for tid in todo]
    for fut in as_completed(futs):
        rec = fut.result()
        with lock:
            fo.write(json.dumps(rec, ensure_ascii=False) + "\n")
            n += 1
            if n % 25 == 0:
                fo.flush()
                json.dump(dict(albums), open(ALBUMS + ".tmp", "w"), ensure_ascii=False); os.replace(ALBUMS + ".tmp", ALBUMS)
                print(f"{n}/{len(todo)} albums={len(albums)} elapsed={time.time()-start:.0f}s", flush=True)
fo.flush()
fo.close()
json.dump(dict(albums), open(ALBUMS + ".tmp", "w"), ensure_ascii=False); os.replace(ALBUMS + ".tmp", ALBUMS)
print(f"DONE {n} albums={len(albums)} elapsed={time.time()-start:.0f}s", flush=True)
