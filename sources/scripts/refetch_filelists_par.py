#!/usr/bin/env python3
"""Параллельная перекачка файл-листов apibay (оба формата ответа f.php), с resume."""
import json, time, urllib.request, threading, os
from concurrent.futures import ThreadPoolExecutor, as_completed

HITS = "/home/alex/dev/spotik/sources/work/torrent_hits.jsonl"
FILES = "/home/alex/dev/spotik/sources/work/apibay_files.jsonl"
V2 = "/home/alex/dev/spotik/sources/work/apibay_files_v2.jsonl"
UA = "Mozilla/5.0 (X11; Linux x86_64) Firefox/128.0"

releases = {}
for line in open(HITS):
    h_ = json.loads(line)
    if h_["src"] == "apibay" and h_["info_hash"] not in releases:
        releases[h_["info_hash"]] = h_

have = {}
for path in (FILES, V2):
    if os.path.exists(path):
        for line in open(path):
            r = json.loads(line)
            if r.get("files"):
                have[r["info_hash"]] = r["files"]

def parse(body):
    raw = json.loads(body)
    out = []
    if not isinstance(raw, list):
        return out
    for f in raw:
        if not isinstance(f, dict) or "name" not in f or "size" not in f:
            continue
        n = f["name"]; s = f["size"]
        if isinstance(n, dict): n = n.get("0", "")
        elif isinstance(n, list): n = n[0] if n else ""
        if isinstance(s, dict): s = s.get("0", "0")
        elif isinstance(s, list): s = s[0] if s else "0"
        if not n or "Filelist not found" in str(n):
            continue
        out.append({"name": str(n), "size": str(s)})
    return out

def fetch(url, timeout=20):
    for attempt in range(3):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": UA})
            with urllib.request.urlopen(req, timeout=timeout) as r:
                return r.read().decode("utf-8", errors="ignore")
        except Exception:
            time.sleep(1.5 * (attempt + 1))
    return None

todo = [(k, h_) for k, h_ in releases.items() if k not in have]
print(f"todo: {len(todo)} (cached with files: {len(have)})", flush=True)
lock = threading.Lock()
fo = open(V2, "a")
found = 0; n = 0; start = time.time()

def work(item):
    key, h_ = item
    body = fetch(f"https://apibay.org/f.php?id={h_['id']}")
    files = []
    if body:
        try:
            files = parse(body)
        except Exception:
            files = []
    return key, h_, files

with ThreadPoolExecutor(max_workers=6) as ex:
    futs = [ex.submit(work, it) for it in todo]
    for fut in as_completed(futs):
        key, h_, files = fut.result()
        h2 = dict(h_); h2["files"] = files
        with lock:
            fo.write(json.dumps(h2, ensure_ascii=False) + "\n")
            if files: found += 1
            n += 1
            if n % 100 == 0:
                fo.flush()
                print(f"{n}/{len(todo)} found={found} elapsed={time.time()-start:.0f}s", flush=True)
fo.flush(); fo.close()
print(f"done found={found} elapsed={time.time()-start:.0f}s", flush=True)
