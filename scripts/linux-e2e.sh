#!/usr/bin/env bash
# Ponify Linux L3 live E2E: local ponify-syncd 0.3.1 + production JVM CLI (app-image launcher)
# two/three clients, fixtures 20 FLAC + 5 Opus, exact clocks, wanted/mock-fetcher, M3U,
# tombstone -> trash (no resurrection, fresh client C), restore, 429 Retry-After, offline outbox,
# 401 no-retry, secret scan and report. Hermetic: tmp port/DB/XDG dirs, no external network.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APP_LINUX="$ROOT/app-linux"
PY="${PYTHON:-python3}"
FIXTURES="$ROOT/scripts/e2e_fixtures.py"
CLI="${PONIFY_CLI:-$APP_LINUX/desktopApp/build/compose/binaries/main/app/Ponify/bin/Ponify}"
KEEP_TMP="${KEEP_TMP:-0}"

unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY all_proxy NO_PROXY no_proxy || true
export PYTHONDONTWRITEBYTECODE=1
export PYTHONUTF8=1
umask 077

if [ ! -x "$CLI" ]; then
  echo "CLI не найден: $CLI" >&2
  echo "Соберите app-image: ./gradlew -Prustify.desktop=true -Prustify.loginHelper=false :desktopApp:createDistributable" >&2
  exit 2
fi
for tool in go "$PY" ffmpeg ffprobe; do
  command -v "$tool" >/dev/null 2>&1 || { echo "не найден инструмент $tool" >&2; exit 2; }
done

mkdir -p /tmp/opencode 2>/dev/null || true
TMP="$(mktemp -d /tmp/opencode/ponify-linux-e2e.XXXXXX 2>/dev/null || mktemp -d)"
export GOCACHE="$TMP/gocache"
export GOTELEMETRY=off
TS="$(date +%Y%m%d-%H%M%S)"
ART="$ROOT/artifacts/linux-l3-e2e-$TS"
mkdir -p "$ART" "$TMP/tokens" "$TMP/bin"
CHECKS="$ART/checks.tsv"
: > "$CHECKS"
START_SECONDS=$SECONDS
PIDS=()
MAIN_PID=""
RATE_PID=""
CUR_STEP="init"
TOK_A="$TMP/tokens/linux-a.token"
TOK_B="$TMP/tokens/android-b.token"
TOK_C="$TMP/tokens/linux-c.token"
TOK_RL="$TMP/tokens/rl-device.token"
TOK_BAD="$TMP/tokens/invalid.token"
BASE=""
PORT=""
DB="$TMP/main.db"
SYNCD="$TMP/bin/ponify-syncd"

log()  { printf '==> %s\n' "$*"; }
fail() {
  local msg="$*"
  printf 'FAIL\t%s\t%s\n' "$CUR_STEP" "$msg" >> "$CHECKS" || true
  printf 'ОШИБКА: %s\n' "$msg" >&2
  printf 'Артефакты: %s\n' "$ART" >&2
  exit 1
}
ok() {
  printf 'PASS\t%s\n' "$1" >> "$CHECKS"
  printf '  [ok] %s\n' "$1"
}
py_assert() {
  local desc="$1"; shift
  if ! "$PY" "$@" >/dev/null; then
    printf 'FAIL\t%s\t%s\n' "$CUR_STEP" "$desc" >> "$CHECKS" || true
    printf 'ОШИБКА проверки: %s\n' "$desc" >&2
    exit 1
  fi
  printf 'PASS\t%s\n' "$desc" >> "$CHECKS"
  printf '  [ok] %s\n' "$desc"
}

on_signal() {
  local name="$1" rc="$2"
  set +e
  printf 'FAIL\t%s\tinterrupted by %s\n' "${CUR_STEP:-?}" "$name" >> "$CHECKS" 2>/dev/null || true
  printf 'ПРЕРВАНО: %s (код %s)\n' "$name" "$rc" >&2
  exit "$rc"
}

stop_pid() {
  local pid="$1"
  [ -z "$pid" ] && return 0
  if kill -0 "$pid" 2>/dev/null; then
    kill -TERM "$pid" 2>/dev/null || true
    local i
    for i in $(seq 1 80); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.05
    done
    if kill -0 "$pid" 2>/dev/null; then
      kill -KILL "$pid" 2>/dev/null || true
    fi
    wait "$pid" 2>/dev/null || true
  fi
}

cleanup() {
  local rc=$?
  trap - EXIT
  trap '' INT TERM
  set +e
  stop_pid "${RATE_PID:-}"
  stop_pid "${MAIN_PID:-}"
  if [ "$KEEP_TMP" != "1" ] && [ -n "${TMP:-}" ] && [ -d "$TMP" ]; then
    rm -rf "$TMP"
  elif [ "$KEEP_TMP" = "1" ] && [ -n "${TMP:-}" ]; then
    printf 'TMP сохранён: %s\n' "$TMP" >&2
  fi
  exit "$rc"
}
trap cleanup EXIT
trap 'on_signal INT 130' INT
trap 'on_signal TERM 143' TERM

free_port() {
  "$PY" - <<'PY'
import socket
s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()
PY
}

wait_http() {
  local url="$1" tries="${2:-150}"
  "$PY" - "$url" "$tries" <<'PY'
import sys, time, urllib.request
url, tries = sys.argv[1], int(sys.argv[2])
last = None
for _ in range(tries):
    try:
        with urllib.request.urlopen(url, timeout=1.0) as resp:
            if resp.status == 200:
                sys.exit(0)
    except Exception as exc:
        last = type(exc).__name__
    time.sleep(0.05)
print(f"timeout {url}: {last}", file=sys.stderr)
sys.exit(1)
PY
}

make_config() {
  # make_config <path> <server_url> <device_id> <library> <token_file>
  "$PY" - "$@" <<'PY'
import json, sys
from pathlib import Path
path, server, device, library, token = sys.argv[1:6]
Path(path).parent.mkdir(parents=True, exist_ok=True)
Path(path).write_text(json.dumps({
    "server_url": server,
    "device_id": device,
    "library_root": library,
    "token_file": token,
    "auto_download": False,
    "fetcher_path": "ponify-fetcher",
}, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
PY
}

run_cli() {
  # run_cli <expected_rc> <xdg_root> <device> <log_file> <args...>
  local expected="$1" xdg="$2" device="$3" logfile="$4"; shift 4
  mkdir -p "$xdg/data" "$xdg/config" "$xdg/state" "$TMP/home-$device"
  set +e
  env -u http_proxy -u https_proxy -u HTTP_PROXY -u HTTPS_PROXY -u ALL_PROXY -u all_proxy \
    XDG_DATA_HOME="$xdg/data" XDG_CONFIG_HOME="$xdg/config" XDG_STATE_HOME="$xdg/state" \
    HOME="$TMP/home-$device" PYTHONUTF8=1 \
    "$CLI" --ponify-sync "$@" >"$logfile" 2>&1
  local rc=$?
  set -e
  if [ "$rc" -ne "$expected" ]; then
    echo "CLI exit=$rc expected=$expected; log tail:" >&2
    tail -40 "$logfile" >&2 || true
    fail "CLI exit $rc != $expected ($device)"
  fi
}

snapshot_to_file() {
  # snapshot_to_file <base_url> <token_file> <out_json>
  "$PY" - "$@" <<'PY'
import json, sys, urllib.request
from pathlib import Path
base, token_path, out = sys.argv[1:4]
token = Path(token_path).read_text(encoding="utf-8").strip()
req = urllib.request.Request(base.rstrip("/") + "/v1/snapshot?include_deleted=1")
req.add_header("Accept", "application/json")
req.add_header("Authorization", "Bearer " + token)
with urllib.request.urlopen(req, timeout=15) as resp:
    data = resp.read()
Path(out).write_bytes(data)
json.loads(data.decode("utf-8"))
PY
}

start_main_server() {
  "$SYNCD" serve --addr "127.0.0.1:$PORT" --db "$DB" >>"$ART/server.log" 2>&1 &
  MAIN_PID=$!
  wait_http "http://127.0.0.1:$PORT/healthz" || fail "ponify-syncd не поднялся на 127.0.0.1:$PORT"
}

# --------------------------------------------------------------------------------------------
log "L3 E2E: сборка ponify-syncd 0.3.1 и фикстуры"
CUR_STEP="build"
( cd "$ROOT/server" && go build -o "$SYNCD" ./cmd/ponify-syncd ) >"$ART/build-server.log" 2>&1 || fail "сборка server/ponify-syncd"
"$SYNCD" --version >"$ART/syncd-version.txt" 2>&1 || fail "ponify-syncd --version"
[ "$(cat "$ART/syncd-version.txt")" = "0.3.1" ] || fail "ожидался ponify-syncd 0.3.1, получено $(cat "$ART/syncd-version.txt")"
"$PY" "$FIXTURES" --root "$ROOT" --tmp "$TMP" >"$ART/fixtures.out" 2>"$ART/fixtures.log" || fail "генерация фикстур"
LIB_A="$TMP/library-A"
LIB_B="$TMP/library-B"
LIB_C="$TMP/library-C"
mkdir -p "$LIB_B" "$LIB_C"
META="$TMP/fixtures-meta.json"
X_ID="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["tracks"][0]["track_id"])' "$META")"
X_PATH="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["tracks"][0]["path"])' "$META")"
Z_ID="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["tracks"][1]["track_id"])' "$META")"
Z_PATH="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["tracks"][1]["path"])' "$META")"
Z_BASENAME="$(basename "$Z_PATH")"
OFF_ID="trk_TSTOFF000001"
OFF_PATH="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["path"])' "$TMP/fixture-offline.json")"
py_assert "фикстуры: 20 FLAC + 5 Opus (25 файлов) и каталог-подмножество 25 треков" \
  - "$META" "$LIB_A" <<'PY'
import json, sys
from pathlib import Path
meta = json.load(open(sys.argv[1], encoding="utf-8"))
lib = Path(sys.argv[2])
files = [p for p in lib.rglob("*") if p.is_file()]
assert len(meta["tracks"]) == 25, len(meta["tracks"])
assert len(files) == 25, len(files)
assert sum(1 for t in meta["tracks"] if t["format"] == "flac") == 20
assert sum(1 for t in meta["tracks"] if t["format"] == "opus") == 5
for t in meta["tracks"]:
    assert (lib / t["path"]).is_file(), t["path"]
PY
ok "ponify-syncd 0.3.1 собран в tmp ($SYNCD)"

# --------------------------------------------------------------------------------------------
log "L3 E2E: импорт каталога (25), токены 0600 и запуск сервера"
CUR_STEP="server"
"$SYNCD" import-catalog "$TMP/catalog-subset.jsonl" --db "$DB" >"$ART/import-catalog-1.json" 2>>"$ART/server-cli.log" || fail "import-catalog"
"$SYNCD" import-catalog "$TMP/catalog-subset.jsonl" --db "$DB" >"$ART/import-catalog-2.json" 2>>"$ART/server-cli.log" || fail "import-catalog повтор"
py_assert "import-catalog идемпотентен: accepted=25, duplicates=0; повтор accepted=0, duplicates=25" \
  - "$ART/import-catalog-1.json" "$ART/import-catalog-2.json" <<'PY'
import json, sys
a = json.load(open(sys.argv[1], encoding="utf-8"))
b = json.load(open(sys.argv[2], encoding="utf-8"))
assert a.get("accepted") == 25 and a.get("duplicates") == 0, a
assert b.get("accepted") == 0 and b.get("duplicates") == 25, b
PY
for pair in "linux-a:$TOK_A" "android-b:$TOK_B" "linux-c:$TOK_C"; do
  dev="${pair%%:*}"; tok="${pair##*:}"
  "$SYNCD" token add "$dev" --db "$DB" >"$tok" 2>>"$ART/server-cli.log" || fail "token add $dev"
  chmod 600 "$tok"
done
printf 'invalid-not-a-real-token-value\n' >"$TOK_BAD"; chmod 600 "$TOK_BAD"
py_assert "токен-файлы созданы с режимом 0600" - "$TOK_A" "$TOK_B" "$TOK_C" <<'PY'
import os, sys
for p in sys.argv[1:]:
    st = os.stat(p)
    assert (st.st_mode & 0o777) == 0o600, (p, oct(st.st_mode & 0o777))
    assert st.st_size > 10
PY
PORT="$(free_port)"
BASE="http://127.0.0.1:$PORT"
start_main_server
SNAP0="$ART/snapshot-initial.json"
snapshot_to_file "$BASE" "$TOK_A" "$SNAP0"
py_assert "сервер 0.3.1: snapshot 25 треков каталога, path/format/sha256 ещё null" - "$SNAP0" "$ART/healthz.json" <<'PY'
import json, sys, urllib.request
snap = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(snap["tracks"]) == 25 and snap["seq"] >= 25
assert all(t["path"] is None and t["sha256"] is None and not t.get("deleted") for t in snap["tracks"])
PY
curl -fsS "$BASE/healthz" -o "$ART/healthz.json"
py_assert "GET /healthz: protocol=2, features содержит album_completion/artwork/lyrics/synced_lyrics, version 0.3.1" - "$ART/healthz.json" <<'PY'
import json, sys
h = json.load(open(sys.argv[1], encoding="utf-8"))
assert h["status"] == "ok" and h["version"] == "0.3.1" and h["protocol"] == 2
for feature in ("album_completion", "artwork", "lyrics", "synced_lyrics"):
    assert feature in h.get("features", []), h.get("features")
PY
ok "ponify-syncd 0.3.1 на 127.0.0.1:$PORT, tmp-БД, 3 токена 0600"

# --------------------------------------------------------------------------------------------
log "L3 E2E: клиент A (linux-a) — первый синк snapshot?include_deleted=1 + replay + скан 25 файлов"
CUR_STEP="client-A-first"
CFG_A="$TMP/config-a/config.json"; XDG_A="$TMP/xdg-a"
make_config "$CFG_A" "$BASE" "linux-a" "$LIB_A" "$TOK_A"
LOG_A1="$ART/cli-A-sync1.log"
run_cli 0 "$XDG_A" "linux-a" "$LOG_A1" --config "$CFG_A"
cp "$XDG_A/state/ponify/app.log" "$ART/app-A-sync1.log" 2>/dev/null || true
DB_A="$XDG_A/data/ponify/ponify/ponify.sqlite"
py_assert "A: первый синк прошёл (exit 0), exact replay 25 ops, no secrets in logs" \
  - "$LOG_A1" "$DB_A" "$TOK_A" <<'PY'
import re, sqlite3, sys
log = open(sys.argv[1], encoding="utf-8").read()
token = open(sys.argv[3], encoding="utf-8").read().strip()
assert "first_sync" in log and "clocks=replayed" in log and "replay_ops=25" in log, log[:2000]
assert "token=len=" in log and token not in log
assert not re.search(r"Bearer\s+\S+", log, re.I)
db = sqlite3.connect(sys.argv[2])
tracks = db.execute("select count(*) from tracks").fetchone()[0]
local = db.execute("select count(*) from local_tracks where state='present'").fetchone()[0]
pending = db.execute("select count(*) from outbox_ops where state='pending'").fetchone()[0]
clocks = db.execute("select count(*) from field_clocks").fetchone()[0]
exact = db.execute("select count(*) from field_clocks where op_id != ''").fetchone()[0]
ver = db.execute("select value from sync_state where key='schema_version'").fetchone()[0]
cursor = int(db.execute("select value from sync_state where key='cursor'").fetchone()[0])
assert ver == "3" and tracks == 25 and local == 25 and pending == 0, (ver, tracks, local, pending)
assert clocks >= 100 and exact >= 100, (clocks, exact)
assert cursor >= 25, cursor
journal = db.execute("pragma journal_mode").fetchone()[0].lower()
assert journal == "wal", journal
PY
SNAP1="$ART/snapshot-after-A.json"
snapshot_to_file "$BASE" "$TOK_A" "$SNAP1"
py_assert "A: push 25 update ops (path/format/size/sha256/duration) применён сервером" \
  - "$SNAP1" "$META" <<'PY'
import json, sys
snap = json.load(open(sys.argv[1], encoding="utf-8"))
meta = {t["track_id"]: t for t in json.load(open(sys.argv[2], encoding="utf-8"))["tracks"]}
assert len(snap["tracks"]) == 25
by_id = {t["id"]: t for t in snap["tracks"]}
for tid, m in meta.items():
    tr = by_id[tid]
    assert tr["path"] == m["path"], (tid, tr["path"], m["path"])
    assert tr["format"] == m["format"], (tid, tr["format"])
    assert tr["size_bytes"] == m["size_bytes"], (tid, tr["size_bytes"])
    assert tr["sha256"] == m["sha256"], (tid, tr["sha256"])
    assert tr["duration_ms"] is not None and tr["duration_ms"] > 0
PY
py_assert "A: M3U liked_newest/liked_oldest=25, top_2026=5, абсолютные пути, wanted=0" \
  - "$LIB_A" "$XDG_A/data/ponify/ponify/playlists/wanted.json" <<'PY'
import json, sys
from pathlib import Path
lib = Path(sys.argv[1])
pdir = lib / ".ponify/playlists"
def entries(name):
    raw = (pdir / name).read_bytes()
    assert not raw.startswith(b"\xef\xbb\xbf") and b"\r" not in raw
    lines = raw.decode("utf-8").splitlines()
    assert lines[0] == "#EXTM3U"
    paths = []
    for i, line in enumerate(lines[1:], 1):
        if line.startswith("#EXTINF:"):
            assert "," in line
        elif line:
            p = Path(line)
            assert p.is_absolute() and p.is_file(), line
            paths.append(line)
    return paths
newest = entries("liked_newest.m3u8")
oldest = entries("liked_oldest.m3u8")
top = entries("top_2026.m3u8")
assert len(newest) == 25 and len(oldest) == 25 and len(top) == 5, (len(newest), len(oldest), len(top))
assert newest[0] != newest[-1] or len(set(newest)) == 1
wanted = json.load(open(sys.argv[2], encoding="utf-8"))
assert wanted["version"] == 1 and wanted["count"] == 0 and wanted["tracks"] == []
PY
ok "клиент A: 25 локальных файлов, exact per-field clocks, M3U (25/25/5), wanted=0"

# --------------------------------------------------------------------------------------------
log "L3 E2E: клиент B (android-b) — пустая библиотека, wanted=25, mock-fetcher, M3U"
CUR_STEP="client-B-first"
CFG_B="$TMP/config-b/config.json"; XDG_B="$TMP/xdg-b"
make_config "$CFG_B" "$BASE" "android-b" "$LIB_B" "$TOK_B"
LOG_B1="$ART/cli-B-sync1.log"
run_cli 0 "$XDG_B" "android-b" "$LOG_B1" --config "$CFG_B"
DB_B="$XDG_B/data/ponify/ponify/ponify.sqlite"
py_assert "B: первый синк snapshot?include_deleted=1, replay 25, wanted=25, M3U пустые, secrets redacted" \
  - "$LOG_B1" "$DB_B" "$LIB_B" "$XDG_B/data/ponify/ponify/playlists/wanted.json" "$TOK_B" <<'PY'
import json, re, sqlite3, sys
from pathlib import Path
log = open(sys.argv[1], encoding="utf-8").read()
token = open(sys.argv[5], encoding="utf-8").read().strip()
assert "first_sync" in log and "clocks=replayed" in log and "replay_ops=50" in log, log[:2000]
assert "wanted=25" in log and token not in log
db = sqlite3.connect(sys.argv[2])
assert db.execute("select count(*) from tracks").fetchone()[0] == 25
assert db.execute("select count(*) from wanted").fetchone()[0] == 25
assert db.execute("select count(*) from local_tracks").fetchone()[0] == 0
states = {r[0] for r in db.execute("select distinct state from wanted")}
assert states <= {"pending", "needs_manual"}, states
lib = Path(sys.argv[3])
for name in ("liked_newest.m3u8", "liked_oldest.m3u8", "top_2026.m3u8"):
    text = (lib / ".ponify/playlists" / name).read_text(encoding="utf-8")
    assert text == "#EXTM3U\n", (name, text)
wanted = json.load(open(sys.argv[4], encoding="utf-8"))
assert wanted["count"] == 25 and len(wanted["tracks"]) == 25
assert all(t["reason"] == "missing_file" for t in wanted["tracks"])
PY

# Mock fetcher: copies X (first fixture) into B library, logs args without secrets.
"$PY" - "$TMP/bin/mock-fetcher" "$TMP/library-A" "$LIB_B" "$TMP/fetcher-args.log" "$X_ID" "$X_PATH" <<'PY'
import os, shlex, sys
from pathlib import Path
script, src_lib, dst_lib, arglog, xid, xpath = sys.argv[1:7]
parent = str(Path(xpath).parent)
content = "#!/usr/bin/env bash\n" \
    "set -euo pipefail\n" \
    f"printf '%s\\n' \"$*\" >> {shlex.quote(arglog)}\n" \
    "LIB=\"\"\nONLY=\"\"\n" \
    "while [ $# -gt 0 ]; do\n" \
    "  case \"$1\" in\n" \
    "    --library) LIB=\"$2\"; shift 2 ;;\n" \
    "    --only) ONLY=\"$2\"; shift 2 ;;\n" \
    "    *) shift ;;\n" \
    "  esac\n" \
    "done\n" \
    "if [ -z \"$LIB\" ]; then echo 'no --library' >&2; exit 2; fi\n" \
    f"if [ -n \"$ONLY\" ] && [ \"$ONLY\" != {shlex.quote(xid)} ]; then echo unexpected --only >&2; exit 2; fi\n" \
    f"mkdir -p \"$LIB\"/{shlex.quote(parent)}\n" \
    f"cp {shlex.quote(str(Path(src_lib) / xpath))} \"$LIB\"/{shlex.quote(xpath)}\n" \
    f"echo 'mock-fetcher: fetched {xid}'\n"
p = Path(script)
p.write_text(content, encoding="utf-8")
os.chmod(p, 0o755)
PY
LOG_B2="$ART/cli-B-sync2-fetch.log"
OPS_BEFORE_FETCH="$("$PY" - "$DB" <<'PY'
import sqlite3, sys
print(sqlite3.connect(sys.argv[1]).execute("select count(*) from ops").fetchone()[0])
PY
)"
run_cli 0 "$XDG_B" "android-b" "$LOG_B2" --config "$CFG_B" --run-fetcher --fetcher "$TMP/bin/mock-fetcher" --only "$X_ID"
cp "$TMP/fetcher-args.log" "$ART/fetcher-args.log"
py_assert "B: mock-fetcher доставил X, скан подхватил, M3U liked=1, wanted=24, сервер без лишних ops" \
  - "$LOG_B2" "$DB_B" "$LIB_B" "$XDG_B/data/ponify/ponify/playlists/wanted.json" "$OPS_BEFORE_FETCH" "$DB" "$TOK_B" <<'PY'
import json, sqlite3, sys
from pathlib import Path
log = open(sys.argv[1], encoding="utf-8").read()
token = open(sys.argv[7], encoding="utf-8").read().strip()
assert "fetcher_exit code=0" in log and "scan_after_fetch" in log, log[-3000:]
assert token not in log
db = sqlite3.connect(sys.argv[2])
assert db.execute("select count(*) from local_tracks where state='present'").fetchone()[0] == 1
assert db.execute("select count(*) from wanted").fetchone()[0] == 24
lib = Path(sys.argv[3])
newest = [l for l in (lib / ".ponify/playlists/liked_newest.m3u8").read_text(encoding="utf-8").splitlines()[1:] if l and not l.startswith("#")]
assert len(newest) == 1, newest
assert json.load(open(sys.argv[4], encoding="utf-8"))["count"] == 24
ops_before = int(sys.argv[5])
ops_after = sqlite3.connect(sys.argv[6]).execute("select count(*) from ops").fetchone()[0]
assert ops_after == ops_before, (ops_before, ops_after)
PY
# Put Z into B library too (simulating an already downloaded file before remote delete).
mkdir -p "$LIB_B/$(dirname "$Z_PATH")"
cp "$LIB_A/$Z_PATH" "$LIB_B/$Z_PATH"
LOG_B3="$ART/cli-B-sync3.log"
run_cli 0 "$XDG_B" "android-b" "$LOG_B3" --config "$CFG_B"
py_assert "B: локально 2 файла (X,Z), M3U liked=2, wanted=23" - "$DB_B" "$LIB_B" <<'PY'
import sqlite3, sys
from pathlib import Path
db = sqlite3.connect(sys.argv[1])
assert db.execute("select count(*) from local_tracks where state='present'").fetchone()[0] == 2
assert db.execute("select count(*) from wanted").fetchone()[0] == 23
lib = Path(sys.argv[2])
paths = [l for l in (lib / ".ponify/playlists/liked_newest.m3u8").read_text(encoding="utf-8").splitlines()[1:] if l and not l.startswith("#")]
assert len(paths) == 2, paths
PY
ok "клиент B: wanted/M3U + mock-fetcher (X появился, M3U обновился), локально 2 файла"

# --------------------------------------------------------------------------------------------
log "L3 E2E: удаление Z на A (grace 2 скана) -> tombstone -> trash на B, свежий клиент C не воскрешает"
CUR_STEP="tombstone"
rm -f "$LIB_A/$Z_PATH"
LOG_A2="$ART/cli-A-sync2-missing.log"
run_cli 0 "$XDG_A" "linux-a" "$LOG_A2" --config "$CFG_A"
py_assert "A: 1-й скан после удаления файла — state=missing, delete op ещё не создан" - "$DB_A" "$DB" "$Z_ID" <<'PY'
import sqlite3, sys
db_a = sqlite3.connect(sys.argv[1]); db_srv = sqlite3.connect(sys.argv[2]); zid = sys.argv[3]
row = db_a.execute("select state, missing_scans from local_tracks where track_id=?", (zid,)).fetchone()
assert row is not None and row[0] == "missing" and row[1] == 1, row
assert db_a.execute("select count(*) from outbox_ops where state='pending'").fetchone()[0] == 0
assert db_srv.execute("select count(*) from ops where track_id=? and payload like '%\"deleted\":true%'", (zid,)).fetchone()[0] == 0
PY
LOG_A3="$ART/cli-A-sync3-delete.log"
run_cli 0 "$XDG_A" "linux-a" "$LOG_A3" --config "$CFG_A"
SNAP2="$ART/snapshot-after-delete.json"
snapshot_to_file "$BASE" "$TOK_A" "$SNAP2"
py_assert "A: 2-й скан — delete op отправлен, на сервере tombstone Z (deleted=true, deleted_at)" \
  - "$LOG_A3" "$DB_A" "$SNAP2" "$Z_ID" <<'PY'
import json, sqlite3, sys
log = open(sys.argv[1], encoding="utf-8").read()
assert "deletes=1" in log and "push_done accepted=1" in log, log[-2500:]
db_a = sqlite3.connect(sys.argv[2])
assert db_a.execute("select count(*) from local_tracks where track_id=?", (sys.argv[4],)).fetchone()[0] == 0
snap = json.load(open(sys.argv[3], encoding="utf-8"))
z = next(t for t in snap["tracks"] if t["id"] == sys.argv[4])
assert z["deleted"] is True and z["deleted_at"], z
PY
LOG_B4="$ART/cli-B-sync4-trash.log"
run_cli 0 "$XDG_B" "android-b" "$LOG_B4" --config "$CFG_B"
DB_B_TRASH="$XDG_B/data/ponify/ponify/trash/$Z_ID/$Z_BASENAME"
py_assert "B: tombstone -> файл Z перемещён в trash вне библиотеки, trash_index +30д, M3U/wanted обновлены" \
  - "$LOG_B4" "$DB_B" "$LIB_B" "$DB_B_TRASH" "$Z_ID" "$Z_PATH" <<'PY'
import json, sqlite3, sys
from datetime import datetime, timedelta, timezone
from pathlib import Path
log = open(sys.argv[1], encoding="utf-8").read()
db = sqlite3.connect(sys.argv[2]); lib = Path(sys.argv[3]); trash = Path(sys.argv[4]); zid, zpath = sys.argv[5], sys.argv[6]
assert "file_trashed" in log, log[-2500:]
assert not (lib / zpath).exists() and trash.is_file(), (zpath, trash)
assert not str(trash).startswith(str(lib))
assert db.execute("select count(*) from local_tracks where track_id=?", (zid,)).fetchone()[0] == 0
row = db.execute("select state, trash_path, trashed_at, expires_at from trash_index where track_id=?", (zid,)).fetchone()
assert row is not None and row[0] == "trashed" and row[1] == str(trash), row
parse = lambda s: datetime.strptime(s, "%Y-%m-%dT%H:%M:%S.%fZ").replace(tzinfo=timezone.utc)
delta = parse(row[3]) - parse(row[2])
assert abs(delta.total_seconds() - 30*24*3600) < 2, delta
z = db.execute("select deleted from tracks where track_id=?", (zid,)).fetchone()
assert z is not None and z[0] == 1, z
wanted = json.load(open(str(Path(sys.argv[2]).parent / "playlists/wanted.json"), encoding="utf-8"))
assert all(t["id"] != zid for t in wanted["tracks"]), "tombstone must not be wanted"
paths = [l for l in (lib / ".ponify/playlists/liked_newest.m3u8").read_text(encoding="utf-8").splitlines()[1:] if l and not l.startswith("#")]
assert len(paths) == 1, paths
PY
OPS_AFTER_DEL="$("$PY" - "$DB" <<'PY'
import sqlite3, sys
print(sqlite3.connect(sys.argv[1]).execute("select count(*) from ops").fetchone()[0])
PY
)"
LOG_B5="$ART/cli-B-sync5-rescan-tombstone.log"
run_cli 0 "$XDG_B" "android-b" "$LOG_B5" --config "$CFG_B"
py_assert "B: повторный скан не воскрешает tombstone и не создаёт новых ops; файл остаётся в trash" \
  - "$DB" "$OPS_AFTER_DEL" "$DB_B_TRASH" "$DB_B" "$Z_ID" <<'PY'
import sqlite3, sys
from pathlib import Path
db_srv = sqlite3.connect(sys.argv[1])
assert db_srv.execute("select count(*) from ops").fetchone()[0] == int(sys.argv[2])
assert Path(sys.argv[3]).is_file()
db_b = sqlite3.connect(sys.argv[4])
assert db_b.execute("select count(*) from outbox_ops where state='pending'").fetchone()[0] == 0
assert db_b.execute("select deleted from tracks where track_id=?", (sys.argv[5],)).fetchone()[0] == 1
PY

# Fresh client C: has the tombstoned file on disk and an empty DB.
mkdir -p "$LIB_C/$(dirname "$Z_PATH")"
# LIB_A Z file was deleted on A; copy from B's trash (keeps B's trash intact).
"$PY" - "$DB_B_TRASH" "$LIB_C/$Z_PATH" <<'PY'
import shutil, sys
shutil.copyfile(sys.argv[1], sys.argv[2])
PY
CFG_C="$TMP/config-c/config.json"; XDG_C="$TMP/xdg-c"
make_config "$CFG_C" "$BASE" "linux-c" "$LIB_C" "$TOK_C"
LOG_C1="$ART/cli-C-sync1.log"
run_cli 0 "$XDG_C" "linux-c" "$LOG_C1" --config "$CFG_C"
DB_C="$XDG_C/data/ponify/ponify/ponify.sqlite"
C_TRASH="$XDG_C/data/ponify/ponify/trash/$Z_ID/$Z_BASENAME"
py_assert "C: свежий клиент после snapshot?include_deleted=1 не воскрешает tombstone — файл в trash, ops не выросли" \
  - "$LOG_C1" "$DB_C" "$LIB_C" "$C_TRASH" "$DB" "$OPS_AFTER_DEL" "$Z_ID" "$Z_PATH" <<'PY'
import sqlite3, sys
from pathlib import Path
log = open(sys.argv[1], encoding="utf-8").read()
db = sqlite3.connect(sys.argv[2]); lib = Path(sys.argv[3]); trash = Path(sys.argv[4])
zid, zpath = sys.argv[7], sys.argv[8]
assert "first_sync" in log and "tombstones=1" in log, log[:2000]
assert "tombstone_protect" in log, log[-2000:]
assert trash.is_file() and not (lib / zpath).exists()
assert db.execute("select count(*) from local_tracks").fetchone()[0] == 0
assert db.execute("select deleted from tracks where track_id=?", (zid,)).fetchone()[0] == 1
assert db.execute("select count(*) from outbox_ops where state='pending'").fetchone()[0] == 0
assert sqlite3.connect(sys.argv[5]).execute("select count(*) from ops").fetchone()[0] == int(sys.argv[6])
PY
ok "tombstone: A delete -> B trash (30д), B rescan и свежий C не воскрешают трек"

# --------------------------------------------------------------------------------------------
log "L3 E2E: restore Z (B) — возврат файла из trash, M3U и сервер активны; C подхватывает restore"
CUR_STEP="restore"
OPS_BEFORE_RESTORE="$("$PY" - "$DB" <<'PY'
import sqlite3, sys
print(sqlite3.connect(sys.argv[1]).execute("select count(*) from ops").fetchone()[0])
PY
)"
LOG_B6="$ART/cli-B-restore.log"
run_cli 0 "$XDG_B" "android-b" "$LOG_B6" --config "$CFG_B" --restore "$Z_ID"
SNAP3="$ART/snapshot-after-restore.json"
snapshot_to_file "$BASE" "$TOK_A" "$SNAP3"
py_assert "B restore: op restore на сервере, файл возвращён из trash, local_tracks и M3U снова включают Z" \
  - "$LOG_B6" "$DB_B" "$LIB_B" "$DB_B_TRASH" "$SNAP3" "$Z_ID" "$Z_PATH" "$DB" "$OPS_BEFORE_RESTORE" <<'PY'
import json, sqlite3, sys
from pathlib import Path
log = open(sys.argv[1], encoding="utf-8").read()
db = sqlite3.connect(sys.argv[2]); lib = Path(sys.argv[3]); trash = Path(sys.argv[4]); zid, zpath = sys.argv[6], sys.argv[7]
assert "mutation_queued action=restore" in log and "file_restored_from_trash" in log, log[-3000:]
assert (lib / zpath).is_file() and not trash.exists()
row = db.execute("select state, restored_at from trash_index where track_id=?", (zid,)).fetchone()
assert row is not None and row[0] == "restored" and row[1], row
assert db.execute("select count(*) from local_tracks where track_id=? and state='present'", (zid,)).fetchone()[0] == 1
snap = json.load(open(sys.argv[5], encoding="utf-8"))
z = next(t for t in snap["tracks"] if t["id"] == zid)
assert z["deleted"] is False and z["deleted_at"] is None, z
paths = [l for l in (lib / ".ponify/playlists/liked_newest.m3u8").read_text(encoding="utf-8").splitlines()[1:] if l and not l.startswith("#")]
assert len(paths) == 2, paths
ops_before = int(sys.argv[9])
ops_after = sqlite3.connect(sys.argv[8]).execute("select count(*) from ops").fetchone()[0]
assert ops_after == ops_before + 1, (ops_before, ops_after)
PY
LOG_C2="$ART/cli-C-restore-sync.log"
run_cli 0 "$XDG_C" "linux-c" "$LOG_C2" --config "$CFG_C"
py_assert "C: подтянул restore, файл Z возвращён из C trash в библиотеку, M3U обновился" \
  - "$DB_C" "$LIB_C" "$C_TRASH" "$Z_ID" "$Z_PATH" <<'PY'
import sqlite3, sys
from pathlib import Path
db = sqlite3.connect(sys.argv[1]); lib = Path(sys.argv[2]); C_trash = Path(sys.argv[3]); zid, zpath = sys.argv[4], sys.argv[5]
assert (lib / zpath).is_file() and not C_trash.exists()
assert db.execute("select deleted from tracks where track_id=?", (zid,)).fetchone()[0] == 0
assert db.execute("select count(*) from local_tracks where track_id=? and state='present'", (zid,)).fetchone()[0] == 1
paths = [l for l in (lib / ".ponify/playlists/liked_newest.m3u8").read_text(encoding="utf-8").splitlines()[1:] if l and not l.startswith("#")]
assert len(paths) == 1, paths
PY
ok "restore: Z возвращён из trash на B (и из C trash после pull restore), M3U/сервер активны"

# --------------------------------------------------------------------------------------------
log "L3 E2E: 401 не ретраится (exit 1), токен не логируется"
CUR_STEP="auth-401"
LOG_BAD="$ART/cli-B-bad-token.log"
XDG_BAD="$TMP/xdg-bad"
run_cli 1 "$XDG_BAD" "android-b" "$LOG_BAD" --config "$CFG_B" --token-file "$TOK_BAD"
py_assert "401 unauthorized: первый синк завершён exit 1, единственный 401 без ретраев, токен не в логе" \
  - "$LOG_BAD" "$TOK_BAD" "$DB" <<'PY'
import sqlite3, sys
log = open(sys.argv[1], encoding="utf-8").read()
bad = open(sys.argv[2], encoding="utf-8").read().strip()
assert "401" in log and "first_sync_failed" in log, log[-2000:]
assert bad not in log and "invalid-not-a-real-token-value" not in log
assert log.count("first_sync_failed") == 1
assert "retry attempt" not in log, log[-1500:]
PY
ok "401 unauthorized: exit 1, без ретраев и утечек токена"

# --------------------------------------------------------------------------------------------
log "L3 E2E: 429 Retry-After на сервере с малыми лимитами"
CUR_STEP="rate-limit"
stop_pid "$MAIN_PID"; MAIN_PID=""
"$SYNCD" backup "$TMP/rate.db" --db "$DB" >/dev/null 2>>"$ART/server-cli.log" || fail "backup БД для rate-limit сервера"
"$SYNCD" token add rl-device --db "$TMP/rate.db" >"$TOK_RL" 2>>"$ART/server-cli.log" || fail "token add rl-device"
chmod 600 "$TOK_RL"
RATE_PORT="$(free_port)"
RATE_BASE="http://127.0.0.1:$RATE_PORT"
"$SYNCD" serve --addr "127.0.0.1:$RATE_PORT" --db "$TMP/rate.db" \
  --rate-limit-unauth-per-min 60 --rate-limit-unauth-burst 4 \
  --rate-limit-device-per-min 60 --rate-limit-device-burst 2 >>"$ART/rate-server.log" 2>&1 &
RATE_PID=$!
wait_http "$RATE_BASE/healthz" || fail "rate-limit сервер не поднялся"
CFG_RL="$TMP/config-rl/config.json"; XDG_RL="$TMP/xdg-rl"; LIB_RL="$TMP/library-rl"
mkdir -p "$LIB_RL"
make_config "$CFG_RL" "$RATE_BASE" "rl-device" "$LIB_RL" "$TOK_RL"
LOG_RL="$ART/cli-RL-429.log"
RL_START_MS="$(date +%s%3N)"
run_cli 0 "$XDG_RL" "rl-device" "$LOG_RL" --config "$CFG_RL"
RL_ELAPSED_MS=$(( $(date +%s%3N) - RL_START_MS ))
py_assert "429: клиент уважает Retry-After (>=1s), повторяет и успешно завершает синк" \
  - "$LOG_RL" "$XDG_RL/data/ponify/ponify/ponify.sqlite" "$RL_ELAPSED_MS" <<'PY'
import re, sqlite3, sys
log = open(sys.argv[1], encoding="utf-8").read()
elapsed = int(sys.argv[3])
assert re.search(r"retry attempt=1 retry_after_s=1", log), log[-4000:]
assert "sync_done" in log, log[-2000:]
assert elapsed >= 1000, elapsed
db = sqlite3.connect(sys.argv[2])
assert db.execute("select count(*) from tracks").fetchone()[0] == 25
PY
stop_pid "$RATE_PID"; RATE_PID=""
py_assert "429: сервер логировал rate_limited/429 (rate-server.log)" - "$ART/rate-server.log" <<'PY'
import json, sys
hits = []
for line in open(sys.argv[1], encoding="utf-8"):
    line = line.strip()
    if not line.startswith("{"):
        continue
    try:
        obj = json.loads(line)
    except Exception:
        continue
    if obj.get("status") == 429 or obj.get("msg") in ("rate_limited", "http_request") and obj.get("status") == 429:
        hits.append(obj)
assert hits, "в server log нет 429"
PY
ok "429 Retry-After: синк успешен за ${RL_ELAPSED_MS}ms, rate limit соблюдён"

# --------------------------------------------------------------------------------------------
log "L3 E2E: офлайн-outbox (код 3) и доставка после поднятия сервера"
CUR_STEP="offline"
start_main_server
# ensure A library does not have Z path removed? copy offline fixture into A.
mkdir -p "$LIB_A/$(dirname "$OFF_PATH")"
cp "$TMP/fixtures/offline-add.flac" "$LIB_A/$OFF_PATH"
stop_pid "$MAIN_PID"; MAIN_PID=""
LOG_OFF="$ART/cli-A-offline.log"
run_cli 3 "$XDG_A" "linux-a" "$LOG_OFF" --config "$CFG_A"
py_assert "офлайн: сервер недоступен -> exit 3, локальный add в outbox, scan выполнен" \
  - "$LOG_OFF" "$DB_A" "$OFF_ID" "$OFF_PATH" <<'PY'
import sqlite3, sys
log = open(sys.argv[1], encoding="utf-8").read()
assert "offline" in log and "sync_offline" in log, log[-2000:]
db = sqlite3.connect(sys.argv[2])
pending = db.execute("select count(*) from outbox_ops where state='pending'").fetchone()[0]
assert pending >= 1, pending
row = db.execute("select count(*) from local_tracks where track_id=? and state='present'", (sys.argv[3],)).fetchone()[0]
assert row == 1, row
PY
start_main_server
LOG_ON="$ART/cli-A-online-after-offline.log"
run_cli 0 "$XDG_A" "linux-a" "$LOG_ON" --config "$CFG_A"
SNAP4="$ART/snapshot-final.json"
snapshot_to_file "$BASE" "$TOK_A" "$SNAP4"
py_assert "офлайн-outbox доставлен: add принят сервером, outbox пуст, трек OFF в snapshot" \
  - "$LOG_ON" "$DB_A" "$SNAP4" "$OFF_ID" "$OFF_PATH" "$TMP/fixture-offline.json" <<'PY'
import json, sqlite3, sys
log = open(sys.argv[1], encoding="utf-8").read()
assert "push_done accepted=1" in log and "sync_done" in log, log[-2500:]
db = sqlite3.connect(sys.argv[2])
assert db.execute("select count(*) from outbox_ops where state='pending'").fetchone()[0] == 0
snap = json.load(open(sys.argv[3], encoding="utf-8"))
off = next(t for t in snap["tracks"] if t["id"] == sys.argv[4])
meta = json.load(open(sys.argv[6], encoding="utf-8"))
assert off["deleted"] is False and off["path"] == sys.argv[5] and off["sha256"] == meta["sha256"], off
assert len(snap["tracks"]) == 26, len(snap["tracks"])
PY
ok "offline outbox: exit 3 -> накопление -> доставка после рестарта сервера"

# --------------------------------------------------------------------------------------------
log "L3 E2E: статические проверки systemd-юнитов/примера конфига и запуск CLI без java в PATH"
CUR_STEP="packaging"
py_assert "systemd units и config.example.json соответствуют контракту L3" \
  - "$APP_LINUX/packaging/systemd/ponify-sync.service" "$APP_LINUX/packaging/systemd/ponify-sync.timer" "$APP_LINUX/packaging/config.example.json" <<'PY'
import json, sys
from pathlib import Path
svc = Path(sys.argv[1]).read_text(encoding="utf-8")
timer = Path(sys.argv[2]).read_text(encoding="utf-8")
cfg = json.loads(Path(sys.argv[3]).read_text(encoding="utf-8"))
assert "Type=oneshot" in svc and "Restart=no" in svc
assert "ExecStart=/usr/bin/ponify-linux --ponify-sync --config" in svc, svc
assert "OnCalendar=*:0/5" in timer and "Persistent=true" in timer, timer
assert "WantedBy=timers.target" in timer
assert cfg["server_url"].startswith("https://") and cfg["device_id"]
assert "token_file" in cfg and "token" not in cfg, "no inline token secret allowed"
PY
# CLI dry-run with PATH that has no java binary (launcher uses bundled runtime).
NOJAVA_LOG="$ART/cli-no-java-dry-run.log"
set +e
env -i PATH=/nonexistent HOME="$TMP/home-nojava" \
  XDG_DATA_HOME="$TMP/xdg-nojava/data" XDG_CONFIG_HOME="$TMP/xdg-nojava/config" XDG_STATE_HOME="$TMP/xdg-nojava/state" \
  "$CLI" --ponify-sync --config "$CFG_A" --dry-run >"$NOJAVA_LOG" 2>&1
NOJAVA_RC=$?
set -e
[ "$NOJAVA_RC" -eq 0 ] || { tail -50 "$NOJAVA_LOG" >&2; fail "CLI без java в PATH вернул $NOJAVA_RC"; }
py_assert "CLI из app-image запускается с PATH=/nonexistent (без java) и делает dry-run" - "$NOJAVA_LOG" <<'PY'
import sys
log = open(sys.argv[1], encoding="utf-8").read()
assert "dry_run" in log and "[Ponify]" in log, log[:2000]
assert "files=25" in log, log[-2000:]
PY
ok "systemd units/static checks и CLI без java в PATH"

# --------------------------------------------------------------------------------------------
log "L3 E2E: проверка секретов и отчёт"
CUR_STEP="security"
# Copy additional app logs for inspection (redacted).
cp "$XDG_B/state/ponify/app.log" "$ART/app-B.log" 2>/dev/null || true
cp "$XDG_A/state/ponify/app.log" "$ART/app-A-final.log" 2>/dev/null || true
"$PY" - "$ART" "$TMP/tokens" <<'PY'
import json, os, re, sys
from pathlib import Path
art = Path(sys.argv[1]).resolve()
tok_dir = Path(sys.argv[2]).resolve()
tokens = []
mode_ok = True
for path in sorted(tok_dir.glob("*.token")):
    value = path.read_text(encoding="utf-8").strip()
    if value:
        tokens.append(value)
    if (path.stat().st_mode & 0o777) != 0o600:
        mode_ok = False
forbidden = [
    ("authorization", re.compile(rb"authorization", re.I)),
    ("bearer-header", re.compile(rb"bearer\s+[A-Za-z0-9._~+/=-]{8,}", re.I)),
    ("password", re.compile(rb"password\s*[:=]", re.I)),
    ("cookie", re.compile(rb"cookie\s*[:=]", re.I)),
    ("client_secret", re.compile(rb"client_secret", re.I)),
]
hits = []
token_files = []
files_scanned = 0
for path in sorted(art.rglob("*")):
    if not path.is_file():
        continue
    files_scanned += 1
    if path.suffix == ".token":
        token_files.append(str(path.relative_to(art)))
    data = path.read_bytes()
    for idx, token in enumerate(tokens):
        if token.encode() in data:
            hits.append({"file": str(path.relative_to(art)), "kind": f"token_value[{idx}]"})
    for name, pattern in forbidden:
        if pattern.search(data):
            hits.append({"file": str(path.relative_to(art)), "kind": name})
res = {
    "ok": not hits and mode_ok and not token_files,
    "files_scanned": files_scanned,
    "tokens_checked": len(tokens),
    "token_files_mode_600": mode_ok,
    "token_files_in_artifacts": token_files,
    "findings": hits[:50],
}
(art / "security-scan.json").write_text(json.dumps(res, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
if not res["ok"]:
    print(json.dumps(res, ensure_ascii=False, indent=2), file=sys.stderr)
    sys.exit(1)
PY
ok "секреты: токенов/заголовков авторизации в артефактах нет, token-файлы 0600"

CUR_STEP="report"
DURATION=$(( SECONDS - START_SECONDS ))
"$PY" - "$ART" "$DURATION" "$ROOT" "$CLI" <<'PY'
import json, sys
from pathlib import Path
art = Path(sys.argv[1])
duration = int(sys.argv[2])
root = sys.argv[3]
cli = sys.argv[4]
checks = []
for line in (art / "checks.tsv").read_text(encoding="utf-8").splitlines():
    parts = line.split("\t")
    if len(parts) >= 2:
        checks.append((parts[0], parts[1]))
pass_count = sum(1 for c in checks if c[0] == "PASS")
fail_count = sum(1 for c in checks if c[0] == "FAIL")
lines = [
    "# Отчёт L3 live E2E (Ponify Linux core + CLI)",
    "",
    f"- Дата: {art.name}",
    f"- Длительность: {duration}s",
    f"- Проверок: PASS={pass_count}, FAIL={fail_count}",
    f"- CLI: `{cli}`",
    "- Сервер: локальный `ponify-syncd 0.3.1` (127.0.0.1, tmp SQLite), герметично без внешней сети.",
    "- Сценарии: import-catalog 25 (идемпотентно), токены 0600; клиент A (25 файлов, snapshot?include_deleted=1,",
    "  replay 25 ops -> exact per-field clocks, push 25 update, M3U 25/25/5, wanted=0); клиент B (пустая библиотека,",
    "  wanted=25, mock-fetcher -> X, wanted=24, M3U liked=1; локально 2 файла); tombstone Z на A после grace 2 сканов ->",
    "  B trash (вне библиотеки, trash_index 30д), B rescan и свежий клиент C не воскрешают; restore Z (B из trash, C после pull);",
    "  401 без ретраев (exit 1); 429 Retry-After с малыми лимитами (in-process CLI), exit 0; офлайн exit 3 -> outbox -> доставка;",
    "  packaging unit static checks; CLI с PATH=/nonexistent без java (dry-run).",
    "- Безопасность: см. `security-scan.json`; токены только в tmp 0600, в артефактах отсутствуют.",
    "",
    "## Проверки",
    "",
]
for status, desc in checks:
    lines.append(f"- {status}: {desc}")
lines += [
    "",
    "## Артефакты",
    "",
    "- `cli-A-sync1.log`, `cli-B-sync1.log`, `cli-B-sync2-fetch.log`, `cli-B-sync4-trash.log`,",
    "  `cli-B-restore.log`, `cli-C-sync1.log`, `cli-RL-429.log`, `cli-A-offline.log`, `cli-A-online-after-offline.log`",
    "- `snapshot-initial.json`, `snapshot-after-A.json`, `snapshot-after-delete.json`, `snapshot-after-restore.json`, `snapshot-final.json`",
    "- `server.log`, `rate-server.log`, `healthz.json`, `fetcher-args.log`, `security-scan.json`, `checks.tsv`",
]
(art / "report.md").write_text("\n".join(lines) + "\n", encoding="utf-8")
print(f"PASS={pass_count} FAIL={fail_count}")
if fail_count:
    sys.exit(1)
PY
log "L3 E2E УСПЕХ за ${DURATION}s; артефакты: artifacts/linux-l3-e2e-$TS"
