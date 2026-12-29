#!/usr/bin/env python3
"""YouTube-поиск через публичную HTML-страницу результатов (gzip), быстрый и с resume.

Пишет youtube_hits_html.jsonl: isrc, query, best {video_id,url,title,duration_s,channel,...}.
Матчинг: длительность ±3с (как в ТЗ), совпадение названия/артиста/канала.
"""
import json, os, re, sys, time, gzip, urllib.request, urllib.parse, threading, difflib, random
from concurrent.futures import ThreadPoolExecutor, as_completed

CATALOG = "/home/alex/dev/spotik/catalog.jsonl"
OUT = "/home/alex/dev/spotik/sources/work/youtube_hits_html.jsonl"
UA = "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"
LIMIT = int(sys.argv[1]) if len(sys.argv) > 1 else 0
WORKERS = int(sys.argv[2]) if len(sys.argv) > 2 else 8


def norm_title(s):
    s = (s or "").lower()
    s = re.sub(r"\b(feat|ft|featuring|prod|official|video|audio|lyrics?|topic|visualizer|remaster(?:ed)?|version)\b", " ", s)
    s = re.sub(r"[\[\]\(\){}_'\"`~?!.,;:—–\-|/\\]+", " ", s)
    s = re.sub(r"\s+", " ", s).strip()
    return s


def parse_duration(txt):
    if not txt:
        return None
    txt = txt.strip()
    parts = txt.split(":")
    try:
        if len(parts) == 2:
            return int(parts[0]) * 60 + int(parts[1])
        if len(parts) == 3:
            return int(parts[0]) * 3600 + int(parts[1]) * 60 + int(parts[2])
    except Exception:
        return None
    return None


def youtube_search(query):
    url = "https://www.youtube.com/results?search_query=" + urllib.parse.quote(query) + "&hl=ru"
    req = urllib.request.Request(url, headers={
        "User-Agent": UA,
        "Accept-Language": "ru-RU,ru;q=0.9,en;q=0.8",
        "Accept-Encoding": "gzip",
    })
    for attempt in range(3):
        try:
            with urllib.request.urlopen(req, timeout=15) as r:
                raw = r.read()
                if r.headers.get("Content-Encoding") == "gzip":
                    raw = gzip.decompress(raw)
                html = raw.decode("utf-8", "ignore")
            m = re.search(r"var ytInitialData = (\{.*?\});</script>", html)
            if not m:
                time.sleep(1 + attempt)
                continue
            data = json.loads(m.group(1))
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

            walk(data)
            results = []
            for vr in out[:10]:
                vid = vr.get("videoId")
                if not vid:
                    continue
                title = "".join(x.get("text", "") for x in (vr.get("title") or {}).get("runs", []))
                dur_txt = (vr.get("lengthText") or {}).get("simpleText")
                ch = ((vr.get("ownerText") or {}).get("runs") or [{}])[0].get("text", "")
                results.append({"video_id": vid, "title": title, "duration_s": parse_duration(dur_txt), "channel": ch})
            return results, None
        except Exception as e:
            err = str(e)[:150]
            time.sleep(1.5 * (attempt + 1))
    return [], err if "err" in locals() else "failed"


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
    if os.path.exists(OUT):
        for l in open(OUT):
            try:
                r = json.loads(l)
                if r.get("isrc"):
                    done.add(r["isrc"])
            except Exception:
                pass
    # приоритет: сначала треки без торрент-матча, потом остальные
    matched = set()
    if os.path.exists("/home/alex/dev/spotik/sources/work/matches_v2.json"):
        try:
            matched = set(json.load(open("/home/alex/dev/spotik/sources/work/matches_v2.json"))["matched_tracks"])
        except Exception:
            pass
    todo = [e for e in cat if e["isrc"] not in done]
    todo.sort(key=lambda e: (e["isrc"] in matched, e["isrc"]))
    if LIMIT:
        todo = todo[:LIMIT]
    print(f"todo {len(todo)} done {len(done)} workers {WORKERS}", flush=True)

    def work(e):
        q = f"{' '.join(e['artists'])} {e['title']}"
        results, err = youtube_search(q)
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
