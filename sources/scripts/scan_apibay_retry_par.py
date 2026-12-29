#!/usr/bin/env python3
"""Параллельный повторный скан apibay по артистам без хитов."""
import json, time, urllib.parse, urllib.request, threading
from concurrent.futures import ThreadPoolExecutor, as_completed

STATS = json.load(open("/home/alex/dev/spotik/sources/work/artist_stats.json"))
HITS = "/home/alex/dev/spotik/sources/work/torrent_hits.jsonl"
UA = "Mozilla/5.0 (X11; Linux x86_64) Firefox/128.0"

have_artists = set(); have_hash = set()
for line in open(HITS):
    h = json.loads(line)
    if h.get("src") == "apibay":
        have_artists.add(h["artist"]); have_hash.add(h["info_hash"])

all_artists = [a["name"] for a in STATS["artists"]]
todo = [a for a in all_artists if a.lower() not in have_artists and a.lower().strip()]
print(f"todo artists: {len(todo)}", flush=True)

def fetch(url, timeout=20):
    for attempt in range(3):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": UA})
            with urllib.request.urlopen(req, timeout=timeout) as r:
                return r.read().decode("utf-8", errors="ignore")
        except Exception:
            time.sleep(1.5 * (attempt + 1))
    return None

def work(a):
    body = fetch("https://apibay.org/q.php?q=" + urllib.parse.quote(a))
    if not body:
        return a, None
    try:
        items = json.loads(body)
    except Exception:
        return a, None
    if isinstance(items, dict): items = []
    res = []
    for it in items:
        name = it.get("name", "")
        ih = it.get("info_hash") or ""
        if it.get("id") == "0" or not ih or set(ih) == {"0"} or ih in have_hash:
            continue
        if a.lower() not in name.lower().replace("_", " "):
            continue
        if it.get("category", "") not in ("101", "102", "100"):
            continue
        res.append({
            "src": "apibay", "artist": a.lower(), "id": it.get("id"), "info_hash": ih,
            "name": name, "size_b": int(it.get("size", 0) or 0),
            "seeders": int(it.get("seeders", 0) or 0), "leechers": int(it.get("leechers", 0) or 0),
            "num_files": int(it.get("num_files", 0) or 0),
            "added": it.get("added"), "username": it.get("username"),
            "magnet": f"magnet:?xt=urn:btih:{ih}&dn={urllib.parse.quote(name)}",
        })
    return a, res

lock = threading.Lock(); out = open(HITS, "a")
start = time.time(); n = 0; new_rel = 0; new_art = 0
with ThreadPoolExecutor(max_workers=4) as ex:
    futs = [ex.submit(work, a) for a in todo]
    for fut in as_completed(futs):
        a, res = fut.result()
        with lock:
            n += 1
            if res:
                new_art += 1; new_rel += len(res)
                for r in res:
                    if r["info_hash"] not in have_hash:
                        have_hash.add(r["info_hash"])
                        out.write(json.dumps(r, ensure_ascii=False) + "\n")
                out.flush()
            if n % 50 == 0:
                print(f"{n}/{len(todo)} new_rel={new_rel} new_art={new_art} elapsed={time.time()-start:.0f}s", flush=True)
print(f"done new_rel={new_rel} new_art={new_art} elapsed={time.time()-start:.0f}s", flush=True)
