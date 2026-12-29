#!/usr/bin/env python3
"""YouTube-поиск via публичный InnerTube-эндпоинт веб-клиента (тот же поиск, что у yt-dlp/HTML).

Пишет youtube_hits_api.jsonl (resume) с полями isrc, query, best, candidates.
"""
import json, os, re, sys, time, gzip, urllib.request, urllib.parse, threading, difflib
from concurrent.futures import ThreadPoolExecutor, as_completed

CATALOG = "/home/alex/dev/spotik/catalog.jsonl"
OUT = "/home/alex/dev/spotik/sources/work/youtube_hits_api.jsonl"
UA = "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"
WORKERS = int(sys.argv[1]) if len(sys.argv) > 1 else 12
LIMIT = int(sys.argv[2]) if len(sys.argv) > 2 else 0


def get_key():
    for _ in range(3):
        try:
            req = urllib.request.Request("https://www.youtube.com/results?search_query=test&hl=ru",
                                         headers={"User-Agent": UA, "Accept-Encoding": "gzip"})
            with urllib.request.urlopen(req, timeout=20) as r:
                raw = r.read()
                if r.headers.get("Content-Encoding") == "gzip":
                    raw = gzip.decompress(raw)
            html = raw.decode("utf-8", "ignore")
            m = re.search(r'"INNERTUBE_API_KEY":"([^"]+)"', html)
            if m:
                return m.group(1)
        except Exception:
            time.sleep(2)
    raise RuntimeError("no innertube key")


KEY = get_key()
CLIENT_VERSION = "2.20241201.01.00"


def norm_title(s):
    s = (s or "").lower()
    s = re.sub(r"\b(feat|ft|featuring|prod|official|video|audio|lyrics?|topic|visualizer|remaster(?:ed)?|version)\b", " ", s)
    s = re.sub(r"[\[\]\(\){}_'\"`~?!.,;:—–\-|/\\]+", " ", s)
    s = re.sub(r"\s+", " ", s).strip()
    return s


def parse_duration(txt):
    if not txt:
        return None
    parts = txt.strip().split(":")
    try:
        if len(parts) == 2:
            return int(parts[0]) * 60 + int(parts[1])
        if len(parts) == 3:
            return int(parts[0]) * 3600 + int(parts[1]) * 60 + int(parts[2])
    except Exception:
        return None
    return None


def innertube_search(query):
    body = {
        "context": {"client": {"clientName": "WEB", "clientVersion": CLIENT_VERSION, "hl": "ru", "gl": "RU"}},
        "query": query,
    }
    data = json.dumps(body).encode()
    url = f"https://www.youtube.com/youtubei/v1/search?prettyPrint=false&key={KEY}"
    last_err = None
    for attempt in range(3):
        try:
            req = urllib.request.Request(url, data=data, headers={
                "User-Agent": UA,
                "Content-Type": "application/json",
                "Accept-Encoding": "gzip",
                "Accept-Language": "ru-RU,ru;q=0.9",
            })
            with urllib.request.urlopen(req, timeout=20) as r:
                raw = r.read()
                if r.headers.get("Content-Encoding") == "gzip":
                    raw = gzip.decompress(raw)
            d = json.loads(raw)
            out = []

            def walk(o):
                if isinstance(o, dict):
                    if "videoRenderer" in o:
                        out.append(o["videoRenderer"])
                    for v in o.values():
                        walk(v)
                elif isinstance(o, list):
                    for v in o:
                        walk(v)

            walk(d)
            results = []
            for vr in out[:10]:
                vid = vr.get("videoId")
                if not vid:
                    continue
                title = "".join(x.get("text", "") for x in (vr.get("title") or {}).get("runs", []))
                dur_txt = (vr.get("lengthText") or {}).get("simpleText")
                ch = ((vr.get("ownerText") or {}).get("runs") or [{}])[0].get("text", "")
                results.append({"video_id": vid, "title": title, "duration_s": parse_duration(dur_txt), "channel": ch})
            if results:
                return results, None
            last_err = "no_results"
        except Exception as e:
            last_err = str(e)[:150]
        time.sleep(1.5 * (attempt + 1))
    return [], last_err


def score(e, title, duration_s, channel):
    artist_n = [norm_title(a) for a in e["artists"] if norm_title(a)]
    t_n = norm_title(e["title"])
    r_n = norm_title(title)
    r_core = r_n
    for a in artist_n:
        if a and r_core.startswith(a + " "):
            r_core = r_core[len(a) + 1:]
        if a and r_core.endswith(" " + a):
            r_core = r_core[: -(len(a) + 1)]
    ratio = difflib.SequenceMatcher(None, t_n, r_core).ratio()
    if t_n == r_core:
        ratio = max(ratio, 0.95)
    ch_n = norm_title(channel)
    artist_hit = any(a and (a in r_n or a in ch_n) for a in artist_n)
    delta = None
    if duration_s is not None and e.get("duration_ms"):
        delta = int(duration_s * 1000 - e["duration_ms"])
    dur_ok = delta is not None and abs(delta) <= 3000
    sc = 0.0
    if ratio >= 0.55:
        sc += 0.35 * min(1.0, ratio)
    if artist_hit:
        sc += 0.30
    if dur_ok:
        sc += 0.30
    elif delta is not None and abs(delta) <= 6000:
        sc += 0.12
    if not artist_hit and ratio < 0.8:
        sc *= 0.35
    return round(sc, 3), ratio, artist_hit, delta, dur_ok


def main():
    cat = [json.loads(l) for l in open(CATALOG)]
    done = set()
    for p in ("/home/alex/dev/spotik/sources/work/youtube_hits_api.jsonl", "/home/alex/dev/spotik/sources/work/youtube_hits_html.jsonl", "/home/alex/dev/spotik/sources/work/youtube_hits.jsonl"):
        if os.path.exists(p):
            for l in open(p):
                try:
                    r = json.loads(l)
                    if r.get("isrc"):
                        done.add(r["isrc"])
                except Exception:
                    pass
    matched = set()
    try:
        matched = set(json.load(open("/home/alex/dev/spotik/sources/work/matches_v2.json"))["matched_tracks"])
    except Exception:
        pass
    todo = [e for e in cat if e["isrc"] not in done]
    todo.sort(key=lambda e: (e["isrc"] in matched, e["isrc"]))  # сначала без торрент-матча
    if LIMIT:
        todo = todo[:LIMIT]
    print(f"key={KEY[:8]}... todo {len(todo)} done {len(done)} workers {WORKERS}", flush=True)

    def work(e):
        q = f"{' '.join(e['artists'])} {e['title']}"
        results, err = innertube_search(q)
        cands = []
        for r in results:
            sc, ratio, artist_hit, delta, dur_ok = score(e, r["title"], r["duration_s"], r["channel"])
            cands.append({
                "video_id": r["video_id"], "url": f"https://www.youtube.com/watch?v={r['video_id']}",
                "title": r["title"], "duration_s": r["duration_s"], "channel": r["channel"],
                "score": sc, "title_ratio": round(ratio, 3), "artist_hit": artist_hit,
                "delta_ms": delta, "duration_ok_3s": dur_ok,
            })
        cands.sort(key=lambda c: -c["score"])
        best = cands[0] if cands and cands[0]["score"] >= 0.6 else None
        return {"isrc": e["isrc"], "query": q, "best": best, "candidates": cands[:3], "err": err}

    lock = threading.Lock()
    fo = open(OUT, "a")
    start = time.time()
    n = 0
    found = 0
    with ThreadPoolExecutor(max_workers=WORKERS) as ex:
        futs = {ex.submit(work, e): e for e in todo}
        for fut in as_completed(futs):
            rec = fut.result()
            with lock:
                fo.write(json.dumps(rec, ensure_ascii=False) + "\n")
                n += 1
                if rec.get("best"):
                    found += 1
                if n % 50 == 0:
                    fo.flush()
                    print(f"{n}/{len(todo)} found={found} elapsed={time.time()-start:.0f}s", flush=True)
    fo.flush()
    fo.close()
    print(f"DONE n={n} found={found} elapsed={time.time()-start:.0f}s", flush=True)


if __name__ == "__main__":
    main()
