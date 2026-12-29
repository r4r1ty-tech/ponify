#!/usr/bin/env python3
"""HTTP-зонд для E2E-проверок Spotik (только stdlib).

Подкоманды:
  http        — один HTTP-запрос с проверкой статуса/кода ошибки/заголовков;
  oversize413 — устойчивая проверка 413 на теле >1 MiB: Content-Length с полным
                телом и chunked, через http.client, Connection: close; ретрай
                только при обрыве соединения (страховка, не подмена проверки);
  make-op     — собрать тело POST /v1/ops из спецификации, подставив ts с /v1/time;
  duplicate   — повторить реальную операцию клиента (идемпотентность -> duplicates).

Токены читаются только из --token-file и не печатаются; сырые тела ошибок
не сохраняются, в сводку попадают только статус, код ошибки и безопасные заголовки.
"""

from __future__ import annotations

import argparse
import http.client
import json
import socket
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any
from urllib.parse import urlsplit

BAD_TOKEN = "e2e-invalid-token-value-not-real"


def read_token(path: str) -> str:
    token = Path(path).read_text(encoding="utf-8").strip()
    if not token:
        raise ValueError("пустой token-file")
    return token


def raw_request(
    method: str,
    url: str,
    *,
    token: str | None = None,
    body: bytes | None = None,
    timeout: float = 20.0,
) -> tuple[int, dict[str, str], bytes, float]:
    headers = {"Accept": "application/json", "User-Agent": "spotik-e2e-probe/1"}
    if body is not None:
        headers["Content-Type"] = "application/json"
    if token is not None:
        headers["Authorization"] = f"Bearer {token}"
    request = urllib.request.Request(url, data=body, headers=headers, method=method)
    started = time.monotonic()
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            status = response.status
            resp_headers = {k.lower(): v for k, v in response.headers.items()}
            data = response.read()
    except urllib.error.HTTPError as exc:
        status = exc.code
        resp_headers = {k.lower(): v for k, v in exc.headers.items()}
        data = exc.read()
    elapsed_ms = round((time.monotonic() - started) * 1000, 1)
    return status, resp_headers, data, elapsed_ms


def extract_error_code(data: bytes) -> str | None:
    try:
        payload = json.loads(data.decode("utf-8"))
    except Exception:  # noqa: BLE001
        return None
    if isinstance(payload, dict) and isinstance(payload.get("error"), dict):
        code = payload["error"].get("code")
        return str(code) if code is not None else None
    return None


def emit(summary: dict[str, Any], out_path: str | None = None) -> None:
    text = json.dumps(summary, ensure_ascii=False, indent=2) + "\n"
    if out_path:
        Path(out_path).parent.mkdir(parents=True, exist_ok=True)
        Path(out_path).write_text(text, encoding="utf-8")
    print(text, end="")


def cmd_http(args: argparse.Namespace) -> int:
    token: str | None = None
    if args.bad_token:
        token = BAD_TOKEN
    elif args.token_file:
        try:
            token = read_token(args.token_file)
        except (OSError, ValueError) as exc:
            print(json.dumps({"ok": False, "error": f"token-file: {exc}"}), file=sys.stderr)
            return 2
    body: bytes | None = None
    if args.body_file:
        body = Path(args.body_file).read_bytes()
    elif args.body is not None:
        body = args.body.encode("utf-8")
    try:
        status, headers, data, elapsed_ms = raw_request(
            args.method, args.url, token=token, body=body, timeout=args.timeout
        )
    except Exception as exc:  # noqa: BLE001
        summary = {"ok": False, "error": f"{type(exc).__name__}: {exc}", "url": args.url}
        emit(summary, args.out)
        return 1
    code = extract_error_code(data)
    summary: dict[str, Any] = {
        "ok": True,
        "method": args.method,
        "url": args.url,
        "status": status,
        "error_code": code,
        "body_len": len(data),
        "elapsed_ms": elapsed_ms,
        "retry_after": headers.get("retry-after"),
        "ratelimit_limit": headers.get("x-ratelimit-limit"),
        "ratelimit_remaining": headers.get("x-ratelimit-remaining"),
    }
    mismatches: list[str] = []
    if args.expect_status is not None and status != args.expect_status:
        mismatches.append(f"status {status} != {args.expect_status}")
    if args.expect_code is not None and code != args.expect_code:
        mismatches.append(f"error_code {code!r} != {args.expect_code!r}")
    for header_name in args.require_header or []:
        if header_name.lower() not in headers or headers[header_name.lower()] == "":
            mismatches.append(f"missing header {header_name}")
    for item in args.expect_header or []:
        if "=" not in item:
            mismatches.append(f"bad --expect-header {item!r}")
            continue
        name, expected = item.split("=", 1)
        actual = headers.get(name.lower())
        if actual != expected:
            mismatches.append(f"header {name}={actual!r} != {expected!r}")
    if args.save_json:
        try:
            parsed = json.loads(data.decode("utf-8"))
        except Exception as exc:  # noqa: BLE001
            mismatches.append(f"response is not JSON: {exc}")
            parsed = None
        if parsed is not None:
            Path(args.save_json).parent.mkdir(parents=True, exist_ok=True)
            Path(args.save_json).write_text(
                json.dumps(parsed, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
            )
    if mismatches:
        summary["ok"] = False
        summary["mismatches"] = mismatches
    emit(summary, args.out)
    return 0 if summary["ok"] else 1


RESET_MARKERS = (
    "reset",
    "broken pipe",
    "remote end closed",
    "closed connection",
    "connection aborted",
    "remotedisconnected",
    "eof occurred",
)


def _is_reset_error(text: str | None) -> bool:
    if not text:
        return False
    lowered = text.lower()
    return any(marker in lowered for marker in RESET_MARKERS)


def _oversize_once(
    host: str,
    port: int,
    path: str,
    token: str,
    body: bytes,
    *,
    chunked: bool,
    timeout: float,
) -> dict[str, Any]:
    """Один POST >1 MiB через http.client: полное тело, Connection: close, полное чтение ответа."""
    conn = http.client.HTTPConnection(host, port, timeout=timeout)
    started = time.monotonic()
    send_error: str | None = None
    recv_error: str | None = None
    status: int | None = None
    resp_headers: dict[str, str] = {}
    data = b""
    try:
        conn.putrequest("POST", path, skip_accept_encoding=True)
        conn.putheader("Accept", "application/json")
        conn.putheader("User-Agent", "spotik-e2e-probe/1")
        conn.putheader("Content-Type", "application/json")
        if token:
            conn.putheader("Authorization", f"Bearer {token}")
        conn.putheader("Connection", "close")
        if chunked:
            conn.putheader("Transfer-Encoding", "chunked")
        else:
            conn.putheader("Content-Length", str(len(body)))
        conn.endheaders()
        try:
            if chunked:
                step = 65536
                for offset in range(0, len(body), step):
                    part = body[offset:offset + step]
                    conn.send(f"{len(part):x}\r\n".encode("ascii") + part + b"\r\n")
                conn.send(b"0\r\n\r\n")
            else:
                conn.send(body)
        except (ConnectionResetError, BrokenPipeError, OSError, http.client.HTTPException) as exc:
            send_error = f"{type(exc).__name__}: {exc}"[:200]
        try:
            response = conn.getresponse()
            status = response.status
            resp_headers = {k.lower(): v for k, v in response.getheaders()}
            data = response.read()
        except (ConnectionResetError, BrokenPipeError, OSError, http.client.HTTPException, socket.timeout) as exc:
            recv_error = f"{type(exc).__name__}: {exc}"[:200]
    except (ConnectionResetError, BrokenPipeError, OSError, http.client.HTTPException, socket.timeout) as exc:
        send_error = f"{type(exc).__name__}: {exc}"[:200]
    finally:
        try:
            conn.close()
        except OSError:
            pass
    elapsed_ms = round((time.monotonic() - started) * 1000, 1)
    error_text = f"{send_error or ''} {recv_error or ''}".strip()
    return {
        "status": status,
        "error_code": extract_error_code(data) if data else None,
        "response_bytes": len(data),
        "send_error": send_error,
        "recv_error": recv_error,
        "reset_like": status is None and (_is_reset_error(send_error) or _is_reset_error(recv_error)),
        "elapsed_ms": elapsed_ms,
        "connection_close": resp_headers.get("connection"),
        "content_length_response": resp_headers.get("content-length"),
    }


def cmd_oversize413(args: argparse.Namespace) -> int:
    try:
        token = read_token(args.token_file)
        parts = urlsplit(args.url)
        if parts.scheme != "http" or not parts.hostname:
            raise ValueError("oversize413 поддерживает только http://host:port/...")
        host = parts.hostname
        port = parts.port or 80
        path = parts.path or "/"
        if parts.query:
            path = f"{path}?{parts.query}"
    except (OSError, ValueError) as exc:
        emit({"ok": False, "error": f"аргументы: {exc}"}, args.out)
        return 2
    if args.body_bytes <= 1048576:
        emit({"ok": False, "error": "--body-bytes должен быть > 1048576"}, args.out)
        return 2
    # Тело — валидная по форме JSON-оболочка с padding > 1 MiB; сервер обязан ответить 413.
    body = b'{"ops":[' + b" " * args.body_bytes + b"]}"
    summary: dict[str, Any] = {
        "ok": True,
        "url": args.url,
        "body_bytes": len(body),
        "repeat": args.repeat,
        "max_attempts": args.max_attempts,
        "expected_status": args.expect_status,
        "expected_code": args.expect_code,
        "modes": {},
    }
    for mode_name, chunked in (("content_length", False), ("chunked", True)):
        runs: list[dict[str, Any]] = []
        for _ in range(args.repeat):
            attempts: list[dict[str, Any]] = []
            final: dict[str, Any] | None = None
            for attempt in range(1, args.max_attempts + 1):
                record = _oversize_once(
                    host, port, path, token, body, chunked=chunked, timeout=args.timeout
                )
                record["attempt"] = attempt
                attempts.append(record)
                if record["status"] is not None:
                    final = record
                    break
                if not record["reset_like"]:
                    final = record
                    break
            run_ok = bool(
                final is not None
                and final.get("status") == args.expect_status
                and final.get("error_code") == args.expect_code
                and int(final.get("response_bytes") or 0) > 0
            )
            if not run_ok:
                summary["ok"] = False
            resets = [
                {
                    "attempt": item["attempt"],
                    "send_error": item.get("send_error"),
                    "recv_error": item.get("recv_error"),
                }
                for item in attempts
                if item["status"] is None
            ]
            runs.append({
                "ok": run_ok,
                "attempts": len(attempts),
                "final": final,
                "connection_resets": resets,
            })
        summary["modes"][mode_name] = {
            "ok": all(run["ok"] for run in runs),
            "runs": runs,
            "attempts_total": sum(run["attempts"] for run in runs),
            "retries_on_reset": sum(run["attempts"] - 1 for run in runs),
        }
    emit(summary, args.out)
    return 0 if summary["ok"] else 1


def fetch_server_ts(base: str, timeout: float = 20.0) -> str:
    status, _headers, data, _elapsed = raw_request("GET", base.rstrip("/") + "/v1/time", timeout=timeout)
    if status != 200:
        raise RuntimeError(f"GET /v1/time -> HTTP {status}")
    payload = json.loads(data.decode("utf-8"))
    ts = payload.get("time")
    if not isinstance(ts, str):
        raise RuntimeError("GET /v1/time: нет поля time")
    return ts


def cmd_make_op(args: argparse.Namespace) -> int:
    try:
        spec = json.loads(args.spec)
        if not isinstance(spec, list) or not spec:
            raise ValueError("--spec должен быть непустым JSON-массивом операций")
        ts = fetch_server_ts(args.url, timeout=args.timeout)
        ops: list[dict[str, Any]] = []
        for index, item in enumerate(spec):
            if not isinstance(item, dict):
                raise ValueError(f"ops[{index}] не объект")
            op = dict(item)
            op.setdefault("ts", ts)
            for required in ("op_id", "track_id", "set"):
                if required not in op:
                    raise ValueError(f"ops[{index}]: нет поля {required}")
            ops.append(op)
    except Exception as exc:  # noqa: BLE001
        emit({"ok": False, "error": str(exc)})
        return 1
    body = {"ops": ops}
    encoded = json.dumps(body, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
    Path(args.out).parent.mkdir(parents=True, exist_ok=True)
    Path(args.out).write_bytes(encoded)
    emit({"ok": True, "count": len(ops), "ts": ts, "body_bytes": len(encoded), "out": args.out})
    return 0


def cmd_duplicate(args: argparse.Namespace) -> int:
    try:
        token = read_token(args.token_file)
    except (OSError, ValueError) as exc:
        print(json.dumps({"ok": False, "error": f"token-file: {exc}"}), file=sys.stderr)
        return 2
    base = args.url.rstrip("/")
    try:
        status, _headers, data, _elapsed = raw_request(
            "GET", base + "/v1/ops?since=0&limit=500", token=token, timeout=args.timeout
        )
        if status != 200:
            raise RuntimeError(f"GET /v1/ops -> HTTP {status}")
        payload = json.loads(data.decode("utf-8"))
        ops = payload.get("ops") or []
        chosen = None
        for op in ops:
            if isinstance(op, dict) and op.get("device_id") == args.device:
                chosen = op
                break
        if chosen is None:
            if ops and args.any_device:
                chosen = ops[0]
            else:
                raise RuntimeError(f"не найдено операций device_id={args.device!r}")
        wire = {
            "ops": [{
                "op_id": chosen["op_id"],
                "track_id": chosen["track_id"],
                "ts": chosen["ts"],
                "set": chosen["set"],
                "device_id": chosen.get("device_id"),
            }]
        }
        encoded = json.dumps(wire, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        status2, _h2, data2, elapsed2 = raw_request(
            "POST", base + "/v1/ops", token=token, body=encoded, timeout=args.timeout
        )
        if status2 != 200:
            raise RuntimeError(f"POST /v1/ops -> HTTP {status2}")
        resp = json.loads(data2.decode("utf-8"))
        accepted = resp.get("accepted") or []
        duplicates = resp.get("duplicates") or []
        ok = accepted == [] and duplicates == [chosen["op_id"]]
        summary = {
            "ok": ok,
            "replayed_op_id": chosen["op_id"],
            "replayed_track_id": chosen["track_id"],
            "replayed_device_id": chosen.get("device_id"),
            "accepted": accepted,
            "duplicates": duplicates,
            "max_seq": resp.get("max_seq"),
            "elapsed_ms": elapsed2,
        }
    except Exception as exc:  # noqa: BLE001
        summary = {"ok": False, "error": str(exc)}
        emit(summary, args.out)
        return 1
    emit(summary, args.out)
    return 0 if ok else 1


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="HTTP-зонд E2E Spotik")
    sub = parser.add_subparsers(dest="command", required=True)

    p_http = sub.add_parser("http")
    p_http.add_argument("--method", default="GET")
    p_http.add_argument("--url", required=True)
    p_http.add_argument("--token-file")
    p_http.add_argument("--bad-token", action="store_true")
    p_http.add_argument("--body-file")
    p_http.add_argument("--body")
    p_http.add_argument("--expect-status", type=int)
    p_http.add_argument("--expect-code")
    p_http.add_argument("--require-header", action="append", default=[])
    p_http.add_argument("--expect-header", action="append", default=[])
    p_http.add_argument("--save-json")
    p_http.add_argument("--out")
    p_http.add_argument("--timeout", type=float, default=20.0)
    p_http.set_defaults(func=cmd_http)

    p_over = sub.add_parser("oversize413")
    p_over.add_argument("--url", required=True, help="URL POST /v1/ops (http://host:port/v1/ops)")
    p_over.add_argument("--token-file", required=True)
    p_over.add_argument("--body-bytes", type=int, default=1048577)
    p_over.add_argument("--repeat", type=int, default=3)
    p_over.add_argument("--max-attempts", type=int, default=5)
    p_over.add_argument("--expect-status", type=int, default=413)
    p_over.add_argument("--expect-code", default="payload_too_large")
    p_over.add_argument("--out")
    p_over.add_argument("--timeout", type=float, default=20.0)
    p_over.set_defaults(func=cmd_oversize413)

    p_make = sub.add_parser("make-op")
    p_make.add_argument("--url", required=True)
    p_make.add_argument("--spec", required=True)
    p_make.add_argument("--out", required=True)
    p_make.add_argument("--timeout", type=float, default=20.0)
    p_make.set_defaults(func=cmd_make_op)

    p_dup = sub.add_parser("duplicate")
    p_dup.add_argument("--url", required=True)
    p_dup.add_argument("--token-file", required=True)
    p_dup.add_argument("--device", default="linux-a")
    p_dup.add_argument("--any-device", action="store_true")
    p_dup.add_argument("--out")
    p_dup.add_argument("--timeout", type=float, default=20.0)
    p_dup.set_defaults(func=cmd_duplicate)
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
