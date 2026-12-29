#!/usr/bin/env python3
"""YouTube-поиск через yt-dlp (flat playlist, ytsearchN) по каталогу.

Пишет youtube_hits.jsonl (resume): isrc, query, best {video_id,url,title,duration_s,channel,delta_ms,score}, candidates.
"""
import json, os, re, subprocess, time, threading, difflib, sys
from concurrent.futures import ThreadPoolExecutor, as_completed

CATALOG = "/home/alex/dev/spotik/catalog.jsonl"
OUT = "/home/alex/dev/spotik/sources/work/youtube_hits.jsonl"
UA = "Mozilla/5.0 (X11; Linux x86_64) Firefox/128.0"
LIMIT = int(sys.argv[1]) if len(sys.argv) > 1 else 0  # 0 = all
WORKERS = int(sys.argv[2]) if len(sys.argv) > 2 else 4

def norm_title(s):
    s = s.lower()
    s = re.sub(r"\b(feat|ft|featuring|prod|official|video|audio|lyrics?|topic|visualizer)\b", " ", s)
    s = re.sub(r"[\[\]\(\){}_'\"`~?!.,;:—–\-|/\\]+", " ", s)
    s = re.sub(r"\s+", " ", s).strip()
    return s

cat = [json.loads(l) for l in open(CATALOG)]
done = set()
if os.path.exists(OUT):
    for l in open(OUT):
        try:
            r = json.loads(l)
            if r.get("isrc"):
                done.add(r["isrc"])
        except Exception:
            pass
todo = [e for e in cat if e["isrc"] not in done]
if LIMIT:
    todo = todo[:LIMIT]
print(f"todo {len(todo)} done {len(done)} workers {WORKERS}", flush=True)

def search(query, n=3, timeout=22):
    cmd = [
        "yt-dlp", "--flat-playlist", "--no-warnings", "--ignore-errors",
        "--socket-timeout", "8", "--retries", "1", "--extractor-retries", "1",
        "--print", "%(id)s\t%(title)s\t%(duration)s\t%(channel)s\t%(channel_id)s",
        f"ytsearch{n}:{query}",
    ]
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout)
        return p.stdout.splitlines(), (p.stderr or "").strip()[-200:]
    except subprocess.TimeoutExpired:
        return [], "timeout"
    except Exception as e:
        return [], str(e)[:200]

def score(e, title, duration_s, channel):
    artist_n = [norm_title(a) for a in e["artists"]]
    t_n = norm_title(e["title"])
    r_n = norm_title(title)
    # remove artist prefix in result title
    r_core = r_n
    for a in artist_n:
        if a and r_core.startswith(a + " "):
            r_core = r_core[len(a) + 1:]
        if a and r_core.endswith(" " + a):
            r_core = r_core[: -(len(a) + 1)]
    ratio = difflib.SequenceMatcher(None, t_n, r_core).ratio()
    if t_n == r_core:
        ratio = max(ratio, 0.95)
    artist_hit = any(a and (a in r_n or a in norm_title(channel or "")) for a in artist_n)
    delta = None
    if duration_s is not None and e.get("duration_ms"):
        delta = int(duration_s * 1000 - e["duration_ms"])
    dur_ok = delta is not None and abs(delta) <= 3000
    sc = 0.0
    if ratio >= 0.55: sc += 0.35 * min(1.0, ratio)
    if artist_hit: sc += 0.30
    if dur_ok: sc += 0.30
    elif delta is not None and abs(delta) <= 6000: sc += 0.12
    if not artist_hit and ratio < 0.8: sc *= 0.35
    return round(sc, 3), ratio, artist_hit, delta, dur_ok

def work(e):
    q = f"{' '.join(e['artists'])} {e['title']}"
    lines, err = search(q, n=3)
    cands = []
    for ln in lines:
        parts = ln.split("\t")
        if len(parts) < 3 or not parts[0] or parts[0] == "NA":
            continue
        vid = parts[0]
        title = parts[1] if len(parts) > 1 else ""
        try:
            dur = float(parts[2]) if parts[2] not in ("", "NA", "None") else None
        except Exception:
            dur = None
        channel = parts[3] if len(parts) > 3 else ""
        sc, ratio, artist_hit, delta, dur_ok = score(e, title, dur, channel)
        cands.append({
            "video_id": vid, "url": f"https://www.youtube.com/watch?v={vid}",
            "title": title, "duration_s": dur, "channel": channel,
            "score": sc, "title_ratio": round(ratio, 3), "artist_hit": artist_hit,
            "delta_ms": delta, "duration_ok_3s": dur_ok,
        })
    cands.sort(key=lambda c: -c["score"])
    best = cands[0] if cands and cands[0]["score"] >= 0.6 else None
    return {"isrc": e["isrc"], "query": q, "best": best, "candidates": cands[:3], "err": err or None}

lock = threading.Lock(); fo = open(OUT, "a"); start = time.time(); n = 0; found = 0
with ThreadPoolExecutor(max_workers=WORKERS) as ex:
    futs = {ex.submit(work, e): e for e in todo}
    for fut in as_completed(futs):
        rec = fut.result()
        with lock:
            fo.write(json.dumps(rec, ensure_ascii=False) + "\n")
            n += 1
            if rec.get("best"):
                found += 1
            if n % 25 == 0:
                fo.flush()
                print(f"{n}/{len(todo)} found={found} elapsed={time.time()-start:.0f}s", flush=True)
fo.flush(); fo.close()
print(f"DONE n={n} found={found} elapsed={time.time()-start:.0f}s", flush=True)
