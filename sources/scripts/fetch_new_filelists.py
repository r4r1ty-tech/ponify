#!/usr/bin/env python3
"""Файл-листы только для раздач, которых ещё нет в apibay_files(_v2).jsonl."""
import json, os, time, urllib.request, threading
from concurrent.futures import ThreadPoolExecutor, as_completed

HITS = "/home/alex/dev/spotik/sources/work/torrent_hits.jsonl"
OUT = "/home/alex/dev/spotik/sources/work/apibay_files_v2.jsonl"
UA = "Mozilla/5.0 (X11; Linux x86_64) Firefox/128.0"

releases = {}
for l in open(HITS):
    h = json.loads(l)
    if h.get("src") == "apibay" and h.get("info_hash") and h["info_hash"] not in releases:
        releases[h["info_hash"]] = h

seen = set()
for p in ["/home/alex/dev/spotik/sources/work/apibay_files.jsonl", OUT]:
    if os.path.exists(p):
        for l in open(p):
            try:
                seen.add(json.loads(l)["info_hash"])
            except Exception:
                pass

todo = [(k, h) for k, h in releases.items() if k not in seen]
print("todo", len(todo), flush=True)


def parse(body):
    raw = json.loads(body)
    out = []
    if not isinstance(raw, list):
        return out
    for f in raw:
        if not isinstance(f, dict) or "name" not in f or "size" not in f:
            continue
        n = f["name"]
        s = f["size"]
        if isinstance(n, dict):
            n = n.get("0", "")
        elif isinstance(n, list):
            n = n[0] if n else ""
        if isinstance(s, dict):
            s = s.get("0", "0")
        elif isinstance(s, list):
            s = s[0] if s else "0"
        if not n or "Filelist not found" in str(n):
            continue
        out.append({"name": str(n), "size": str(s)})
    return out


def fetch(url):
    for a in range(2):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": UA})
            return urllib.request.urlopen(req, timeout=15).read().decode("utf-8", "ignore")
        except Exception:
            time.sleep(1)
    return None


def work(it):
    k, h = it
    b = fetch(f"https://apibay.org/f.php?id={h['id']}")
    files = []
    if b:
        try:
            files = parse(b)
        except Exception:
            pass
    return k, h, files


lock = threading.Lock()
fo = open(OUT, "a")
found = 0
n = 0
with ThreadPoolExecutor(max_workers=5) as ex:
    futs = [ex.submit(work, it) for it in todo]
    for f in as_completed(futs):
        k, h, files = f.result()
        h2 = dict(h)
        h2["files"] = files
        with lock:
            fo.write(json.dumps(h2, ensure_ascii=False) + "\n")
            n += 1
            if files:
                found += 1
            if n % 50 == 0:
                fo.flush()
                print(f"{n}/{len(todo)} found={found}", flush=True)
fo.close()
print("done found=", found, flush=True)
