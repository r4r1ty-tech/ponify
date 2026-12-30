#!/usr/bin/env python3
"""Тестовый клиент синхронизации Ponify (только stdlib) для scripts/e2e.sh.

Это не продакшн-клиент, а минимальный эталон для герметичного E2E:
  * state JSON на устройство (cursor, tracks с tombstone, local_tracks, outbox);
  * скан библиотеки через ffprobe (ISRC/длительность/формат) + sha256/size/mtime;
  * diff -> ops add/update/delete (tombstone-защита: известный tombstone не воскрешается);
  * push POST /v1/ops батчами <=500/<=1 MiB с идемпотентными op_id и HLC ts;
  * pull: первый синк строго GET /v1/snapshot?include_deleted=1, далее GET /v1/ops?since=cursor;
  * 429 -> ожидание Retry-After + jitter; 401/403 -> без ретраев; 400/413 -> quarantine/split;
  * tombstone -> перенос файла в <state_dir>/trash/<track_id>/<имя> (вне библиотеки);
  * restore -> возврат из trash; M3U liked_newest/liked_oldest/top_2026 с абсолютными путями;
  * wanted.json / missing.m3u8 для недостающих активных треков;
  * офлайн: ops копятся в outbox, синк возвращает код 3, позже доставляются.

Секреты (bearer-токен) читаются только из --token-file и никогда не логируются.
Логи — JSON-строки в stderr.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import random
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import unicodedata
import urllib.error
import urllib.request
import uuid
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

CLIENT_VERSION = "ponify-e2e-client/1"
AUDIO_EXTS = {
    ".flac", ".opus", ".ogg", ".oga", ".mp3", ".m4a", ".aac",
    ".wav", ".aiff", ".aif", ".wv", ".ape", ".alac",
}
DESIRED_UPDATE_FIELDS = ["path", "format", "size_bytes", "sha256", "duration_ms"]
MAX_BATCH_OPS = 500
MAX_BATCH_BYTES = 1048576
MAX_429_RETRIES = 12
SENSITIVE_KEY_PARTS = ("authorization", "token", "password", "secret", "cookie")


def now_iso() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def sanitize_log_value(value: Any) -> Any:
    if isinstance(value, dict):
        out: dict[str, Any] = {}
        for key, val in value.items():
            if any(part in str(key).lower() for part in SENSITIVE_KEY_PARTS):
                out[key] = "<скрыто>"
            else:
                out[key] = sanitize_log_value(val)
        return out
    if isinstance(value, list):
        return [sanitize_log_value(item) for item in value]
    if isinstance(value, str) and len(value) > 2000:
        return value[:2000] + "…"
    return value


def log_event(event: str, level: str = "info", **fields: Any) -> None:
    record: dict[str, Any] = {
        "ts": now_iso(),
        "level": level,
        "event": event,
        "client": CLIENT_VERSION,
    }
    record.update(sanitize_log_value(fields))
    print(json.dumps(record, ensure_ascii=False, separators=(",", ":")), file=sys.stderr, flush=True)


class AuthError(Exception):
    def __init__(self, status: int, code: str, path: str):
        super().__init__(f"HTTP {status} {code}")
        self.status = status
        self.code = code
        self.path = path


class OfflineError(Exception):
    pass


class ApiError(Exception):
    def __init__(self, status: int, code: str, message: str = ""):
        super().__init__(f"HTTP {status} {code}: {message}")
        self.status = status
        self.code = code
        self.message = message


class TokenError(Exception):
    pass


def utc_ms_to_ts(ms: int) -> str:
    dt = datetime.fromtimestamp(ms / 1000.0, tz=timezone.utc)
    return dt.strftime("%Y-%m-%dT%H:%M:%S.") + f"{ms % 1000:03d}Z"


def parse_ts_ms(value: str | None) -> int:
    if not value:
        return 0
    try:
        dt = datetime.strptime(value, "%Y-%m-%dT%H:%M:%S.%fZ").replace(tzinfo=timezone.utc)
        return int(dt.timestamp() * 1000)
    except ValueError:
        return 0


def normalize_track(raw: dict[str, Any]) -> dict[str, Any]:
    out = dict(raw)
    out["id"] = str(out.get("id") or "")
    for key in ("isrc", "title", "album", "album_artist", "release_date", "label",
                "path", "format", "sha256", "added_at", "deleted_at", "updated_at", "updated_by"):
        out.setdefault(key, None)
    for key in ("duration_ms", "track_no", "disc_no", "size_bytes", "top_rank"):
        out.setdefault(key, None)
    out.setdefault("artists", [])
    out.setdefault("contexts", [])
    out.setdefault("aliases", [])
    out.setdefault("alt_sources", [])
    out.setdefault("ids", {})
    out.setdefault("source", None)
    out.setdefault("album_completion", None)
    out.setdefault("artwork_url", None)
    out.setdefault("lyrics", None)
    out.setdefault("synced_lyrics", None)
    out["deleted"] = bool(out.get("deleted", False))
    for key in ("artists", "contexts", "aliases", "alt_sources"):
        if not isinstance(out.get(key), list):
            out[key] = []
    if not isinstance(out.get("ids"), dict):
        out["ids"] = {}
    return out


class Api:
    def __init__(self, base_url: str, token: str, state: dict[str, Any]):
        self.base = base_url.rstrip("/")
        self.token = token
        self.state = state
        self.timeout = 20.0

    def request(self, method: str, path: str, body: Any = None, auth: bool = True) -> tuple[int, Any, bytes]:
        url = self.base + path
        headers = {"Accept": "application/json", "User-Agent": "ponify-e2e-client/1"}
        data = None
        if body is not None:
            data = json.dumps(body, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
            headers["Content-Type"] = "application/json"
        if auth and self.token:
            headers["Authorization"] = f"Bearer {self.token}"
        attempt = 0
        while True:
            attempt += 1
            started = time.monotonic()
            try:
                req = urllib.request.Request(url, data=data, headers=headers, method=method)
                with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                    status = resp.status
                    resp_headers = resp.headers
                    raw = resp.read()
            except urllib.error.HTTPError as exc:
                status = exc.code
                resp_headers = exc.headers
                raw = exc.read()
            except (urllib.error.URLError, TimeoutError, socket.timeout, ConnectionError, OSError) as exc:
                log_event(
                    "http_error", level="warn", method=method, path=path,
                    error=type(exc).__name__, duration_ms=round((time.monotonic() - started) * 1000, 1),
                )
                raise OfflineError(type(exc).__name__) from exc
            duration_ms = round((time.monotonic() - started) * 1000, 1)
            stats = self.state.setdefault("stats", {})
            stats["requests"] = int(stats.get("requests", 0)) + 1
            log_event("http_request", method=method, path=path, status=status,
                      duration_ms=duration_ms, attempt=attempt)
            if status == 429:
                retry_after_raw = resp_headers.get("Retry-After") or "1"
                try:
                    retry_after = max(1, int(retry_after_raw))
                except ValueError:
                    retry_after = 1
                limit = resp_headers.get("X-RateLimit-Limit")
                remaining = resp_headers.get("X-RateLimit-Remaining")
                stats["rate_limited"] = int(stats.get("rate_limited", 0)) + 1
                stats["last_retry_after"] = retry_after
                log_event(
                    "rate_limited", level="warn", method=method, path=path,
                    retry_after=retry_after, ratelimit_limit=limit,
                    ratelimit_remaining=remaining, attempt=attempt,
                )
                if attempt >= MAX_429_RETRIES:
                    raise ApiError(429, "rate_limited", "too many 429 retries")
                wait_s = retry_after + random.uniform(0.1, 0.25)
                time.sleep(wait_s)
                log_event("rate_limit_waited", method=method, path=path, retry_after=retry_after,
                          waited_s=round(wait_s, 3))
                continue
            payload: Any = None
            if raw:
                try:
                    payload = json.loads(raw.decode("utf-8"))
                except (UnicodeDecodeError, json.JSONDecodeError):
                    payload = None
            if status in (401, 403):
                code = "unauthorized"
                if isinstance(payload, dict) and isinstance(payload.get("error"), dict):
                    code = str(payload["error"].get("code") or code)
                raise AuthError(status, code, path)
            return status, payload, raw


def payload_error_code(payload: Any) -> str:
    if isinstance(payload, dict) and isinstance(payload.get("error"), dict):
        return str(payload["error"].get("code") or "")
    return ""


def load_token(path: str) -> str:
    try:
        token = Path(path).read_text(encoding="utf-8").strip()
    except OSError as exc:
        raise TokenError(f"не удалось прочитать token-file: {exc}") from exc
    if not token:
        raise TokenError("пустой token-file")
    return token


def default_state() -> dict[str, Any]:
    return {
        "version": 1,
        "device_id": None,
        "server": None,
        "cursor": None,
        "last_ts": None,
        "offset_ms": 0,
        "tracks": {},
        "local_tracks": {},
        "outbox": [],
        "quarantine": [],
        "trash": {},
        "snapshot_info": None,
        "health": None,
        "last_sync": None,
        "stats": {
            "requests": 0,
            "rate_limited": 0,
            "snapshots": 0,
            "ops_pulls": 0,
            "push_batches": 0,
            "ops_accepted": 0,
            "ops_duplicates": 0,
            "outbox_enqueued": 0,
        },
    }


def load_state(state_dir: Path, device_id: str | None) -> dict[str, Any]:
    state_dir.mkdir(parents=True, exist_ok=True)
    state_path = state_dir / "state.json"
    state = default_state()
    if state_path.exists():
        loaded = json.loads(state_path.read_text(encoding="utf-8"))
        for key, value in loaded.items():
            state[key] = value
        for key, value in default_state().items():
            state.setdefault(key, value)
        for key, value in default_state()["stats"].items():
            state["stats"].setdefault(key, value)
    if device_id:
        state["device_id"] = device_id
    state["device_id"] = state.get("device_id") or "e2e-device"
    return state


def save_state(state: dict[str, Any], state_dir: Path) -> None:
    state_dir.mkdir(parents=True, exist_ok=True)
    state["saved_at"] = now_iso()
    data = json.dumps(state, ensure_ascii=False, indent=2, sort_keys=True) + "\n"
    fd, tmp_name = tempfile.mkstemp(prefix=".state-", suffix=".tmp", dir=state_dir)
    try:
        os.fchmod(fd, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            handle.write(data)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(tmp_name, state_dir / "state.json")
    except BaseException:
        try:
            os.unlink(tmp_name)
        except OSError:
            pass
        raise


def observe_ts(state: dict[str, Any], remote_ts: str | None) -> None:
    """HLC observe: last_ts = max(last_ts, observed remote ts) при pull/apply."""
    ms = parse_ts_ms(remote_ts)
    if ms <= 0:
        return
    last_ms = parse_ts_ms(state.get("last_ts"))
    if ms > last_ms:
        state["last_ts"] = utc_ms_to_ts(ms)


def next_ts(state: dict[str, Any]) -> str:
    offset = int(state.get("offset_ms") or 0)
    now_ms = int(time.time() * 1000) + offset
    last_ms = parse_ts_ms(state.get("last_ts"))
    ts_ms = max(now_ms, last_ms + 1)
    ts = utc_ms_to_ts(ts_ms)
    state["last_ts"] = ts
    return ts


def collect_pending_paths(state: dict[str, Any]) -> set[str]:
    return {op.get("track_id", "") for op in state.get("outbox", [])}


def find_pending(state: dict[str, Any], tid: str, action: str, fields: dict[str, Any] | None = None) -> bool:
    for op in state.get("outbox", []):
        if op.get("track_id") != tid:
            continue
        set_obj = op.get("set") or {}
        if action == "add" and "add" in set_obj:
            if fields is None or set_obj["add"] == fields:
                return True
        elif action == "update" and "update" in set_obj:
            if fields is None or set_obj["update"] == fields:
                return True
        elif action == "delete" and set_obj.get("deleted") is True:
            return True
        elif action == "restore" and set_obj.get("restore") is True:
            return True
    return False


def enqueue_op(state: dict[str, Any], tid: str, set_obj: dict[str, Any]) -> bool:
    action = "delete" if set_obj.get("deleted") is True else (
        "restore" if set_obj.get("restore") is True else next(iter(set_obj))
    )
    fields = set_obj.get(action) if isinstance(set_obj.get(action), dict) else None
    # add дедуплицируем по действию: added_at пересчитывается при каждом скане,
    # и повторный офлайн/онлайн-скан не должен плодить второй add.
    if find_pending(state, tid, action, None if action == "add" else fields):
        log_event("outbox_dedup", track_id=tid, action=action)
        return False
    ts = next_ts(state)
    op_id = f"op-{state['device_id']}-{uuid.uuid4().hex[:20]}"
    op = {"op_id": op_id, "track_id": tid, "ts": ts, "set": set_obj}
    state["outbox"].append(op)
    state["stats"]["outbox_enqueued"] = int(state["stats"].get("outbox_enqueued", 0)) + 1
    log_event("outbox_enqueued", op_id=op_id, track_id=tid, action=action,
              fields=sorted(fields.keys()) if fields else [])
    return True


def apply_op(state: dict[str, Any], op: dict[str, Any]) -> None:
    tracks = state["tracks"]
    tid = str(op.get("track_id") or "")
    set_obj = op.get("set") or {}
    if not tid:
        return
    observe_ts(state, op.get("ts"))
    tr = tracks.get(tid)
    if tr is None:
        tr = normalize_track({"id": tid})
    if "add" in set_obj and isinstance(set_obj["add"], dict):
        tr.update(set_obj["add"])
        tr["deleted"] = False
        tr["deleted_at"] = None
    elif "update" in set_obj and isinstance(set_obj["update"], dict):
        tr.update(set_obj["update"])
    elif set_obj.get("deleted") is True:
        tr["deleted"] = True
        tr["deleted_at"] = set_obj.get("deleted_at") or op.get("ts")
    elif set_obj.get("restore") is True:
        tr["deleted"] = False
        tr["deleted_at"] = None
    else:
        log_event("apply_op_unknown_set", level="warn", track_id=tid)
        return
    tr["updated_at"] = op.get("ts") or tr.get("updated_at")
    tr["updated_by"] = op.get("device_id") or tr.get("updated_by")
    tracks[tid] = normalize_track(tr)


def check_health(api: Api, state: dict[str, Any]) -> None:
    status, payload, _ = api.request("GET", "/healthz", auth=False)
    if status != 200 or not isinstance(payload, dict) or payload.get("status") != "ok":
        raise ApiError(status, payload_error_code(payload) or "bad_health", "healthz")
    health = {
        "status": payload.get("status"),
        "version": payload.get("version"),
        "protocol": int(payload.get("protocol", 1)),
        "features": payload.get("features") or [],
        "max_seq": payload.get("max_seq"),
    }
    state["health"] = health
    log_event("health_ok", **health)


def sync_server_time(api: Api, state: dict[str, Any]) -> None:
    t0_ms = time.time() * 1000.0
    status, payload, _ = api.request("GET", "/v1/time", auth=False)
    t1_ms = time.time() * 1000.0
    if status != 200 or not isinstance(payload, dict) or "unix_ms" not in payload:
        raise ApiError(status, payload_error_code(payload) or "bad_time", "time")
    server_ms = int(payload["unix_ms"])
    # Оценка offset по середине RTT: серверное время соответствует примерно (t0+t1)/2.
    rtt_ms = max(0.0, t1_ms - t0_ms)
    offset_ms = int(round(server_ms - (t0_ms + t1_ms) / 2.0))
    state["offset_ms"] = offset_ms
    state["last_rtt_ms"] = round(rtt_ms, 2)
    log_event("time_synced", offset_ms=offset_ms, rtt_ms=round(rtt_ms, 2))


def pull(state: dict[str, Any], api: Api) -> None:
    if state.get("cursor") is None:
        status, payload, _ = api.request("GET", "/v1/snapshot?include_deleted=1")
        if status != 200 or not isinstance(payload, dict) or "tracks" not in payload or "seq" not in payload:
            raise ApiError(status, payload_error_code(payload) or "bad_snapshot", "snapshot")
        tracks: dict[str, dict[str, Any]] = {}
        for raw_track in payload.get("tracks") or []:
            if isinstance(raw_track, dict) and raw_track.get("id"):
                ntr = normalize_track(raw_track)
                observe_ts(state, ntr.get("updated_at"))
                tracks[ntr["id"]] = ntr
        state["tracks"] = tracks
        state["cursor"] = int(payload["seq"])
        state["stats"]["snapshots"] = int(state["stats"].get("snapshots", 0)) + 1
        tombstones = sum(1 for tr in tracks.values() if tr.get("deleted"))
        state["snapshot_info"] = {
            "query": "include_deleted=1",
            "seq": state["cursor"],
            "tracks": len(tracks),
            "tombstones": tombstones,
        }
        log_event("snapshot_loaded", seq=state["cursor"], tracks=len(tracks),
                  tombstones=tombstones, include_deleted=True)
    while True:
        since = int(state["cursor"])
        status, payload, _ = api.request("GET", f"/v1/ops?since={since}&limit=500")
        if status != 200 or not isinstance(payload, dict):
            raise ApiError(status, payload_error_code(payload) or "bad_ops", "ops")
        ops = payload.get("ops") or []
        if not isinstance(ops, list):
            raise ApiError(200, "invalid_response", "GET /v1/ops: ops is not a list")
        for op in ops:
            if isinstance(op, dict):
                observe_ts(state, op.get("ts"))
                apply_op(state, op)
        next_seq = int(payload.get("next_seq", since))
        has_more = bool(payload.get("has_more", False))
        if has_more and next_seq <= since:
            raise ApiError(200, "no_progress",
                           f"GET /v1/ops since={since}: has_more=true without cursor advance")
        state["cursor"] = next_seq
        state["stats"]["ops_pulls"] = int(state["stats"].get("ops_pulls", 0)) + len(ops)
        log_event("ops_pulled", since=since, ops=len(ops), next_seq=next_seq, has_more=has_more)
        if not has_more:
            break


def safe_join(root: Path, rel_path: str) -> Path:
    if not isinstance(rel_path, str) or not rel_path:
        raise ValueError("пустой путь")
    normalized = unicodedata.normalize("NFC", rel_path)
    if normalized != rel_path:
        rel_path = normalized
    if len(rel_path.encode("utf-8")) > 1024:
        raise ValueError("путь длиннее 1024 байт")
    if rel_path.startswith("/") or rel_path.endswith("/") or "\\" in rel_path:
        raise ValueError("путь не относительный POSIX")
    for char in rel_path:
        if ord(char) < 0x20 or ord(char) == 0x7F:
            raise ValueError("управляющий символ в пути")
    segments = rel_path.split("/")
    for seg in segments:
        if seg in ("", ".", "..") or len(seg.encode("utf-8")) > 255:
            raise ValueError("некорректный сегмент пути")
    root_resolved = root.resolve()
    dest = root_resolved.joinpath(*segments)
    if not dest.resolve(strict=False).is_relative_to(root_resolved):
        raise ValueError("путь выходит за пределы библиотеки")
    return dest


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        while True:
            chunk = handle.read(1024 * 1024)
            if not chunk:
                break
            digest.update(chunk)
    return digest.hexdigest()


def codec_to_format(codec: str) -> str:
    c = (codec or "").lower()
    if c.startswith("pcm"):
        return "wav"
    return {
        "flac": "flac",
        "opus": "opus",
        "vorbis": "vorbis",
        "mp3": "mp3",
        "aac": "aac",
        "alac": "alac",
        "wavpack": "wavpack",
        "ape": "ape",
        "aiff": "aiff",
    }.get(c, c or "unknown")


def extract_isrc(tags: dict[str, str]) -> str | None:
    for key, value in tags.items():
        if key.lower().replace("-", "").replace("_", "") == "isrc" and value:
            candidate = str(value).strip().upper()
            if re.fullmatch(r"[A-Z0-9]{12}", candidate):
                return candidate
            return None
    return None


def probe_audio(path: Path) -> dict[str, Any]:
    command = [
        "ffprobe", "-v", "error", "-print_format", "json",
        "-show_format", "-show_streams", str(path),
    ]
    completed = subprocess.run(command, capture_output=True, text=True, timeout=60, check=False)
    if completed.returncode != 0:
        raise RuntimeError(f"ffprobe не смог разобрать файл: {completed.stderr.strip()[:200]}")
    payload = json.loads(completed.stdout)
    streams = payload.get("streams") or []
    audio_streams = [s for s in streams if s.get("codec_type") == "audio"]
    if not audio_streams:
        raise RuntimeError("в файле нет аудиопотока")
    stream = audio_streams[0]
    fmt = payload.get("format") or {}
    tags: dict[str, str] = {}
    for source in (fmt.get("tags"), stream.get("tags")):
        if isinstance(source, dict):
            for key, value in source.items():
                tags[str(key).lower()] = str(value)
    duration_raw = fmt.get("duration") or stream.get("duration")
    duration_ms = int(round(float(duration_raw) * 1000)) if duration_raw not in (None, "", "N/A") else 0
    title = (tags.get("title") or "").strip() or path.stem
    artist = (tags.get("artist") or tags.get("album_artist") or "").strip()
    album = (tags.get("album") or "").strip() or None
    codec = str(stream.get("codec_name") or "")
    if title.lower() == "unknown":
        title = path.stem
    return {
        "sha256": sha256_file(path),
        "size_bytes": path.stat().st_size,
        "format": codec_to_format(codec),
        "codec": codec,
        "duration_ms": duration_ms,
        "isrc": extract_isrc(tags),
        "title": title,
        "artists": [artist] if artist else ["Unknown Artist"],
        "album": album,
    }


def scan_library(state: dict[str, Any], library: Path, state_dir: Path) -> dict[str, dict[str, Any]]:
    library = library.resolve()
    state_dir_resolved = state_dir.resolve()
    prev_by_path: dict[str, tuple[str, dict[str, Any]]] = {}
    for tid, rec in (state.get("local_tracks") or {}).items():
        if isinstance(rec, dict) and rec.get("path"):
            prev_by_path[rec["path"]] = (tid, rec)
    scanned: dict[str, dict[str, Any]] = {}
    tracks = state.get("tracks") or {}

    def on_walk_error(exc: OSError) -> None:
        log_event("scan_walk_error", level="warn", error=str(exc))

    for dirpath, dirnames, filenames in os.walk(library, followlinks=False, onerror=on_walk_error):
        current = Path(dirpath)
        # state_dir/trash/playlists не должны сканироваться, даже если вложены в библиотеку.
        pruned: list[str] = []
        for name in sorted(dirnames):
            candidate = (current / name).resolve()
            if candidate == state_dir_resolved or state_dir_resolved.is_relative_to(candidate):
                continue
            if candidate.is_relative_to(state_dir_resolved):
                continue
            pruned.append(name)
        dirnames[:] = pruned
        for filename in sorted(filenames):
            lower = filename.lower()
            if filename.startswith(".") or Path(lower).suffix not in AUDIO_EXTS:
                continue
            full = current / filename
            try:
                if full.is_symlink() or not full.is_file():
                    continue
                st = full.stat()
            except OSError as exc:
                log_event("scan_stat_error", level="warn", file=filename, error=str(exc))
                continue
            rel = unicodedata.normalize("NFC", full.relative_to(library).as_posix())
            prev = prev_by_path.get(rel)
            if (
                prev is not None
                and prev[1].get("size_bytes") == st.st_size
                and prev[1].get("mtime_ns") == st.st_mtime_ns
                and prev[1].get("sha256")
                and prev[1].get("format")
                and prev[1].get("duration_ms") is not None
            ):
                rec = dict(prev[1])
                rec["path"] = rel
                rec["size_bytes"] = st.st_size
                rec["mtime_ns"] = st.st_mtime_ns
                log_event("scan_cached", path=rel, track_id=rec.get("track_id"))
            else:
                info = probe_audio(full)
                rec = dict(info)
                rec["path"] = rel
                rec["mtime_ns"] = st.st_mtime_ns
                log_event("scan_probed", path=rel, format=rec["format"],
                          duration_ms=rec["duration_ms"], isrc=rec["isrc"])
            isrc = rec.get("isrc") if isinstance(rec.get("isrc"), str) else None
            tid = None
            if isrc and re.fullmatch(r"[A-Z0-9]{12}", isrc):
                for known_id, known in tracks.items():
                    if known.get("isrc") == isrc:
                        tid = known_id
                        break
                if tid is None:
                    tid = "trk_" + isrc
            if tid is None:
                for known_id, known in tracks.items():
                    if known.get("path") == rel:
                        tid = known_id
                        break
            if tid is None and prev is not None:
                tid = prev[0]
            if tid is None:
                tid = "trk_local_" + str(rec.get("sha256") or "0")[:16]
            rec["track_id"] = tid
            if tid in scanned:
                log_event("scan_duplicate_track_id", level="warn", track_id=tid, path=rel)
                continue
            scanned[tid] = rec
    log_event("scan_done", files=len(scanned))
    return scanned


def move_to_trash(
    state: dict[str, Any],
    state_dir: Path,
    library: Path,
    tid: str,
    rel_path: str,
    reason: str,
    local_rec: dict[str, Any] | None = None,
) -> bool:
    try:
        src = safe_join(library, rel_path)
    except ValueError:
        return False
    if not src.is_file():
        return False
    trash_dir = state_dir.resolve() / "trash" / tid
    trash_dir.mkdir(parents=True, exist_ok=True)
    dest = trash_dir / Path(rel_path).name
    if dest.exists():
        dest = trash_dir / f"{uuid.uuid4().hex[:8]}-{Path(rel_path).name}"
    src_resolved = src.resolve()
    dest_resolved = dest.parent.resolve() / dest.name
    if src_resolved.is_relative_to(state_dir.resolve()):
        log_event("trash_refused_inside_state_dir", level="warn", track_id=tid)
        return False
    if dest_resolved.is_relative_to(library.resolve()):
        log_event("trash_refused_inside_library", level="warn", track_id=tid)
        return False
    shutil.move(str(src), str(dest))
    state["trash"][tid] = {
        "track_id": tid,
        "rel_path": rel_path,
        "trash_path": str(dest),
        "moved_at": now_iso(),
        "reason": reason,
        "local": local_rec,
    }
    (state.get("local_tracks") or {}).pop(tid, None)
    log_event("file_trashed", track_id=tid, rel_path=rel_path, trash_path=str(dest), reason=reason)
    return True


def apply_tombstones(state: dict[str, Any], library: Path, state_dir: Path,
                     scanned: dict[str, dict[str, Any]] | None = None) -> None:
    tracks = state.get("tracks") or {}
    local_tracks = state.get("local_tracks") or {}
    for tid, tr in list(tracks.items()):
        if not tr.get("deleted"):
            continue
        candidates: list[str] = []
        if tid in local_tracks and local_tracks[tid].get("path"):
            candidates.append(local_tracks[tid]["path"])
        if tr.get("path"):
            candidates.append(str(tr["path"]))
        if scanned and tid in scanned and scanned[tid].get("path"):
            candidates.append(scanned[tid]["path"])
        seen: set[str] = set()
        moved = False
        for rel in candidates:
            if rel in seen:
                continue
            seen.add(rel)
            rec = local_tracks.get(tid) or (scanned[tid] if scanned and tid in scanned else None)
            if move_to_trash(state, state_dir, library, tid, rel, "tombstone", rec):
                moved = True
                break
        if tid in local_tracks and not moved:
            local_tracks.pop(tid, None)
        if scanned and moved:
            scanned.pop(tid, None)


def apply_restores(state: dict[str, Any], library: Path, state_dir: Path) -> None:
    tracks = state.get("tracks") or {}
    trash = state.get("trash") or {}
    for tid in list(trash.keys()):
        tr = tracks.get(tid)
        if not tr or tr.get("deleted"):
            continue
        entry = trash[tid]
        src = Path(str(entry.get("trash_path") or ""))
        if not src.is_file():
            log_event("trash_file_missing", level="warn", track_id=tid, rel_path=entry.get("rel_path"))
            trash.pop(tid, None)
            continue
        rel = str(tr.get("path") or entry.get("rel_path") or "")
        try:
            dest = safe_join(library, rel)
        except ValueError:
            log_event("restore_invalid_path", level="warn", track_id=tid, rel_path=rel)
            continue
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.move(str(src), str(dest))
        st = dest.stat()
        local_rec = entry.get("local")
        if not isinstance(local_rec, dict):
            try:
                info = probe_audio(dest)
                local_rec = dict(info)
            except Exception as exc:  # noqa: BLE001
                log_event("restore_probe_error", level="warn", track_id=tid, error=str(exc))
                local_rec = {"sha256": sha256_file(dest), "format": "unknown", "duration_ms": 0}
        else:
            local_rec = dict(local_rec)
        local_rec.pop("track_id", None)
        local_rec["track_id"] = tid
        local_rec["path"] = rel
        local_rec["mtime_ns"] = st.st_mtime_ns
        local_rec["size_bytes"] = st.st_size
        state.setdefault("local_tracks", {})[tid] = local_rec
        trash.pop(tid, None)
        log_event("file_restored_from_trash", track_id=tid, rel_path=rel)
    # убрать локальные записи для активных треков, чьи файлы отсутствуют (wanted);
    # это делает следующий скан/diff, здесь не трогаем.


def build_add_fields(rec: dict[str, Any]) -> dict[str, Any]:
    fields: dict[str, Any] = {
        "title": rec.get("title") or "Unknown Title",
        "artists": list(rec.get("artists") or ["Unknown Artist"]),
        "duration_ms": int(rec.get("duration_ms") or 0),
        "path": rec["path"],
        "format": rec.get("format") or "unknown",
        "size_bytes": int(rec.get("size_bytes") or 0),
        "sha256": rec.get("sha256") or "",
        "added_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    }
    if rec.get("album"):
        fields["album"] = rec["album"]
    if rec.get("isrc"):
        fields["isrc"] = rec["isrc"]
    return fields


def process_local(
    state: dict[str, Any],
    scanned: dict[str, dict[str, Any]],
    library: Path,
    state_dir: Path,
) -> None:
    tracks = state.get("tracks") or {}
    previous_local = state.get("local_tracks") or {}
    new_local: dict[str, dict[str, Any]] = {}
    for tid in sorted(scanned.keys()):
        rec = scanned[tid]
        tr = tracks.get(tid)
        if tr is not None and tr.get("deleted"):
            # известный tombstone: файл в trash, авто-add/restore запрещён
            move_to_trash(state, state_dir, library, tid, rec["path"], "tombstone-rescan", rec)
            continue
        new_local[tid] = rec
        if tr is None:
            fields = build_add_fields(rec)
            enqueue_op(state, tid, {"add": fields})
        else:
            diff: dict[str, Any] = {}
            for field in DESIRED_UPDATE_FIELDS:
                if rec.get(field) != tr.get(field):
                    diff[field] = rec.get(field)
            if diff:
                enqueue_op(state, tid, {"update": diff})
    # исчезнувшие локальные файлы активных треков -> delete
    for tid, prev in previous_local.items():
        if tid in new_local:
            continue
        tr = tracks.get(tid)
        if tr is None:
            # файл исчез до того, как pending add ушёл на сервер — отменяем add
            before = len(state["outbox"])
            state["outbox"] = [op for op in state["outbox"]
                               if not (op.get("track_id") == tid and "add" in (op.get("set") or {}))]
            if len(state["outbox"]) != before:
                log_event("pending_add_canceled", track_id=tid)
            continue
        if tr.get("deleted"):
            continue
        enqueue_op(state, tid, {"deleted": True})
    state["local_tracks"] = new_local


def build_batch(ops: list[dict[str, Any]], max_ops: int) -> list[dict[str, Any]]:
    batch: list[dict[str, Any]] = []
    for op in ops[:max_ops]:
        candidate = batch + [op]
        wire = {
            "ops": [
                {"op_id": o["op_id"], "track_id": o["track_id"], "ts": o["ts"], "set": o["set"]}
                for o in candidate
            ]
        }
        size = len(json.dumps(wire, ensure_ascii=False, separators=(",", ":")).encode("utf-8"))
        if batch and size > MAX_BATCH_BYTES:
            break
        batch = candidate
        if size > MAX_BATCH_BYTES:
            break
    return batch


def action_counts(ops: list[dict[str, Any]]) -> dict[str, int]:
    counts: dict[str, int] = {}
    for op in ops:
        set_obj = op.get("set") or {}
        if "add" in set_obj:
            action = "add"
        elif "update" in set_obj:
            action = "update"
        elif set_obj.get("deleted") is True:
            action = "delete"
        elif set_obj.get("restore") is True:
            action = "restore"
        else:
            action = "unknown"
        counts[action] = counts.get(action, 0) + 1
    return counts


def quarantine_op(state: dict[str, Any], op: dict[str, Any], status: int, code: str, detail: str) -> None:
    state["outbox"] = [o for o in state["outbox"] if o.get("op_id") != op.get("op_id")]
    q = dict(op)
    q["error"] = {"status": status, "code": code, "detail": detail, "at": now_iso()}
    state.setdefault("quarantine", []).append(q)
    log_event("op_quarantined", level="warn", op_id=op.get("op_id"),
              track_id=op.get("track_id"), status=status, code=code)


def push_outbox(state: dict[str, Any], api: Api) -> None:
    max_ops = MAX_BATCH_OPS
    while state["outbox"]:
        batch = build_batch(state["outbox"], max_ops)
        if not batch:
            op = state["outbox"][0]
            quarantine_op(state, op, 413, "payload_too_large", "single op exceeds 1 MiB")
            continue
        wire = {
            "ops": [
                {"op_id": o["op_id"], "track_id": o["track_id"], "ts": o["ts"], "set": o["set"]}
                for o in batch
            ]
        }
        body_size = len(json.dumps(wire, ensure_ascii=False, separators=(",", ":")).encode("utf-8"))
        status, payload, _ = api.request("POST", "/v1/ops", body=wire)
        if status == 200:
            if (
                not isinstance(payload, dict)
                or not isinstance(payload.get("accepted"), list)
                or not isinstance(payload.get("duplicates"), list)
            ):
                raise ApiError(200, "invalid_response",
                               "POST /v1/ops: response missing accepted/duplicates arrays")
            accepted = [str(x) for x in payload["accepted"]]
            duplicates = [str(x) for x in payload["duplicates"]]
            acked = set(accepted) | set(duplicates)
            batch_ids = {str(o.get("op_id")) for o in batch}
            if not (acked & batch_ids):
                raise ApiError(200, "no_progress",
                               "POST /v1/ops: response acked none of the sent operations")
            state["outbox"] = [o for o in state["outbox"] if o.get("op_id") not in acked]
            stats = state["stats"]
            stats["push_batches"] = int(stats.get("push_batches", 0)) + 1
            stats["ops_accepted"] = int(stats.get("ops_accepted", 0)) + len(accepted)
            stats["ops_duplicates"] = int(stats.get("ops_duplicates", 0)) + len(duplicates)
            log_event("push_batch_ok", ops=len(batch), body_bytes=body_size,
                      accepted=len(accepted), duplicates=len(duplicates),
                      max_seq=payload.get("max_seq"), actions=action_counts(batch))
            max_ops = MAX_BATCH_OPS
            continue
        code = payload_error_code(payload) or f"http_{status}"
        if status == 413:
            log_event("push_payload_too_large", level="warn", ops=len(batch), body_bytes=body_size)
            if len(batch) == 1:
                quarantine_op(state, batch[0], status, "payload_too_large", "body > 1 MiB")
            else:
                max_ops = max(1, len(batch) // 2)
            continue
        if status == 400:
            log_event("push_bad_request", level="warn", ops=len(batch), code=code)
            if code == "too_many_ops" and len(batch) > 1:
                max_ops = max(1, len(batch) // 2)
                continue
            if len(batch) > 1:
                max_ops = max(1, len(batch) // 2)
                continue
            quarantine_op(state, batch[0], status, code, "rejected by server")
            max_ops = MAX_BATCH_OPS
            continue
        if status >= 500:
            raise ApiError(status, code, "server error on POST /v1/ops")
        # неожиданный статус: не зацикливаемся
        raise ApiError(status, code, "unexpected status on POST /v1/ops")


def atomic_write_text(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", suffix=".tmp", dir=path.parent)
    tmp_path = Path(tmp_name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(text)
            handle.flush()
            os.fsync(handle.fileno())
        os.chmod(tmp_path, 0o644)
        os.replace(tmp_path, path)
    except BaseException:
        tmp_path.unlink(missing_ok=True)
        raise


def track_contexts(tr: dict[str, Any]) -> set[str]:
    result = {str(c) for c in (tr.get("contexts") or [])}
    for alias in tr.get("aliases") or []:
        if isinstance(alias, dict):
            result.update(str(c) for c in (alias.get("contexts") or []))
    return result


def clean_text(value: Any) -> str:
    return " ".join(str(value or "").replace("\r", " ").replace("\n", " ").split())


def extinf_line(tr: dict[str, Any]) -> str:
    artists = [clean_text(a) for a in (tr.get("artists") or []) if clean_text(a)]
    artist_text = ", ".join(artists) if artists else "Unknown Artist"
    title_text = clean_text(tr.get("title")) or "Untitled"
    duration_ms = tr.get("duration_ms")
    seconds = (int(duration_ms) + 500) // 1000 if isinstance(duration_ms, (int, float)) and duration_ms > 0 else 0
    return f"#EXTINF:{seconds},{artist_text} - {title_text}"


def render_playlist(entries: list[tuple[dict[str, Any], Path]]) -> str:
    lines = ["#EXTM3U"]
    seen: set[str] = set()
    for tr, path in entries:
        abs_path = str(path.resolve())
        if abs_path in seen:
            continue
        seen.add(abs_path)
        lines.append(extinf_line(tr))
        lines.append(abs_path)
    return "\n".join(lines) + "\n"


def write_playlists(state: dict[str, Any], library: Path, state_dir: Path) -> dict[str, Any]:
    library = library.resolve()
    out_dir = state_dir.resolve() / "playlists"
    out_dir.mkdir(parents=True, exist_ok=True)
    tracks = state.get("tracks") or {}
    active = [tr for tr in tracks.values() if not tr.get("deleted")]

    def existing_path(tr: dict[str, Any]) -> tuple[Path | None, str | None]:
        raw_path = tr.get("path")
        if not raw_path:
            return None, "missing_path"
        try:
            candidate = safe_join(library, str(raw_path))
        except ValueError:
            return None, "invalid_path"
        if candidate.is_file():
            return candidate, None
        return None, "missing_file"

    liked: list[tuple[dict[str, Any], Path]] = []
    top: list[tuple[dict[str, Any], Path]] = []
    missing: list[tuple[dict[str, Any], str, str | None]] = []
    local_count = 0
    for tr in active:
        path, reason = existing_path(tr)
        if path is not None:
            local_count += 1
            if "liked" in track_contexts(tr):
                liked.append((tr, path))
            if tr.get("top_rank") is not None or "top2026" in track_contexts(tr):
                top.append((tr, path))
        else:
            missing.append((tr, reason or "missing_file", tr.get("path")))

    liked_newest = sorted(
        sorted(liked, key=lambda item: str(item[0].get("id") or "")),
        key=lambda item: str(item[0].get("added_at") or ""),
        reverse=True,
    )
    liked_oldest = sorted(
        liked,
        key=lambda item: (str(item[0].get("added_at") or ""), str(item[0].get("id") or "")),
    )
    top_sorted = sorted(
        top,
        key=lambda item: (
            item[0].get("top_rank") if isinstance(item[0].get("top_rank"), int) else 10**9,
            str(item[0].get("id") or ""),
        ),
    )
    counts = {
        "liked_newest": len(liked_newest),
        "liked_oldest": len(liked_oldest),
        "top_2026": len(top_sorted),
    }
    atomic_write_text(out_dir / "liked_newest.m3u8", render_playlist(liked_newest))
    atomic_write_text(out_dir / "liked_oldest.m3u8", render_playlist(liked_oldest))
    atomic_write_text(out_dir / "top_2026.m3u8", render_playlist(top_sorted))

    missing_sorted = sorted(missing, key=lambda item: str(item[0].get("id") or ""))
    missing_lines = ["#EXTM3U"]
    seen_missing: set[str] = set()
    wanted_tracks: list[dict[str, Any]] = []
    for tr, reason, raw_path in missing_sorted:
        display_path: str | None = None
        if raw_path:
            try:
                display_path = str(safe_join(library, str(raw_path)).resolve())
            except ValueError:
                display_path = str(raw_path)
        if display_path and display_path not in seen_missing:
            seen_missing.add(display_path)
            missing_lines.append(extinf_line(tr))
            missing_lines.append(display_path)
        wanted_tracks.append({
            "id": tr.get("id"),
            "isrc": tr.get("isrc"),
            "title": tr.get("title"),
            "artists": list(tr.get("artists") or []),
            "album": tr.get("album"),
            "path": raw_path if raw_path else None,
            "reason": reason,
            "added_at": tr.get("added_at"),
            "contexts": list(tr.get("contexts") or []),
            "top_rank": tr.get("top_rank"),
        })
    atomic_write_text(out_dir / "missing.m3u8", "\n".join(missing_lines) + "\n")
    wanted_payload = {"version": 1, "count": len(wanted_tracks), "tracks": wanted_tracks}
    atomic_write_text(
        out_dir / "wanted.json",
        json.dumps(wanted_payload, ensure_ascii=False, indent=2) + "\n",
    )
    stats = {
        "active": len(active),
        "deleted": len(tracks) - len(active),
        "local_active": local_count,
        "wanted": len(wanted_tracks),
        **counts,
    }
    state["playlist_stats"] = stats
    log_event("playlists_written", **stats)
    return stats


def pull_and_apply(state: dict[str, Any], api: Api, library: Path, state_dir: Path) -> None:
    pull(state, api)
    apply_restores(state, library, state_dir)
    apply_tombstones(state, library, state_dir)


def enqueue_mutation(state: dict[str, Any], mutation: tuple[str, str] | None) -> None:
    if not mutation:
        return
    action, tid = mutation
    if action == "delete":
        enqueue_op(state, tid, {"deleted": True})
    elif action == "restore":
        enqueue_op(state, tid, {"restore": True})


def run_sync(args: argparse.Namespace, mutation: tuple[str, str] | None = None) -> int:
    started = time.monotonic()
    state_dir = Path(args.state_dir)
    library = Path(args.library)
    try:
        library.mkdir(parents=True, exist_ok=True)
        state = load_state(state_dir, args.device_id)
        token = load_token(args.token_file)
    except TokenError as exc:
        log_event("token_error", level="error", error=str(exc))
        return 2
    state["device_id"] = args.device_id or state.get("device_id") or "e2e-device"
    state["server"] = args.server
    api = Api(args.server, token, state)
    log_event("sync_start", device_id=state["device_id"], server=args.server,
              library=str(library), state_dir=str(state_dir),
              cursor=state.get("cursor"), outbox=len(state.get("outbox") or []),
              mutation=list(mutation) if mutation else None)

    offline = False
    try:
        check_health(api, state)
        sync_server_time(api, state)
        enqueue_mutation(state, mutation)
        pull_and_apply(state, api, library, state_dir)
    except AuthError as exc:
        log_event("auth_error", level="error", status=exc.status, code=exc.code, path=exc.path)
        state["last_sync"] = {"status": "auth_error", "http_status": exc.status, "code": exc.code, "at": now_iso()}
        save_state(state, state_dir)
        return 2
    except OfflineError as exc:
        offline = True
        log_event("offline_detected", level="warn", error=str(exc))
        enqueue_mutation(state, mutation)
    except ApiError as exc:
        log_event("api_error", level="error", status=exc.status, code=exc.code, path="/v1/snapshot")
        state["last_sync"] = {"status": "api_error", "http_status": exc.status, "code": exc.code, "at": now_iso()}
        save_state(state, state_dir)
        return 4

    try:
        scanned = scan_library(state, library, state_dir)
        process_local(state, scanned, library, state_dir)
    except Exception as exc:  # noqa: BLE001
        log_event("scan_failed", level="error", error=f"{type(exc).__name__}: {exc}")
        state["last_sync"] = {"status": "scan_error", "error": type(exc).__name__, "at": now_iso()}
        save_state(state, state_dir)
        return 4
    save_state(state, state_dir)

    if offline:
        write_playlists(state, library, state_dir)
        state["last_sync"] = {
            "status": "offline",
            "pending_ops": len(state["outbox"]),
            "at": now_iso(),
        }
        save_state(state, state_dir)
        log_event("sync_offline_queued", level="warn",
                  pending_ops=len(state["outbox"]), duration_ms=round((time.monotonic() - started) * 1000, 1))
        return 3

    try:
        push_outbox(state, api)
        save_state(state, state_dir)
        pull_and_apply(state, api, library, state_dir)
    except AuthError as exc:
        log_event("auth_error", level="error", status=exc.status, code=exc.code, path=exc.path)
        state["last_sync"] = {"status": "auth_error", "http_status": exc.status, "code": exc.code, "at": now_iso()}
        save_state(state, state_dir)
        return 2
    except OfflineError as exc:
        log_event("offline_during_push", level="warn", error=str(exc), pending_ops=len(state["outbox"]))
        write_playlists(state, library, state_dir)
        state["last_sync"] = {"status": "offline", "pending_ops": len(state["outbox"]), "at": now_iso()}
        save_state(state, state_dir)
        return 3
    except ApiError as exc:
        log_event("api_error", level="error", status=exc.status, code=exc.code, path="/v1/ops")
        state["last_sync"] = {"status": "api_error", "http_status": exc.status, "code": exc.code, "at": now_iso()}
        save_state(state, state_dir)
        return 4

    stats = write_playlists(state, library, state_dir)
    state["last_sync"] = {"status": "ok", "at": now_iso(), "cursor": state.get("cursor"),
                          "tracks": len(state.get("tracks") or {}),
                          "local": len(state.get("local_tracks") or {}),
                          "outbox": len(state.get("outbox") or []), "wanted": stats["wanted"]}
    save_state(state, state_dir)
    log_event("sync_done", duration_ms=round((time.monotonic() - started) * 1000, 1),
              cursor=state.get("cursor"), tracks=len(state.get("tracks") or {}),
              local=len(state.get("local_tracks") or {}), outbox=len(state.get("outbox") or []),
              quarantine=len(state.get("quarantine") or []), scanned_files=len(scanned), **stats)
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Тестовый клиент синхронизации Ponify (E2E)")
    sub = parser.add_subparsers(dest="command", required=True)

    def add_common(p: argparse.ArgumentParser) -> None:
        p.add_argument("--server", required=True, help="URL ponify-syncd")
        p.add_argument("--token-file", required=True, help="файл с bearer-токеном (0600)")
        p.add_argument("--library", required=True, help="каталог локальной библиотеки")
        p.add_argument("--state-dir", required=True, help="каталог state/trash/playlists устройства")
        p.add_argument("--device-id", default=None, help="device_id для логов/op_id")

    p_sync = sub.add_parser("sync", help="полный цикл синхронизации")
    add_common(p_sync)
    p_restore = sub.add_parser("restore", help="явный restore трека")
    add_common(p_restore)
    p_restore.add_argument("--track-id", required=True)
    p_delete = sub.add_parser("delete", help="явный delete (tombstone) трека")
    add_common(p_delete)
    p_delete.add_argument("--track-id", required=True)
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    if args.command == "sync":
        return run_sync(args)
    if args.command == "restore":
        return run_sync(args, mutation=("restore", args.track_id))
    if args.command == "delete":
        return run_sync(args, mutation=("delete", args.track_id))
    parser.error(f"неизвестная команда {args.command}")
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
