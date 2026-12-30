#!/usr/bin/env bash
# Герметичный E2E-прогон Ponify: сервер ponify-syncd + эталонный Python-клиент + ponify-fetcher.
# Внешняя сеть не используется (только loopback), реальные ~/Music и ~/.config не трогаются.
# Артефакты: artifacts/e2e-<timestamp>-<pid>/ (report.md, server.log, клиентские логи, HTTP summary, checks).
# Секреты (bearer-токены) хранятся только в tmp-файлах 0600 и не печатаются.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PY="${PYTHON:-python3}"
CLIENT="$ROOT/scripts/e2e_client.py"
PROBE="$ROOT/scripts/e2e_probe.py"
FIXTURES="$ROOT/scripts/e2e_fixtures.py"
KEEP_TMP="${KEEP_TMP:-0}"

# Локальный loopback без прокси (герметичность).
unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY all_proxy NO_PROXY no_proxy || true
export PYTHONDONTWRITEBYTECODE=1
export PYTHONUTF8=1
umask 077

mkdir -p /tmp/opencode 2>/dev/null || true
TMP="$(mktemp -d /tmp/opencode/ponify-e2e.XXXXXX 2>/dev/null || mktemp -d)"
# Сборочный кэш Go — только в tmp (герметичность: не пишем в ~/.cache/go-build).
export GOCACHE="$TMP/gocache"
export GOTELEMETRY=off
TS="$(date +%Y%m%d-%H%M%S)"
ART="$ROOT/artifacts/e2e-$TS-$$"
mkdir -p "$ART"
CHECKS="$ART/checks.tsv"
: > "$CHECKS"
START_SECONDS=$SECONDS
PIDS=()
SERVER_PID=""
RATE_PID=""
MOCK_PID=""
CUR_STEP="init"

log()  { printf '==> %s\n' "$*"; }
fail() {
  local msg="$*"
  printf 'FAIL\t%s\t%s\n' "$CUR_STEP" "$msg" >> "$CHECKS" || true
  printf 'ОШИБКА: %s\n' "$msg" >&2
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

remove_pid() {
  local target="$1" p
  local -a kept=()
  for p in "${PIDS[@]:-}"; do
    [ -z "$p" ] && continue
    [ "$p" = "$target" ] || kept+=("$p")
  done
  PIDS=()
  if ((${#kept[@]})); then
    PIDS=("${kept[@]}")
  fi
}

on_signal() {
  local name="$1" rc="$2"
  set +e
  printf 'FAIL\t%s\tinterrupted by %s\n' "${CUR_STEP:-?}" "$name" >> "$CHECKS" 2>/dev/null || true
  printf 'ПРЕРВАНО: %s (код %s)\n' "$name" "$rc" >&2
  exit "$rc"
}

cleanup() {
  local rc=$?
  trap - EXIT
  trap '' INT TERM
  set +e
  for pid in "${PIDS[@]:-}"; do
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
    fi
  done
  sleep 0.2
  for pid in "${PIDS[@]:-}"; do
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      kill -KILL "$pid" 2>/dev/null || true
      wait "$pid" 2>/dev/null || true
    fi
  done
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
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

wait_http() {
  local url="$1" tries="${2:-150}"
  "$PY" - "$url" "$tries" <<'PY'
import sys, time, urllib.request
url = sys.argv[1]
tries = int(sys.argv[2])
last = None
for _ in range(tries):
    try:
        with urllib.request.urlopen(url, timeout=1.0) as resp:
            if resp.status == 200:
                sys.exit(0)
    except Exception as exc:  # noqa: BLE001
        last = type(exc).__name__
    time.sleep(0.05)
print(f"timeout {url}: {last}", file=sys.stderr)
sys.exit(1)
PY
}

stop_pid() {
  local pid="$1"
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    kill -TERM "$pid" 2>/dev/null || true
    local i
    for i in $(seq 1 100); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.05
    done
    if kill -0 "$pid" 2>/dev/null; then
      kill -KILL "$pid" 2>/dev/null || true
    fi
    wait "$pid" 2>/dev/null || true
  fi
  if [ -n "$pid" ]; then
    remove_pid "$pid"
  fi
}

start_main_server() {
  local attempt pid
  for attempt in 1 2 3; do
    if [ "$attempt" -gt 1 ]; then
      PORT="$(free_port)"
      BASE="http://127.0.0.1:$PORT"
    fi
    "$SYNCD" serve --addr "127.0.0.1:$PORT" --db "$DB" \
      --rate-limit-unauth-per-min 6000 --rate-limit-unauth-burst 500 \
      --rate-limit-device-per-min 6000 --rate-limit-device-burst 500 \
      >>"$ART/server.log" 2>&1 &
    pid=$!
    sleep 0.05
    if ! kill -0 "$pid" 2>/dev/null; then
      wait "$pid" 2>/dev/null || true
      log "порт $PORT занят или сервер завершился, повтор $attempt/3"
      continue
    fi
    if wait_http "$BASE/healthz" 100; then
      SERVER_PID="$pid"
      PIDS+=("$pid")
      return 0
    fi
    if kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
      sleep 0.1
      kill -KILL "$pid" 2>/dev/null || true
    fi
    wait "$pid" 2>/dev/null || true
    log "сервер не ответил на порту $PORT, повтор $attempt/3"
  done
  return 1
}

start_mock_http() {
  local attempt pid
  for attempt in 1 2 3; do
    if [ "$attempt" -gt 1 ]; then
      MOCK_PORT="$(free_port)"
    fi
    "$PY" -m http.server "$MOCK_PORT" --bind 127.0.0.1 --directory "$TMP/mock-http" \
      >>"$ART/mock-http.log" 2>&1 &
    pid=$!
    sleep 0.05
    if ! kill -0 "$pid" 2>/dev/null; then
      wait "$pid" 2>/dev/null || true
      log "порт mock HTTP $MOCK_PORT занят, повтор $attempt/3"
      continue
    fi
    if wait_http "http://127.0.0.1:$MOCK_PORT/downloaded-track.flac" 100; then
      MOCK_PID="$pid"
      PIDS+=("$pid")
      return 0
    fi
    if kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
      sleep 0.1
      kill -KILL "$pid" 2>/dev/null || true
    fi
    wait "$pid" 2>/dev/null || true
    log "mock HTTP не ответил на порту $MOCK_PORT, повтор $attempt/3"
  done
  return 1
}

start_rate_server() {
  local attempt pid
  for attempt in 1 2 3; do
    if [ "$attempt" -gt 1 ]; then
      RATE_PORT="$(free_port)"
      RATE_BASE="http://127.0.0.1:$RATE_PORT"
    fi
    "$SYNCD" serve --addr "127.0.0.1:$RATE_PORT" --db "$TMP/db-rate.db" \
      --rate-limit-unauth-per-min 30 --rate-limit-unauth-burst 1 \
      --rate-limit-device-per-min 30 --rate-limit-device-burst 1 \
      >>"$ART/rate-server.log" 2>&1 &
    pid=$!
    sleep 0.05
    if ! kill -0 "$pid" 2>/dev/null; then
      wait "$pid" 2>/dev/null || true
      log "порт rate-limit $RATE_PORT занят, повтор $attempt/3"
      continue
    fi
    if wait_http "$RATE_BASE/healthz" 100; then
      RATE_PID="$pid"
      PIDS+=("$pid")
      return 0
    fi
    if kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
      sleep 0.1
      kill -KILL "$pid" 2>/dev/null || true
    fi
    wait "$pid" 2>/dev/null || true
    log "rate-limit сервер не ответил на порту $RATE_PORT, повтор $attempt/3"
  done
  return 1
}

add_token() {
  local dev="$1" file="$2"
  "$SYNCD" token add "$dev" --db "$DB" > "$file" 2>>"$ART/server-cli.log"
  chmod 600 "$file"
  local mode
  mode="$(stat -c %a "$file")"
  [ "$mode" = "600" ] || fail "режим token-файла $mode != 600"
  [ "$(wc -c < "$file")" -gt 20 ] || fail "пустой token-файл"
}

run_client_expect() {
  local expect="$1" logfile="$2"; shift 2
  set +e
  "$PY" "$CLIENT" "$@" > /dev/null 2>"$logfile"
  local rc=$?
  set -e
  if [ "$rc" -ne "$expect" ]; then
    printf 'client rc=%s (ожидался %s), лог: %s\n' "$rc" "$expect" "$logfile" >&2
    fail "клиент вернул $rc вместо $expect"
  fi
}

check_playlists() {
  local desc="$1" meta="$2" lib="$3" pdir="$4" exp_liked="$5" exp_top="$6" exp_wanted="$7"
  py_assert "$desc" - "$meta" "$lib" "$pdir" "$exp_liked" "$exp_top" "$exp_wanted" <<'PY'
import json, os, sys
from pathlib import Path
meta = json.load(open(sys.argv[1], encoding="utf-8"))
lib = Path(sys.argv[2]).resolve()
pdir = Path(sys.argv[3]).resolve()
exp_liked = int(sys.argv[4]); exp_top = int(sys.argv[5]); exp_wanted = int(sys.argv[6])
def parse_m3u(name):
    lines = (pdir / name).read_text(encoding="utf-8").splitlines()
    assert lines and lines[0] == "#EXTM3U", (name, lines[:1])
    entries = []
    i = 1
    while i < len(lines):
        assert lines[i].startswith("#EXTINF:"), (name, lines[i])
        path = lines[i + 1]
        assert os.path.isabs(path), (name, path)
        p = Path(path).resolve()
        assert p.is_file(), (name, path)
        assert p.is_relative_to(lib), (name, path)
        entries.append((lines[i], str(p)))
        i += 2
    assert i == len(lines), (name, "odd lines")
    return entries
newest = parse_m3u("liked_newest.m3u8")
oldest = parse_m3u("liked_oldest.m3u8")
top = parse_m3u("top_2026.m3u8")
assert len(newest) == exp_liked, (len(newest), exp_liked)
assert len(oldest) == exp_liked, (len(oldest), exp_liked)
assert len(top) == exp_top, (len(top), exp_top)
assert sorted(p for _, p in newest) == sorted(p for _, p in oldest)
by_path = {str((lib / m["path"]).resolve()): m for m in meta["tracks"]}
if exp_liked > 1:
    nt = [str(by_path[p].get("added_at") or "") for _, p in newest]
    ot = [str(by_path[p].get("added_at") or "") for _, p in oldest]
    assert nt == sorted(nt, reverse=True), nt[:4]
    assert ot == sorted(ot), ot[:4]
if exp_top > 1:
    ranks = [by_path[p]["top_rank"] for _, p in top]
    assert ranks == sorted(ranks), ranks
wanted = json.loads((pdir / "wanted.json").read_text(encoding="utf-8"))
assert wanted["count"] == exp_wanted and len(wanted["tracks"]) == exp_wanted, (wanted["count"], exp_wanted)
missing_lines = (pdir / "missing.m3u8").read_text(encoding="utf-8").splitlines()
assert missing_lines and missing_lines[0] == "#EXTM3U", missing_lines[:1]
assert (len(missing_lines) - 1) % 2 == 0, len(missing_lines)
missing_paths = []
for idx in range(1, len(missing_lines), 2):
    assert missing_lines[idx].startswith("#EXTINF:"), (idx, missing_lines[idx])
    raw = missing_lines[idx + 1]
    assert os.path.isabs(raw), raw
    p = Path(raw).resolve()
    assert p.is_relative_to(lib), raw
    assert not p.exists(), ("missing.m3u8 указывает на существующий файл", raw)
    missing_paths.append(str(p))
expected_paths = []
seen_expected = set()
for track in wanted["tracks"]:
    rel = track.get("path")
    if not rel:
        continue
    absolute = str((lib / rel).resolve())
    if absolute not in seen_expected:
        seen_expected.add(absolute)
        expected_paths.append(absolute)
assert missing_paths == expected_paths, (missing_paths[:3], expected_paths[:3])
PY
}

for tool in go "$PY" ffmpeg ffprobe flac; do
  command -v "$tool" >/dev/null 2>&1 || fail "не найден инструмент $tool"
done

log "E2E Ponify: сборка бинарников"
CUR_STEP="build"
mkdir -p "$TMP/bin"
SYNCD="$TMP/bin/ponify-syncd"
FETCHER="$TMP/bin/ponify-fetcher"
( cd "$ROOT/server" && go build -o "$SYNCD" ./cmd/ponify-syncd ) >"$ART/build-server.log" 2>&1 || fail "сборка server/ponify-syncd"
( cd "$ROOT/fetcher" && go build -o "$FETCHER" ./cmd/ponify-fetcher ) >"$ART/build-fetcher.log" 2>&1 || fail "сборка fetcher/ponify-fetcher"
ok "бинарники server/ponify-syncd и fetcher/ponify-fetcher собраны в tmp"

log "E2E Ponify: фикстуры (каталог, 20 FLAC + 5 Opus, HTTP/offline)"
CUR_STEP="fixtures"
"$PY" "$FIXTURES" --root "$ROOT" --tmp "$TMP" >"$ART/fixtures.log" 2>&1 || { cat "$ART/fixtures.log" >&2; fail "генерация фикстур"; }
META="$TMP/fixtures-meta.json"
LIB_A="$TMP/library-A"
LIB_B="$TMP/library-B"
LIB_C="$TMP/library-C"
mkdir -p "$LIB_B" "$LIB_C" "$TMP/xdg-config" "$TMP/xdg-state"
ok "фикстуры сгенерированы: 20 FLAC + 5 Opus + HTTP-рецепт + offline-add"

X_ID="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["tracks"][0]["track_id"])' "$META")"
X_PATH="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["tracks"][0]["path"])' "$META")"
Z_ID="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["tracks"][1]["track_id"])' "$META")"
Y_ID="trk_TSTHTTP00001"
Y_PATH="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["derived_path"])' "$TMP/fixture-http.json")"
Y_SHA="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["sha256"])' "$TMP/fixture-http.json")"
OFF_ID="trk_TSTOFF000001"
OFF_PATH="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["path"])' "$TMP/fixture-offline.json")"
OFF_SHA="$("$PY" -c 'import json,sys; print(json.load(open(sys.argv[1]))["sha256"])' "$TMP/fixture-offline.json")"

CUR_STEP="verify_audio"
VENV_PY="$ROOT/tools/.venv/bin/python"
[ -x "$VENV_PY" ] || VENV_PY="$PY"
VA_FLAC="$("$PY" - "$META" <<'PY'
import json, sys
meta = json.load(open(sys.argv[1], encoding="utf-8"))
for t in meta["tracks"]:
    if t["format"] == "flac":
        print(t["path"]); print(t["isrc"]); print(t["duration_ms"]); break
PY
)"
readarray -t VA_FLAC_LINES <<< "$VA_FLAC"
VA_OPUS="$("$PY" - "$META" <<'PY'
import json, sys
meta = json.load(open(sys.argv[1], encoding="utf-8"))
for t in meta["tracks"]:
    if t["format"] == "opus":
        print(t["path"]); print(t["isrc"]); print(t["duration_ms"]); break
PY
)"
readarray -t VA_OPUS_LINES <<< "$VA_OPUS"
"$VENV_PY" "$ROOT/tools/verify_audio.py" "$LIB_A/${VA_FLAC_LINES[0]}" \
  --expected-duration-ms "${VA_FLAC_LINES[2]}" --isrc "${VA_FLAC_LINES[1]}" --json \
  >"$ART/verify-audio-flac.json" 2>>"$ART/verify-audio.log" || fail "verify_audio.py FLAC"
"$VENV_PY" "$ROOT/tools/verify_audio.py" "$LIB_A/${VA_OPUS_LINES[0]}" \
  --expected-duration-ms "${VA_OPUS_LINES[2]}" --isrc "${VA_OPUS_LINES[1]}" --json \
  >"$ART/verify-audio-opus.json" 2>>"$ART/verify-audio.log" || fail "verify_audio.py Opus"
py_assert "verify_audio.py: FLAC и Opus фикстуры прошли проверку" - "$ART/verify-audio-flac.json" "$ART/verify-audio-opus.json" <<'PY'
import json, sys
for path in sys.argv[1:]:
    report = json.load(open(path, encoding="utf-8"))
    assert report.get("ok") is True, (path, report.get("errors"))
PY

log "E2E Ponify: импорт подкаталога (25 треков) и токены"
CUR_STEP="import-catalog"
DB="$TMP/main.db"
"$SYNCD" import-catalog "$TMP/catalog-subset.jsonl" --db "$DB" >"$ART/import-catalog-1.json" 2>>"$ART/server-cli.log" || fail "import-catalog #1"
"$SYNCD" import-catalog "$TMP/catalog-subset.jsonl" --db "$DB" >"$ART/import-catalog-2.json" 2>>"$ART/server-cli.log" || fail "import-catalog #2"
py_assert "import-catalog: accepted=25, duplicates=0; повтор: accepted=0, duplicates=25" - "$ART/import-catalog-1.json" "$ART/import-catalog-2.json" <<'PY'
import json, sys
a = json.load(open(sys.argv[1], encoding="utf-8"))
b = json.load(open(sys.argv[2], encoding="utf-8"))
assert a["accepted"] == 25 and a["duplicates"] == 0, a
assert a["coverage"]["tracks"] == 25 and a["coverage"]["unique_isrc"] == 25, a["coverage"]
assert b["accepted"] == 0 and b["duplicates"] == 25, b
PY

CUR_STEP="tokens"
TOK_DIR="$TMP/tokens"
mkdir -p "$TOK_DIR"
chmod 700 "$TOK_DIR"
TOK_A="$TOK_DIR/linux-a.token"
TOK_B="$TOK_DIR/android-b.token"
TOK_C="$TOK_DIR/client-c.token"
TOK_REV="$TOK_DIR/revoked-dev.token"
add_token linux-a "$TOK_A"
add_token android-b "$TOK_B"
add_token client-c "$TOK_C"
add_token revoked-dev "$TOK_REV"
"$SYNCD" token revoke revoked-dev --db "$DB" >/dev/null 2>>"$ART/server-cli.log" || fail "token revoke"
ok "токены созданы в файлах 0600 (linux-a, android-b, client-c, revoked-dev отозван)"

CUR_STEP="server-start"
PORT="$(free_port)"
BASE="http://127.0.0.1:$PORT"
start_main_server || fail "ponify-syncd не поднялся"
"$PY" "$PROBE" http --url "$BASE/healthz" --expect-status 200 --save-json "$ART/healthz.json" --out "$ART/probe-healthz.json" >/dev/null || fail "GET /healthz"
py_assert "healthz: status=ok, version=0.4.0, protocol=2, features=[album_completion,artwork,lyrics,synced_lyrics]" - "$ART/healthz.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("status") == "ok", d
assert d.get("version") == "0.4.0", d
assert d.get("protocol") == 2, d
features = d.get("features") or []
for feature in ("album_completion", "artwork", "lyrics", "synced_lyrics"):
    assert feature in features, d
PY
ok "ponify-syncd запущен на 127.0.0.1:$PORT (tmp-БД)"

STATE_A="$TMP/state-A"
STATE_B="$TMP/state-B"
STATE_C="$TMP/state-C"

log "E2E Ponify: сценарий 4 — клиент A (linux-a) синхронизирует 25 треков"
CUR_STEP="client-A-sync1"
run_client_expect 0 "$ART/client-A-sync1.log" sync \
  --server "$BASE" --token-file "$TOK_A" --library "$LIB_A" --state-dir "$STATE_A" --device-id linux-a
"$PY" "$PROBE" http --url "$BASE/v1/snapshot?include_deleted=1" --token-file "$TOK_A" \
  --expect-status 200 --save-json "$ART/snapshot-after-A-sync1.json" --out "$ART/probe-snapshot-A1.json" >/dev/null \
  || fail "GET /v1/snapshot после A sync1"
py_assert "A sync1: 25 update-ops приняты, снимок содержит path/sha256, first sync include_deleted=1" \
  - "$ART/client-A-sync1.log" "$STATE_A/state.json" "$ART/snapshot-after-A-sync1.json" "$META" <<'PY'
import json, sys
log_path, state_path, snap_path, meta_path = sys.argv[1:5]
meta = json.load(open(meta_path, encoding="utf-8"))
events = []
for line in open(log_path, encoding="utf-8"):
    line = line.strip()
    if line:
        events.append(json.loads(line))
reqs = [e for e in events if e.get("event") == "http_request"]
assert any(e.get("path") == "/v1/snapshot?include_deleted=1" and e.get("status") == 200 for e in reqs), reqs[:5]
enq = [e for e in events if e.get("event") == "outbox_enqueued"]
assert len(enq) == 25 and all(e.get("action") == "update" for e in enq), len(enq)
push = [e for e in events if e.get("event") == "push_batch_ok"]
assert push and sum(e.get("accepted", 0) for e in push) == 25 and sum(e.get("duplicates", 0) for e in push) == 0, push
state = json.load(open(state_path, encoding="utf-8"))
assert len(state["tracks"]) == 25 and len(state["local_tracks"]) == 25, (len(state["tracks"]), len(state["local_tracks"]))
assert state["outbox"] == [] and state["snapshot_info"]["query"] == "include_deleted=1", state.get("snapshot_info")
assert isinstance(state["cursor"], int), state.get("cursor")
snap = json.load(open(snap_path, encoding="utf-8"))
assert snap["seq"] >= 25 and len(snap["tracks"]) == 25, (snap.get("seq"), len(snap["tracks"]))
by_id = {t["id"]: t for t in snap["tracks"]}
for m in meta["tracks"]:
    tr = by_id.get(m["track_id"])
    assert tr is not None, m["track_id"]
    assert tr["deleted"] is False, tr["id"]
    assert tr["path"] == m["path"], (tr["id"], tr["path"], m["path"])
    assert tr["sha256"] == m["sha256"], tr["id"]
    assert tr["format"] == m["format"], tr["id"]
    assert tr["duration_ms"] == m["duration_ms"], tr["id"]
PY

CUR_STEP="duplicate-replay"
"$PY" "$PROBE" duplicate --url "$BASE" --token-file "$TOK_A" --device linux-a --out "$ART/duplicate-replay.json" >/dev/null \
  || fail "повторная отправка op (duplicates)"
py_assert "повторная отправка реальной op клиента A даёт duplicates (идемпотентность)" - "$ART/duplicate-replay.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert d.get("ok") is True and d.get("accepted") == [] and len(d.get("duplicates") or []) == 1, d
PY

check_playlists "A playlists: liked_newest/liked_oldest (25) и top_2026 (5), абсолютные существующие пути; wanted=0" \
  "$META" "$LIB_A" "$STATE_A/playlists" 25 5 0

CUR_STEP="client-A-sync2"
run_client_expect 0 "$ART/client-A-sync2.log" sync \
  --server "$BASE" --token-file "$TOK_A" --library "$LIB_A" --state-dir "$STATE_A" --device-id linux-a
py_assert "A sync2: повторный синк не порождает ops и не тянет snapshot" - "$ART/client-A-sync2.log" "$STATE_A/state.json" <<'PY'
import json, sys
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
assert not any(e.get("event") in ("outbox_enqueued", "push_batch_ok") for e in events), [e for e in events if e.get("event") == "outbox_enqueued"]
assert not any(e.get("event") == "http_request" and "/v1/snapshot" in str(e.get("path")) for e in events)
state = json.load(open(sys.argv[2], encoding="utf-8"))
assert state["outbox"] == [] and state["stats"]["ops_accepted"] == 25, (state["stats"].get("ops_accepted"),)
PY

log "E2E Ponify: сценарий 4 — клиент B (android-b) первый синк с пустой библиотекой"
CUR_STEP="client-B-sync1"
run_client_expect 0 "$ART/client-B-sync1.log" sync \
  --server "$BASE" --token-file "$TOK_B" --library "$LIB_B" --state-dir "$STATE_B" --device-id android-b
py_assert "B sync1: строго snapshot?include_deleted=1, 25 треков в состоянии, wanted=25, outbox пуст" \
  - "$ART/client-B-sync1.log" "$STATE_B/state.json" <<'PY'
import json, sys
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
snap_reqs = [e for e in events if e.get("event") == "http_request" and e.get("path") == "/v1/snapshot?include_deleted=1"]
assert snap_reqs and snap_reqs[0].get("status") == 200, snap_reqs
assert any(e.get("event") == "snapshot_loaded" and e.get("include_deleted") is True for e in events)
state = json.load(open(sys.argv[2], encoding="utf-8"))
assert len(state["tracks"]) == 25, len(state["tracks"])
assert all(not tr["deleted"] for tr in state["tracks"].values())
assert len(state["local_tracks"]) == 0 and state["outbox"] == []
assert state["snapshot_info"]["query"] == "include_deleted=1" and state["snapshot_info"]["tracks"] == 25
PY
check_playlists "B playlists: пустые M3U (0/0/0) и wanted=25 (все недостающие active-треки)" \
  "$META" "$LIB_B" "$STATE_B/playlists" 0 0 25
py_assert "B wanted.json: 25 записей missing_file с путями из снимка" - "$STATE_B/playlists/wanted.json" <<'PY'
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["count"] == 25 and len(w["tracks"]) == 25
assert all(t["reason"] == "missing_file" and t["path"] for t in w["tracks"])
PY

log "E2E Ponify: сценарий 5 — HTTP-рецепт, ponify-fetcher, докачка на B"
CUR_STEP="http-recipe"
MOCK_PORT="$(free_port)"
start_mock_http || fail "mock HTTP server не поднялся"
"$PY" - "$BASE" "$MOCK_PORT" "$TMP/fixture-http.json" "$TMP/body-add-http.json" <<'PY'
import json, sys, urllib.request
base, port, meta_path, out = sys.argv[1:5]
meta = json.load(open(meta_path, encoding="utf-8"))
ts = json.load(urllib.request.urlopen(base + "/v1/time", timeout=5))["time"]
fields = {k: meta[k] for k in ("isrc", "title", "artists", "album", "album_artist", "duration_ms", "format")}
fields["contexts"] = ["local"]
fields["source"] = {"type": "http", "url": f"http://127.0.0.1:{port}/{meta['mock_filename']}"}
body = {"ops": [{"op_id": "op-e2e-http-add-1", "track_id": meta["track_id"], "ts": ts, "set": {"add": fields}}]}
with open(out, "w", encoding="utf-8") as f:
    json.dump(body, f, ensure_ascii=False)
PY
"$PY" "$PROBE" http --method POST --url "$BASE/v1/ops" --token-file "$TOK_A" \
  --body-file "$TMP/body-add-http.json" --expect-status 200 --save-json "$ART/api-add-recipe.json" \
  --out "$ART/probe-add-recipe.json" >/dev/null || fail "API add трека с http-рецептом"
py_assert "API add: новый трек с source.http принят (path/sha256 добавит клиент B после докачки)" \
  - "$ART/api-add-recipe.json" "$Y_ID" <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
assert len(d.get("accepted") or []) == 1 and d["accepted"][0] == "op-e2e-http-add-1", d
assert (d.get("duplicates") or []) == [], d
PY

CUR_STEP="fetcher-B"
set +e
XDG_CONFIG_HOME="$TMP/xdg-config" XDG_STATE_HOME="$TMP/xdg-state" \
  PONIFY_TOKEN="$(<"$TOK_B")" \
  "$FETCHER" sync --server "$BASE" --only TSTHTTP00001 \
    --library "$LIB_B" --incoming "$TMP/incoming-B" --state "$TMP/fetcher-B/state.json" \
    --log-level debug >"$ART/fetcher-B.out" 2>"$ART/fetcher-B.log"
FETCH_RC=$?
set -e
[ "$FETCH_RC" -eq 0 ] || fail "ponify-fetcher завершился с кодом $FETCH_RC"
py_assert "fetcher: файл скачан по http-рецепту в library-B, теги/ISRC записаны, state=done" \
  - "$TMP/fetcher-B/state.json" "$LIB_B/$Y_PATH" "$TMP/fixture-http.json" "$ART/fetcher-B.log" <<'PY'
import hashlib, json, subprocess, sys
from pathlib import Path
state = json.load(open(sys.argv[1], encoding="utf-8"))
dest = Path(sys.argv[2])
fixture = json.load(open(sys.argv[3], encoding="utf-8"))
log_text = Path(sys.argv[4]).read_text(encoding="utf-8")
rec = state["tracks"].get("trk_TSTHTTP00001")
assert rec and rec["status"] == "done", rec
assert rec["imported_path"] == fixture["derived_path"], rec.get("imported_path")
assert rec.get("format") == fixture["format"] == "flac", (rec.get("format"), fixture["format"])
assert rec.get("duration_ms") == fixture["duration_ms"], (rec.get("duration_ms"), fixture["duration_ms"])
assert dest.is_file(), dest
digest = hashlib.sha256(dest.read_bytes()).hexdigest()
# После записи тегов/обложки файл отличается от исходной фикстуры, а state хранит новый sha.
assert digest == rec["sha256"] and rec["size_bytes"] == dest.stat().st_size, (digest, rec.get("sha256"))
assert digest != fixture["sha256"], "ожидалась запись тегов (sha изменился)"
assert "трек импортирован" in log_text and "теги записаны" in log_text, log_text[-2000:]
probe = json.loads(subprocess.check_output([
    "ffprobe", "-v", "error", "-print_format", "json", "-show_format", "-show_streams", str(dest)
], text=True))
tags = {k.lower(): v for k, v in (probe.get("format", {}).get("tags") or {}).items()}
for stream in probe.get("streams") or []:
    if stream.get("codec_type") == "audio":
        for k, v in (stream.get("tags") or {}).items():
            tags.setdefault(k.lower(), v)
assert tags.get("title") == fixture["title"], tags
assert tags.get("artist") == ", ".join(fixture["artists"]), tags
assert tags.get("album") == fixture["album"], tags
assert tags.get("album_artist") == fixture["album_artist"], tags
assert (tags.get("isrc") or tags.get("tsrc")) == fixture["isrc"], tags
PY
ok "ponify-fetcher sync по локальному http-рецепту: done"
Y_SHA="$(nice -n 19 "$PY" -c 'import hashlib,sys; print(hashlib.sha256(open(sys.argv[1],"rb").read()).hexdigest())' "$LIB_B/$Y_PATH")"

CUR_STEP="client-B-sync2"
run_client_expect 0 "$ART/client-B-sync2.log" sync \
  --server "$BASE" --token-file "$TOK_B" --library "$LIB_B" --state-dir "$STATE_B" --device-id android-b
py_assert "B sync2 после докачки: outbox update (path/sha256/size_bytes) принят, сервер/состояние обновлены" \
  - "$ART/client-B-sync2.log" "$STATE_B/state.json" "$TMP/fixture-http.json" "$Y_SHA" <<'PY'
import json, sys
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
enq = [e for e in events if e.get("event") == "outbox_enqueued" and e.get("track_id") == "trk_TSTHTTP00001"]
assert len(enq) == 1 and enq[0].get("action") == "update", enq
assert {"path", "sha256", "size_bytes"} <= set(enq[0].get("fields") or []), enq[0].get("fields")
push = [e for e in events if e.get("event") == "push_batch_ok"]
assert push and sum(e.get("accepted", 0) for e in push) == 1, push
state = json.load(open(sys.argv[2], encoding="utf-8"))
fixture = json.load(open(sys.argv[3], encoding="utf-8"))
tr = state["tracks"]["trk_TSTHTTP00001"]
assert tr["path"] == fixture["derived_path"] and tr["sha256"] == sys.argv[4], tr
assert len(state["local_tracks"]) == 1 and state["outbox"] == [], (len(state["local_tracks"]), state["outbox"])
assert not any(e.get("event") == "http_request" and "/v1/snapshot" in str(e.get("path")) for e in events)
PY
check_playlists "B playlists после докачки: M3U пустые (0/0/0), wanted=25" \
  "$META" "$LIB_B" "$STATE_B/playlists" 0 0 25
py_assert "B wanted.json: 25 недостающих (докачанный трек не в wanted)" - "$STATE_B/playlists/wanted.json" "$Y_ID" <<'PY'
import json, sys
w = json.load(open(sys.argv[1], encoding="utf-8"))
assert w["count"] == 25 and all(t["id"] != sys.argv[2] for t in w["tracks"])
PY

CUR_STEP="client-A-sync3"
run_client_expect 0 "$ART/client-A-sync3.log" sync \
  --server "$BASE" --token-file "$TOK_A" --library "$LIB_A" --state-dir "$STATE_A" --device-id linux-a
py_assert "A sync3: второй клиент увидел трек и update от B (path/sha256), wanted содержит Y" \
  - "$STATE_A/state.json" "$STATE_A/playlists/wanted.json" "$TMP/fixture-http.json" "$ART/client-A-sync3.log" "$Y_SHA" <<'PY'
import json, sys
state = json.load(open(sys.argv[1], encoding="utf-8"))
wanted = json.load(open(sys.argv[2], encoding="utf-8"))
fixture = json.load(open(sys.argv[3], encoding="utf-8"))
events = [json.loads(l) for l in open(sys.argv[4], encoding="utf-8") if l.strip()]
assert any(e.get("event") == "ops_pulled" and e.get("ops", 0) >= 2 for e in events), [e for e in events if e.get("event") == "ops_pulled"]
tr = state["tracks"]["trk_TSTHTTP00001"]
assert tr["path"] == fixture["derived_path"] and tr["sha256"] == sys.argv[5], tr
assert tr.get("updated_by") == "android-b", tr.get("updated_by")
assert wanted["count"] == 1 and wanted["tracks"][0]["id"] == "trk_TSTHTTP00001", wanted
assert wanted["tracks"][0]["reason"] == "missing_file"
PY
check_playlists "A playlists после sync3: 25 liked, 5 top, wanted=1 (Y)" \
  "$META" "$LIB_A" "$STATE_A/playlists" 25 5 1

log "E2E Ponify: сценарий 6 — tombstone/trash/restore"
CUR_STEP="local-delete-X"
mkdir -p "$TMP/saved"
cp "$LIB_A/$X_PATH" "$TMP/saved/x-file.flac"
rm "$LIB_A/$X_PATH"
run_client_expect 0 "$ART/client-A-sync4.log" sync \
  --server "$BASE" --token-file "$TOK_A" --library "$LIB_A" --state-dir "$STATE_A" --device-id linux-a
"$PY" "$PROBE" http --url "$BASE/v1/snapshot?include_deleted=1" --token-file "$TOK_A" \
  --expect-status 200 --save-json "$ART/snapshot-after-X-delete.json" --out "$ART/probe-snapshot-Xdel.json" >/dev/null \
  || fail "GET /v1/snapshot после удаления X"
py_assert "A: удаление локального файла X -> op delete -> tombstone на сервере" \
  - "$ART/client-A-sync4.log" "$STATE_A/state.json" "$ART/snapshot-after-X-delete.json" "$X_ID" <<'PY'
import json, sys
xid = sys.argv[4]
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
enq = [e for e in events if e.get("event") == "outbox_enqueued" and e.get("track_id") == xid]
assert len(enq) == 1 and enq[0].get("action") == "delete", enq
push = [e for e in events if e.get("event") == "push_batch_ok"]
assert push and sum(e.get("accepted", 0) for e in push) == 1, push
state = json.load(open(sys.argv[2], encoding="utf-8"))
assert state["tracks"][xid]["deleted"] is True and state["tracks"][xid]["deleted_at"], state["tracks"][xid]
assert xid not in state["local_tracks"] and len(state["local_tracks"]) == 24
snap = json.load(open(sys.argv[3], encoding="utf-8"))
tr = next(t for t in snap["tracks"] if t["id"] == xid)
assert tr["deleted"] is True and tr["deleted_at"], tr
PY
check_playlists "A playlists после удаления X: liked 24, top 5, wanted=1 (Y); X скрыт" \
  "$META" "$LIB_A" "$STATE_A/playlists" 24 5 1

CUR_STEP="client-B-sync3"
run_client_expect 0 "$ART/client-B-sync3.log" sync \
  --server "$BASE" --token-file "$TOK_B" --library "$LIB_B" --state-dir "$STATE_B" --device-id android-b
py_assert "B sync3: tombstone X получен, X скрыт из active, wanted=24, без новых ops" \
  - "$STATE_B/state.json" "$STATE_B/playlists/wanted.json" "$ART/client-B-sync3.log" "$X_ID" <<'PY'
import json, sys
xid = sys.argv[4]
state = json.load(open(sys.argv[1], encoding="utf-8"))
wanted = json.load(open(sys.argv[2], encoding="utf-8"))
events = [json.loads(l) for l in open(sys.argv[3], encoding="utf-8") if l.strip()]
assert state["tracks"][xid]["deleted"] is True
assert len(state["local_tracks"]) == 1 and state["outbox"] == []
assert wanted["count"] == 24 and all(t["id"] != xid for t in wanted["tracks"])
assert not any(e.get("event") in ("outbox_enqueued", "push_batch_ok") for e in events)
PY

CUR_STEP="delete-Y-via-A"
run_client_expect 0 "$ART/client-A-delete-Y.log" delete --track-id "$Y_ID" \
  --server "$BASE" --token-file "$TOK_A" --library "$LIB_A" --state-dir "$STATE_A" --device-id linux-a
py_assert "A: явный delete Y через клиент -> op delete -> tombstone на сервере" \
  - "$ART/client-A-delete-Y.log" "$STATE_A/state.json" "$Y_ID" <<'PY'
import json, sys
yid = sys.argv[3]
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
assert any(e.get("event") == "outbox_enqueued" and e.get("track_id") == yid and e.get("action") == "delete" for e in events)
assert any(e.get("event") == "push_batch_ok" and e.get("accepted") == 1 for e in events)
state = json.load(open(sys.argv[2], encoding="utf-8"))
assert state["tracks"][yid]["deleted"] is True and state["outbox"] == []
PY

CUR_STEP="client-B-sync4"
run_client_expect 0 "$ART/client-B-sync4.log" sync \
  --server "$BASE" --token-file "$TOK_B" --library "$LIB_B" --state-dir "$STATE_B" --device-id android-b
py_assert "B sync4: файл Y перемещён в trash вне library-B, скрыт из active/wanted; повторный скан не создаёт add" \
  - "$STATE_B/state.json" "$LIB_B" "$STATE_B" "$Y_PATH" "$Y_SHA" "$Y_ID" <<'PY'
import hashlib, json, sys
from pathlib import Path
state = json.load(open(sys.argv[1], encoding="utf-8"))
lib_b = Path(sys.argv[2]).resolve()
state_b = Path(sys.argv[3]).resolve()
y_path, y_sha, yid = sys.argv[4], sys.argv[5], sys.argv[6]
assert not (lib_b / y_path).exists(), "файл остался в библиотеке B"
assert state["tracks"][yid]["deleted"] is True
assert len(state["local_tracks"]) == 0, state["local_tracks"]
entry = state["trash"].get(yid)
assert entry, state["trash"]
trash_path = Path(entry["trash_path"]).resolve()
assert trash_path.is_file(), trash_path
assert trash_path.is_relative_to(state_b / "trash" / yid), trash_path
assert not trash_path.is_relative_to(lib_b), "trash внутри библиотеки"
assert hashlib.sha256(trash_path.read_bytes()).hexdigest() == y_sha
PY
check_playlists "B playlists после tombstone Y: 0/0/0, wanted=24" \
  "$META" "$LIB_B" "$STATE_B/playlists" 0 0 24

CUR_STEP="server-snapshot-proof"
"$PY" "$PROBE" http --url "$BASE/v1/snapshot?include_deleted=0" --token-file "$TOK_B" \
  --expect-status 200 --save-json "$ART/snapshot-active-tombstones.json" \
  --out "$ART/probe-snapshot-active-tombstones.json" >/dev/null || fail "GET /v1/snapshot?include_deleted=0 после tombstone"
"$PY" "$PROBE" http --url "$BASE/v1/snapshot?include_deleted=1" --token-file "$TOK_B" \
  --expect-status 200 --save-json "$ART/snapshot-all-tombstones.json" \
  --out "$ART/probe-snapshot-all-tombstones.json" >/dev/null || fail "GET /v1/snapshot?include_deleted=1 после tombstone"
py_assert "сервер: snapshot include_deleted=0 -> 24 active без tombstone, include_deleted=1 -> 26 с 2 tombstone" \
  - "$ART/snapshot-active-tombstones.json" "$ART/snapshot-all-tombstones.json" "$X_ID" "$Y_ID" <<'PY'
import json, sys
active = json.load(open(sys.argv[1], encoding="utf-8"))
all_snap = json.load(open(sys.argv[2], encoding="utf-8"))
xid, yid = sys.argv[3], sys.argv[4]
assert len(all_snap["tracks"]) == 26, len(all_snap["tracks"])
tombs = {t["id"] for t in all_snap["tracks"] if t.get("deleted")}
assert tombs == {xid, yid}, tombs
assert len(active["tracks"]) == 24 and all(not t.get("deleted") for t in active["tracks"])
assert {t["id"] for t in active["tracks"]} == {t["id"] for t in all_snap["tracks"]} - tombs
PY

CUR_STEP="client-B-rescan"
run_client_expect 0 "$ART/client-B-sync5-rescan.log" sync \
  --server "$BASE" --token-file "$TOK_B" --library "$LIB_B" --state-dir "$STATE_B" --device-id android-b
py_assert "B повторный скан: tombstone-защита (нет add/update), trash не сканируется, outbox пуст" \
  - "$ART/client-B-sync5-rescan.log" "$STATE_B/state.json" "$Y_ID" <<'PY'
import json, sys
yid = sys.argv[3]
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
assert not any(e.get("event") in ("outbox_enqueued", "push_batch_ok") for e in events), [e for e in events if e.get("event") == "outbox_enqueued"]
state = json.load(open(sys.argv[2], encoding="utf-8"))
assert state["outbox"] == [] and len(state["local_tracks"]) == 0
assert state["tracks"][yid]["deleted"] is True
PY

CUR_STEP="client-C-fresh"
mkdir -p "$LIB_C/$(dirname "$X_PATH")" "$LIB_C/$(dirname "$Y_PATH")"
cp "$TMP/saved/x-file.flac" "$LIB_C/$X_PATH"
cp "$TMP/mock-http/downloaded-track.flac" "$LIB_C/$Y_PATH"
STATE_C="$TMP/state-C"
run_client_expect 0 "$ART/client-C-sync1.log" sync \
  --server "$BASE" --token-file "$TOK_C" --library "$LIB_C" --state-dir "$STATE_C" --device-id client-c
py_assert "C (свежий, пустой state, файлы X и Y на диске): include_deleted=1, файлы в trash, не воскрешены, 0 ops" \
  - "$ART/client-C-sync1.log" "$STATE_C/state.json" "$STATE_C" "$LIB_C" "$X_ID" "$Y_ID" <<'PY'
import json, os, sys
from pathlib import Path
logp, statep, state_c, lib_c, xid, yid = sys.argv[1:7]
state_c = Path(state_c).resolve(); lib_c = Path(lib_c).resolve()
events = [json.loads(l) for l in open(logp, encoding="utf-8") if l.strip()]
assert any(e.get("event") == "http_request" and e.get("path") == "/v1/snapshot?include_deleted=1" and e.get("status") == 200 for e in events)
assert not any(e.get("event") in ("outbox_enqueued", "push_batch_ok") for e in events)
state = json.load(open(statep, encoding="utf-8"))
assert len(state["tracks"]) == 26, len(state["tracks"])
assert state["tracks"][xid]["deleted"] is True and state["tracks"][yid]["deleted"] is True
assert len(state["local_tracks"]) == 0 and state["outbox"] == []
for tid in (xid, yid):
    entry = state["trash"].get(tid)
    assert entry, (tid, state["trash"])
    tp = Path(entry["trash_path"]).resolve()
    assert tp.is_file() and tp.is_relative_to(state_c / "trash" / tid), (tid, tp)
    assert not tp.is_relative_to(lib_c)
audio = [p for p in lib_c.rglob("*") if p.is_file() and p.suffix.lower() in (".flac", ".opus")]
assert audio == [], audio
PY
check_playlists "C playlists: 0/0/0, wanted=24" "$META" "$LIB_C" "$STATE_C/playlists" 0 0 24

CUR_STEP="restore-Y-via-A"
run_client_expect 0 "$ART/client-A-restore-Y.log" restore --track-id "$Y_ID" \
  --server "$BASE" --token-file "$TOK_A" --library "$LIB_A" --state-dir "$STATE_A" --device-id linux-a
py_assert "A: явный restore Y -> active, у A файла нет -> Y в wanted" \
  - "$ART/client-A-restore-Y.log" "$STATE_A/state.json" "$STATE_A/playlists/wanted.json" "$Y_ID" <<'PY'
import json, sys
yid = sys.argv[4]
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
assert any(e.get("event") == "outbox_enqueued" and e.get("track_id") == yid and e.get("action") == "restore" for e in events)
assert any(e.get("event") == "push_batch_ok" and e.get("accepted") == 1 for e in events)
state = json.load(open(sys.argv[2], encoding="utf-8"))
wanted = json.load(open(sys.argv[3], encoding="utf-8"))
assert state["tracks"][yid]["deleted"] is False
assert any(t["id"] == yid and t["reason"] == "missing_file" for t in wanted["tracks"]), wanted
PY

CUR_STEP="client-B-sync6-restore"
run_client_expect 0 "$ART/client-B-sync6-restore.log" sync \
  --server "$BASE" --token-file "$TOK_B" --library "$LIB_B" --state-dir "$STATE_B" --device-id android-b
py_assert "B sync6: restore вернул Y из trash в библиотеку, трек активен, trash очищен, wanted=24" \
  - "$ART/client-B-sync6-restore.log" "$STATE_B/state.json" "$STATE_B/playlists/wanted.json" "$LIB_B" "$Y_PATH" "$Y_SHA" "$Y_ID" <<'PY'
import hashlib, json, sys
from pathlib import Path
logp, statep, wantedp, lib_b, y_path, y_sha, yid = sys.argv[1:8]
lib_b = Path(lib_b).resolve()
events = [json.loads(l) for l in open(logp, encoding="utf-8") if l.strip()]
assert any(e.get("event") == "file_restored_from_trash" and e.get("track_id") == yid for e in events)
state = json.load(open(statep, encoding="utf-8"))
wanted = json.load(open(wantedp, encoding="utf-8"))
assert state["tracks"][yid]["deleted"] is False
assert state["trash"] == {}, state["trash"]
dest = lib_b / y_path
assert dest.is_file() and hashlib.sha256(dest.read_bytes()).hexdigest() == y_sha
assert yid in state["local_tracks"] and len(state["local_tracks"]) == 1
assert state["outbox"] == []
assert wanted["count"] == 24 and all(t["id"] != yid for t in wanted["tracks"])
PY

log "E2E Ponify: сценарий 7 — ошибки 401/403/400/413/429 и офлайн-outbox"
CUR_STEP="errors-probe"
"$PY" "$PROBE" http --url "$BASE/v1/snapshot?include_deleted=1" --token-file "$TOK_A" \
  --expect-status 200 --save-json "$ART/snapshot-before-errors.json" --out "$ART/probe-snapshot-before-errors.json" >/dev/null \
  || fail "GET snapshot before errors"

"$PY" "$PROBE" http --url "$BASE/v1/snapshot" --expect-status 401 --expect-code unauthorized \
  --out "$ART/probe-401-no-token.json" >/dev/null || fail "401 без токена"
ok "401 unauthorized: запрос без заголовка авторизации"

printf 'invalid-not-a-real-token-value' > "$TOK_DIR/invalid.token"
chmod 600 "$TOK_DIR/invalid.token"
run_client_expect 2 "$ART/client-invalid-auth.log" sync \
  --server "$BASE" --token-file "$TOK_DIR/invalid.token" --library "$TMP/library-auth" \
  --state-dir "$TMP/state-auth-invalid" --device-id invalid-device
py_assert "клиент: 401 unauthorized -> код 2, auth_error, без ретраев" \
  - "$ART/client-invalid-auth.log" "$TMP/state-auth-invalid/state.json" <<'PY'
import json, sys
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
reqs = [e for e in events if e.get("event") == "http_request" and str(e.get("path", "")).startswith("/v1/snapshot")]
assert len(reqs) == 1 and reqs[0].get("status") == 401, reqs
auth = [e for e in events if e.get("event") == "auth_error"]
assert len(auth) == 1 and auth[0].get("status") == 401 and auth[0].get("code") == "unauthorized", auth
state = json.load(open(sys.argv[2], encoding="utf-8"))
assert state["last_sync"]["status"] == "auth_error" and state["last_sync"]["code"] == "unauthorized"
PY

"$PY" "$PROBE" http --url "$BASE/v1/snapshot" --bad-token --expect-status 401 --expect-code unauthorized \
  --out "$ART/probe-401-bad-token.json" >/dev/null || fail "401 с битым токеном"
ok "401 unauthorized: битый токен"

"$PY" "$PROBE" http --url "$BASE/v1/snapshot" --token-file "$TOK_REV" --expect-status 403 --expect-code token_revoked \
  --out "$ART/probe-403-revoked.json" >/dev/null || fail "403 token_revoked"
ok "403 token_revoked: отозванный токен"

run_client_expect 2 "$ART/client-revoked-auth.log" sync \
  --server "$BASE" --token-file "$TOK_REV" --library "$TMP/library-auth-revoked" \
  --state-dir "$TMP/state-auth-revoked" --device-id revoked-device
py_assert "клиент: 403 token_revoked -> код 2, auth_error, без ретраев" \
  - "$ART/client-revoked-auth.log" "$TMP/state-auth-revoked/state.json" <<'PY'
import json, sys
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
reqs = [e for e in events if e.get("event") == "http_request" and str(e.get("path", "")).startswith("/v1/snapshot")]
assert len(reqs) == 1 and reqs[0].get("status") == 403, reqs
auth = [e for e in events if e.get("event") == "auth_error"]
assert len(auth) == 1 and auth[0].get("status") == 403 and auth[0].get("code") == "token_revoked", auth
state = json.load(open(sys.argv[2], encoding="utf-8"))
assert state["last_sync"]["status"] == "auth_error" and state["last_sync"]["code"] == "token_revoked"
PY

MISMATCH_SPEC="$("$PY" - "$Z_ID" <<'PY'
import json, sys
zid = sys.argv[1]
print(json.dumps([{"op_id": "op-probe-mismatch-1", "device_id": "android-b", "track_id": zid,
                    "set": {"update": {"label": "mismatch-should-fail"}}}], ensure_ascii=False))
PY
)"
"$PY" "$PROBE" make-op --url "$BASE" --spec "$MISMATCH_SPEC" --out "$TMP/body-mismatch.json" \
  >"$ART/probe-make-op-mismatch.json" || fail "make-op device_mismatch"
"$PY" "$PROBE" http --method POST --url "$BASE/v1/ops" --token-file "$TOK_A" \
  --body-file "$TMP/body-mismatch.json" --expect-status 403 --expect-code device_mismatch \
  --out "$ART/probe-403-mismatch.json" >/dev/null || fail "403 device_mismatch"
ok "403 device_mismatch: device_id в теле не совпал с токеном"

ATOMIC_SPEC="$("$PY" - "$Z_ID" <<'PY'
import json, sys
zid = sys.argv[1]
print(json.dumps([
    {"op_id": "op-probe-atomic-1", "track_id": zid, "set": {"update": {"label": "SHOULD_NOT_APPLY"}}},
    {"op_id": "op-probe-atomic-2", "track_id": zid, "set": {"update": {}}},
], ensure_ascii=False))
PY
)"
"$PY" "$PROBE" make-op --url "$BASE" --spec "$ATOMIC_SPEC" --out "$TMP/body-atomic.json" \
  >"$ART/probe-make-op-atomic.json" || fail "make-op atomic"
"$PY" "$PROBE" http --method POST --url "$BASE/v1/ops" --token-file "$TOK_A" \
  --body-file "$TMP/body-atomic.json" --expect-status 400 --expect-code invalid_op \
  --out "$ART/probe-400-atomic.json" >/dev/null || fail "400 invalid_op atomicity"
"$PY" "$PROBE" http --url "$BASE/v1/snapshot?include_deleted=1" --token-file "$TOK_A" \
  --expect-status 200 --save-json "$ART/snapshot-after-errors.json" --out "$ART/probe-snapshot-after-errors.json" >/dev/null \
  || fail "GET snapshot after errors"
py_assert "400 invalid_op: батч атомарен (валидная op не применена, seq/снимок не изменились)" \
  - "$ART/snapshot-before-errors.json" "$ART/snapshot-after-errors.json" "$Z_ID" <<'PY'
import json, sys
before = json.load(open(sys.argv[1], encoding="utf-8"))
after = json.load(open(sys.argv[2], encoding="utf-8"))
zid = sys.argv[3]
assert before["seq"] == after["seq"], (before["seq"], after["seq"])
assert before["tracks"] == after["tracks"], "снимок изменился после отклонённого батча"
zt = next(t for t in after["tracks"] if t["id"] == zid)
assert zt.get("label") != "SHOULD_NOT_APPLY", zt.get("label")
PY

"$PY" "$PROBE" oversize413 --url "$BASE/v1/ops" --token-file "$TOK_A" \
  --repeat 3 --max-attempts 5 --out "$ART/probe-413-big.json" >/dev/null \
  || fail "413 payload_too_large (oversize413)"
py_assert "413 payload_too_large: Content-Length и chunked >1 MiB стабильно отклоняются (3 повтора, полное тело, Connection: close)" \
  - "$ART/probe-413-big.json" <<'PY'
import json, sys
summary = json.load(open(sys.argv[1], encoding="utf-8"))
assert summary.get("ok") is True, summary
assert summary.get("body_bytes", 0) > 1048576, summary.get("body_bytes")
assert summary.get("repeat") == 3, summary.get("repeat")
for mode in ("content_length", "chunked"):
    block = summary["modes"].get(mode)
    assert block and block.get("ok") is True, (mode, block)
    assert len(block["runs"]) == 3, (mode, len(block["runs"]))
    for run in block["runs"]:
        assert run.get("ok") is True, (mode, run)
        final = run["final"]
        assert final["status"] == 413 and final["error_code"] == "payload_too_large", (mode, final)
        assert final["response_bytes"] > 0, (mode, final)
        assert 1 <= run["attempts"] <= 5, (mode, run["attempts"])
PY

"$PY" - "$TMP/body-too-many.json" <<'PY'
import json, sys
with open(sys.argv[1], "w", encoding="utf-8") as f:
    json.dump({"ops": [{} for _ in range(501)]}, f)
PY
"$PY" "$PROBE" http --method POST --url "$BASE/v1/ops" --token-file "$TOK_A" \
  --body-file "$TMP/body-too-many.json" --expect-status 400 --expect-code too_many_ops \
  --out "$ART/probe-400-too-many.json" >/dev/null || fail "400 too_many_ops"
ok "400 too_many_ops: 501 операция отклонена"

CUR_STEP="offline-outbox"
mkdir -p "$LIB_A/$(dirname "$OFF_PATH")"
cp "$TMP/fixtures/offline-add.flac" "$LIB_A/$OFF_PATH"
stop_pid "$SERVER_PID"
SERVER_PID=""
ok "основной сервер остановлен для проверки офлайн-outbox"
set +e
"$PY" "$CLIENT" sync --server "$BASE" --token-file "$TOK_A" --library "$LIB_A" --state-dir "$STATE_A" --device-id linux-a \
  >/dev/null 2>"$ART/client-A-offline.log"
OFFLINE_RC=$?
set -e
[ "$OFFLINE_RC" -eq 3 ] || fail "офлайн sync вернул $OFFLINE_RC вместо 3"
py_assert "офлайн: сервер недоступен -> op add нового локального файла в outbox, код 3, состояние сохранено" \
  - "$ART/client-A-offline.log" "$STATE_A/state.json" "$OFF_ID" <<'PY'
import json, sys
events = [json.loads(l) for l in open(sys.argv[1], encoding="utf-8") if l.strip()]
offid = sys.argv[3]
assert any(e.get("event") == "offline_detected" for e in events)
assert any(e.get("event") == "sync_offline_queued" for e in events)
assert not any(e.get("event") == "push_batch_ok" for e in events)
state = json.load(open(sys.argv[2], encoding="utf-8"))
outbox = state["outbox"]
assert len(outbox) == 1, outbox
assert outbox[0]["track_id"] == offid and "add" in outbox[0]["set"], outbox[0]
assert state["last_sync"]["status"] == "offline", state["last_sync"]
PY

start_main_server || fail "ponify-syncd не перезапустился"
ok "основной сервер перезапущен на том же порту/БД (127.0.0.1:$PORT)"

CUR_STEP="client-A-online-after-offline"
run_client_expect 0 "$ART/client-A-online.log" sync \
  --server "$BASE" --token-file "$TOK_A" --library "$LIB_A" --state-dir "$STATE_A" --device-id linux-a
"$PY" "$PROBE" http --url "$BASE/v1/snapshot?include_deleted=1" --token-file "$TOK_A" \
  --expect-status 200 --save-json "$ART/snapshot-after-offline.json" --out "$ART/probe-snapshot-offline.json" >/dev/null \
  || fail "GET snapshot after offline"
py_assert "офлайн-outbox доставлен после старта сервера: add accepted, outbox пуст, трек на сервере" \
  - "$ART/client-A-online.log" "$STATE_A/state.json" "$ART/snapshot-after-offline.json" "$OFF_ID" "$OFF_PATH" "$OFF_SHA" <<'PY'
import json, sys
logp, statep, snapp, offid, offpath, offsha = sys.argv[1:7]
events = [json.loads(l) for l in open(logp, encoding="utf-8") if l.strip()]
push = [e for e in events if e.get("event") == "push_batch_ok"]
assert push and sum(e.get("accepted", 0) for e in push) == 1, push
assert any((e.get("actions") or {}).get("add") == 1 for e in push), push
state = json.load(open(statep, encoding="utf-8"))
assert state["outbox"] == [] and state["last_sync"]["status"] == "ok"
assert state["tracks"][offid]["path"] == offpath and state["tracks"][offid]["sha256"] == offsha
snap = json.load(open(snapp, encoding="utf-8"))
tr = next(t for t in snap["tracks"] if t["id"] == offid)
assert tr["deleted"] is False and tr["path"] == offpath and tr["sha256"] == offsha
PY
check_playlists "A playlists после офлайн-add: liked 24, top 5, wanted=1 (Y)" \
  "$META" "$LIB_A" "$STATE_A/playlists" 24 5 1

log "E2E Ponify: сценарий 7 — 429 Retry-After на сервере с малыми лимитами"
CUR_STEP="rate-limit"
stop_pid "$SERVER_PID"
SERVER_PID=""
"$SYNCD" backup "$TMP/db-rate.db" --db "$DB" >/dev/null 2>>"$ART/server-cli.log" || fail "backup БД для rate-limit сервера"
"$SYNCD" token add rl-device --db "$TMP/db-rate.db" > "$TOK_DIR/rl-device.token" 2>>"$ART/server-cli.log" || fail "token add rl-device"
chmod 600 "$TOK_DIR/rl-device.token"
TOK_RL="$TOK_DIR/rl-device.token"
RATE_PORT="$(free_port)"
RATE_BASE="http://127.0.0.1:$RATE_PORT"
start_rate_server || fail "rate-limit сервер не поднялся"
RL_START_MS="$(date +%s%3N)"
run_client_expect 0 "$ART/client-RL-sync1.log" sync \
  --server "$RATE_BASE" --token-file "$TOK_RL" --library "$TMP/library-RL" --state-dir "$TMP/state-RL" --device-id rl-device
RL_END_MS="$(date +%s%3N)"
RL_ELAPSED_MS=$(( RL_END_MS - RL_START_MS ))
py_assert "429: клиент уважает Retry-After (ip+device bucket), ждёт и завершает синк успешно" \
  - "$ART/client-RL-sync1.log" "$TMP/state-RL/state.json" "$ART/rate-server.log" "$RL_ELAPSED_MS" <<'PY'
import json, sys
logp, statep, serverlog, elapsed_ms = sys.argv[1], sys.argv[2], sys.argv[3], int(sys.argv[4])
events = [json.loads(l) for l in open(logp, encoding="utf-8") if l.strip()]
limited = [e for e in events if e.get("event") == "rate_limited"]
waited = [e for e in events if e.get("event") == "rate_limit_waited"]
assert len(limited) >= 2 and len(waited) >= 2, (len(limited), len(waited))
for e in limited:
    assert int(e.get("retry_after") or 0) >= 1, e
    assert str(e.get("ratelimit_remaining")) == "0", e
    assert str(e.get("ratelimit_limit")) == "30", e
for e in waited:
    assert float(e.get("waited_s") or 0) >= float(e.get("retry_after") or 0), e
state = json.load(open(statep, encoding="utf-8"))
assert state["stats"]["rate_limited"] >= 2, state["stats"]
assert state["last_sync"]["status"] == "ok" and len(state["tracks"]) == 27, (state["last_sync"], len(state["tracks"]))
assert state["snapshot_info"]["query"] == "include_deleted=1"
assert any(tr["deleted"] for tr in state["tracks"].values())
assert elapsed_ms >= 2000, elapsed_ms
srv = [json.loads(l) for l in open(serverlog, encoding="utf-8") if l.strip().startswith("{")]
rl_events = [e for e in srv if e.get("msg") == "rate_limited"]
scopes = {e.get("scope") for e in rl_events}
assert {"ip", "device"} <= scopes, scopes
http429 = [e for e in srv if e.get("msg") == "http_request" and e.get("status") == 429]
assert len(http429) >= 2, len(http429)
PY
stop_pid "$RATE_PID"
RATE_PID=""

log "E2E Ponify: сценарий 8 — сводка HTTP, проверка секретов, отчёт"
CUR_STEP="artifacts"
"$PY" - "$ART" <<'PY'
import json, sys
from collections import Counter
from pathlib import Path
art = Path(sys.argv[1])
summary = {"servers": {}, "clients": {}, "rate_limited": {"ip": 0, "device": 0}}
for name, fname in (("main", "server.log"), ("rate", "rate-server.log")):
    path = art / fname
    if not path.exists():
        continue
    reqs = Counter()
    limited = Counter()
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            continue
        if event.get("msg") == "http_request":
            reqs[(event.get("method"), event.get("path"), event.get("status"))] += 1
        if event.get("msg") == "rate_limited":
            limited[event.get("scope")] += 1
    summary["servers"][name] = {
        "requests": [
            {"method": k[0], "path": k[1], "status": k[2], "count": v}
            for k, v in sorted(reqs.items(), key=lambda kv: (str(kv[0][1]), str(kv[0][0]), str(kv[0][2])))
        ],
        "rate_limited": dict(limited),
    }
    for scope, count in limited.items():
        if scope in summary["rate_limited"]:
            summary["rate_limited"][scope] += count
for log_path in sorted(art.glob("client-*.log")):
    reqs = Counter()
    events_count = 0
    for line in log_path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line:
            continue
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            continue
        events_count += 1
        if event.get("event") == "http_request":
            reqs[(event.get("method"), event.get("path"), event.get("status"))] += 1
    summary["clients"][log_path.name] = {
        "events": events_count,
        "requests": [
            {"method": k[0], "path": k[1], "status": k[2], "count": v}
            for k, v in sorted(reqs.items(), key=lambda kv: (str(kv[0][1]), str(kv[0][0]), str(kv[0][2])))
        ],
    }
(art / "http-summary.json").write_text(json.dumps(summary, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
PY
ok "http-summary.json собран из серверных и клиентских логов"

CUR_STEP="security-scan"
if ! "$PY" - "$ART" "$TOK_DIR" <<'PY'
import json, re, sys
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
    ("password", re.compile(rb"password", re.I)),
    ("cookie", re.compile(rb"cookie", re.I)),
    ("client_secret", re.compile(rb"client_secret", re.I)),
]
files_scanned = 0
hits = []
token_files_in_art = []
for path in sorted(art.rglob("*")):
    if not path.is_file():
        continue
    files_scanned += 1
    if path.suffix == ".token":
        token_files_in_art.append(str(path.relative_to(art)))
    data = path.read_bytes()
    for idx, token in enumerate(tokens):
        if token.encode("utf-8") in data:
            hits.append({"file": str(path.relative_to(art)), "kind": f"token_value[{idx}]"})
    for name, pattern in forbidden:
        if pattern.search(data):
            hits.append({"file": str(path.relative_to(art)), "kind": name})
result = {
    "ok": not hits and mode_ok and not token_files_in_art,
    "final": True,
    "files_scanned": files_scanned,
    "tokens_checked": len(tokens),
    "token_files_mode_600": mode_ok,
    "token_files_in_artifacts": token_files_in_art,
    "findings_count": len(hits),
    "findings": hits,
}
(art / "security-scan.json").write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
if not result["ok"]:
    print(json.dumps(result, ensure_ascii=False, indent=2), file=sys.stderr)
    sys.exit(1)
PY
then
  fail "финальная проверка секретов не пройдена (см. security-scan.json)"
fi
ok "финальная проверка секретов: токенов, заголовков авторизации, паролей и куки в артефактах нет; token-файлы 0600"

CUR_STEP="report"
DURATION=$(( SECONDS - START_SECONDS ))
set +e
"$PY" - "$ART" "$DURATION" "$TMP" "$TOK_DIR" <<'PY'
import json, re, sys
from pathlib import Path
art = Path(sys.argv[1])
duration = int(sys.argv[2])
tmp_note = sys.argv[3]
tok_dir = Path(sys.argv[4])
checks = []
for line in (art / "checks.tsv").read_text(encoding="utf-8").splitlines():
    parts = line.split("\t")
    if len(parts) >= 2:
        checks.append((parts[0], parts[1], parts[-1] if len(parts) > 2 else ""))
passed = sum(1 for c in checks if c[0] == "PASS")
failed = sum(1 for c in checks if c[0] == "FAIL")
files = sorted(p.name for p in art.iterdir() if p.is_file())
lines = []
lines.append("# Отчёт E2E-прогона Ponify")
lines.append("")
lines.append(f"- Дата: {__import__('datetime').datetime.now().strftime('%Y-%m-%d %H:%M:%S')}")
lines.append(f"- Длительность: {duration} с")
lines.append(f"- Итог: {'PASS' if failed == 0 else 'FAIL'} (проверок PASS={passed}, FAIL={failed})")
lines.append("- Окружение: Go 1.27, Python 3 stdlib, ffmpeg/ffprobe/flac; только loopback 127.0.0.1; внешняя сеть не использовалась; GOCACHE в tmp.")
lines.append(f"- Временный каталог: {tmp_note} (удаляется при успешном завершении; KEEP_TMP=1 оставляет)")
lines.append("")
lines.append("## Что покрыто")
lines.append("")
lines.append("- Сборка `server/ponify-syncd` и `fetcher/ponify-fetcher` из исходников в tmp (`GOCACHE=$TMP/gocache`).")
lines.append("- Каталог-фикстура: 20 liked-only треков (FLAC) + 5 top-треков (Opus) из `catalog.jsonl` с сохранением полей/алиасов; `import-catalog` дважды (accepted=25/duplicates=0, затем accepted=0/duplicates=25); `verify_audio.py` на FLAC и Opus.")
lines.append("- `/healthz`: `version=0.4.0`, `protocol=2`, features `album_completion`, `artwork`, `lyrics`, `synced_lyrics`.")
lines.append("- Клиент A (`linux-a`): первый синк строго `GET /v1/snapshot?include_deleted=1`, 25 update-ops (path/format/size_bytes/sha256/duration_ms), повторная отправка op -> `duplicates`; повторный синк без ops; M3U `liked_newest`/`liked_oldest`/`top_2026` с абсолютными существующими путями, `missing.m3u8` сверен с `wanted.json` (абсолютные ожидаемые пути), `wanted.json` с относительными путями/причинами.")
lines.append("- Клиент B (`android-b`, пустая библиотека): первый синк с `include_deleted=1`, 25 треков в состоянии, `wanted=25`, пустые M3U.")
lines.append("- Докачка: API add нового трека с `source.type=http` на локальный mock HTTP; реальный прогон `ponify-fetcher sync --server ... --only ...` (state `done`, файл в `library-B`, теги/ISRC записаны, sha256 протегированного файла/format/duration проверены); B синк -> update с `path/sha256/size_bytes`; A синк увидел трек и update от B.")
lines.append("- Tombstone/trash/restore: удаление локального файла X -> delete-op/tombstone; явный delete Y через клиент; B переносит Y в `<state_dir>/trash/<track_id>/<имя>` вне библиотеки, повторный скан не создаёт add (tombstone-защита, trash не сканируется); серверный снимок: `include_deleted=0` -> 24 active, `include_deleted=1` -> 26 с 2 tombstone; свежий клиент C с файлами X и Y на диске и пустым состоянием после `include_deleted=1` переносит оба файла в trash и не воскрешает; restore Y через A -> B возвращает файл из trash и активирует трек (у A Y в wanted).")
lines.append("- Ошибки/лимиты: 401 без/битый токен (и клиентский sync -> код 2, `auth_error`, без ретраев), 403 `token_revoked` (включая клиентский sync -> код 2), 403 `device_mismatch`, 400 `invalid_op` с атомарностью батча (seq и снимок не изменились), 413 `payload_too_large` (>1 MiB: Content-Length с полным телом и chunked через `http.client`, `Connection: close`, по 3 повтора; ретрай только при обрыве соединения как страховка — детали в `probe-413-big.json`), 400 `too_many_ops` (>500), 429 на сервере с `--rate-limit-*-per-min 30 --rate-limit-*-burst 1` (ip и device bucket, клиент ждёт `Retry-After` и успешно завершает синк).")
lines.append("- Офлайн-outbox: сервер остановлен -> A синк возвращает 3 и кладёт add в outbox; после рестарта сервера outbox доставлен, трек появился на сервере.")
lines.append("- Безопасность/логи: финальная проверка `server.log`, `rate-server.log`, клиентских логов, `fetcher-B.log`, mock HTTP лога и артефактов на токены, заголовки авторизации, пароли и куки записана в `checks.tsv`/`security-scan.json`; token-файлы 0600; `report.md` сформирован после проверки.")
lines.append("")
lines.append("## Ограничения и наблюдения")
lines.append("")
lines.append("- `scripts/e2e_client.py` — минимальный тестовый клиент на Python stdlib (не продакшн-приложение): HLC observe(remote_ts) при pull/apply и offset с учётом RTT/2 используются, но полевой LWW по тройке `(ts, device_id, op_id)` не реализован — ops применяются последовательно в порядке `seq` от сервера (сервер — источник истины); локальный state — JSON-файл, а не SQLite.")
lines.append("- Серверный access-лог `http_request` пишет `path` без query-строки, поэтому первичный `include_deleted=1` подтверждается клиентским логом (`http_request path=/v1/snapshot?include_deleted=1`) и полем `snapshot_info.query` в состоянии клиента (а также счётчиком `snapshots`).")
lines.append("- Для нового HTTP-трека API add намеренно не задаёт `path/sha256/size_bytes`: их добавляет клиент B после реальной докачки fetcher'ом (проверка update-цикла B). Fetcher проверяет длительность/формат/flac -t/ffmpeg-декод; sha256/size проверены после скачивания.")
lines.append("- GUI/Linux-плеер, `playerctl`, `grim`, Android-эмулятор и реальный VDS в этот E2E не входят; внешние источники (torrent/youtube/soulseek) не использовались.")
lines.append("- В рамках прогона исходники `server/` и `fetcher/` не изменялись; коммиты не создавались.")
lines.append("- Баги в `server/`/`fetcher/` не обнаружены; замечание только к полноте access-лога (нет query-строки).")
lines.append("- Клиентские сценарии split-413/quarantine/pagination отдельно не добавлены (серверные 400/413 проверены probe'ом; защита клиента от отсутствия прогресса реализована).")
lines.append("")
lines.append("## Проверки")
lines.append("")
for status, step, detail in checks:
    suffix = f" — {detail}" if detail else ""
    lines.append(f"- [{status}] `{step}`{suffix}")
lines.append("")
lines.append("## Артефакты")
lines.append("")
for name in files:
    lines.append(f"- `{name}`")
lines.append("- `report.md`")
lines.append("")
text = "\n".join(lines) + "\n"
# Отчёт формируется после финального скана; дополнительно проверяем сам текст до записи.
tokens = [p.read_text(encoding="utf-8").strip() for p in sorted(tok_dir.glob("*.token"))]
tokens = [t for t in tokens if t]
forbidden = [
    ("authorization", re.compile(r"authorization", re.I)),
    ("bearer-header", re.compile(r"bearer\s+[A-Za-z0-9._~+/=-]{8,}", re.I)),
    ("password", re.compile(r"password", re.I)),
    ("cookie", re.compile(r"cookie", re.I)),
    ("client_secret", re.compile(r"client_secret", re.I)),
]
text_hits = []
for idx, token in enumerate(tokens):
    if token in text:
        text_hits.append(f"token_value[{idx}]")
for name, pattern in forbidden:
    if pattern.search(text):
        text_hits.append(name)
if text_hits:
    print(json.dumps({"ok": False, "report_text_hits": text_hits}, ensure_ascii=False), file=sys.stderr)
    sys.exit(1)
(art / "report.md").write_text(text, encoding="utf-8")
print(f"PASS={passed} FAIL={failed}")
if failed:
    sys.exit(1)
PY
REPORT_RC=$?
set -e
if [ "$REPORT_RC" -ne 0 ]; then
  fail "самопроверка или генерация report.md не пройдена (код $REPORT_RC)"
fi

TOTAL_CHECKS="$(grep -c '^PASS' "$CHECKS" || true)"
DURATION=$(( SECONDS - START_SECONDS ))
CUR_STEP="done"
log "E2E Ponify: УСПЕХ за ${DURATION}s, проверок PASS=${TOTAL_CHECKS}; артефакты: artifacts/e2e-$TS-$$"
exit 0
