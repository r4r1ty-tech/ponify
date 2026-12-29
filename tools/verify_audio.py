#!/usr/bin/env python3
"""Проверка скачанного аудиофайла против ожидаемой записи манифеста.

Проверки:
  * ffprobe: кодек, sample_rate, channels, bits, duration, bitrate;
  * flac -t для FLAC;
  * полное декодирование ffmpeg -v error -i FILE -f null -;
  * длительность в пределах допуска (по умолчанию +/-3000 мс);
  * sha256 и размер файла;
  * опционально ISRC из тегов (--isrc).

Коды возврата: 0 — проверка пройдена, 1 — проверка не пройдена,
2 — ошибка входных данных/отсутствует файл или инструмент.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import logging
import subprocess
import sys
from pathlib import Path
from typing import Any

LOGGER = logging.getLogger("spotik.verify_audio")

DEFAULT_TOLERANCE_MS = 3000
COMMAND_TIMEOUT_SEC = 600
HASH_CHUNK_BYTES = 1024 * 1024
STDERR_LIMIT = 4000


def truncate_text(text: str, limit: int = STDERR_LIMIT) -> str:
    """Ограничить длину текста для отчёта."""
    if len(text) <= limit:
        return text
    return text[:limit] + "...(truncated)"


def run_command(cmd: list[str], *, timeout: int = COMMAND_TIMEOUT_SEC) -> tuple[int, str, str, bool]:
    """Запустить команду; вернуть (returncode, stdout, stderr, tool_missing)."""
    LOGGER.debug("Запуск команды: %s", cmd)
    try:
        completed = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            timeout=timeout,
            check=False,
        )
    except FileNotFoundError:
        LOGGER.error("Инструмент не найден: %s", cmd[0])
        return 127, "", f"Инструмент не найден: {cmd[0]}", True
    except subprocess.TimeoutExpired:
        LOGGER.error("Таймаут команды %s (%s с)", cmd[0], timeout)
        return 124, "", f"Таймаут команды {cmd[0]} ({timeout} с)", False
    except OSError as exc:
        LOGGER.error("Ошибка запуска %s: %s", cmd[0], exc)
        return 126, "", f"Ошибка запуска {cmd[0]}: {exc}", False
    LOGGER.debug("Команда %s завершилась с кодом %d", cmd[0], completed.returncode)
    return completed.returncode, completed.stdout, completed.stderr, False


def parse_int(value: Any) -> int | None:
    """Безопасно преобразовать значение в int."""
    if value is None or value == "":
        return None
    try:
        number = int(float(value))
    except (TypeError, ValueError):
        return None
    return number


def compute_sha256(path: Path) -> tuple[str | None, int | None]:
    """Посчитать sha256 и размер файла потоково."""
    digest = hashlib.sha256()
    size = 0
    try:
        with path.open("rb") as handle:
            while True:
                chunk = handle.read(HASH_CHUNK_BYTES)
                if not chunk:
                    break
                digest.update(chunk)
                size += len(chunk)
    except OSError as exc:
        LOGGER.error("Не удалось прочитать файл для sha256: %s", exc)
        return None, None
    return digest.hexdigest(), size


def extract_isrc(tags: dict[str, Any]) -> str | None:
    """Найти ISRC в тегах ffprobe (ключ isrc без учёта регистра)."""
    for key, value in tags.items():
        normalized_key = str(key).lower().replace("-", "").replace("_", "")
        if normalized_key == "isrc" and value:
            return str(value).strip().upper()
    return None


def probe_file(path: Path) -> tuple[dict[str, Any], dict[str, Any], str | None, bool]:
    """Запустить ffprobe и вернуть (probe_summary, raw, error, tool_missing)."""
    cmd = [
        "ffprobe",
        "-v",
        "error",
        "-print_format",
        "json",
        "-show_format",
        "-show_streams",
        "--",
        str(path.resolve()),
    ]
    rc, stdout, stderr, missing = run_command(cmd)
    if missing:
        return {}, {}, stderr, True
    if rc != 0:
        message = truncate_text(stderr.strip() or f"ffprobe завершился с кодом {rc}")
        return {}, {}, message, False
    try:
        payload = json.loads(stdout)
    except json.JSONDecodeError as exc:
        return {}, {}, f"Некорректный JSON ffprobe: {exc}", False
    streams = payload.get("streams") or []
    audio_streams = [stream for stream in streams if stream.get("codec_type") == "audio"]
    if not audio_streams:
        return {}, payload, "В файле нет аудиопотока", False
    stream = audio_streams[0]
    fmt = payload.get("format") or {}

    duration_raw = fmt.get("duration")
    if duration_raw in (None, "", "N/A"):
        duration_raw = stream.get("duration")
    duration_sec: float | None = None
    if duration_raw not in (None, "", "N/A"):
        try:
            duration_sec = float(duration_raw)
        except (TypeError, ValueError):
            duration_sec = None
    duration_ms = int(round(duration_sec * 1000)) if duration_sec is not None else None

    bits = parse_int(stream.get("bits_per_raw_sample"))
    if not bits:
        bits = parse_int(stream.get("bits_per_sample"))
    if not bits:
        bits = None

    bit_rate = parse_int(fmt.get("bit_rate"))
    if not bit_rate:
        bit_rate = parse_int(stream.get("bit_rate"))

    tags: dict[str, Any] = {}
    for source in (fmt.get("tags"), stream.get("tags")):
        if isinstance(source, dict):
            tags.update(source)

    summary = {
        "format_name": fmt.get("format_name"),
        "codec": stream.get("codec_name"),
        "codec_long_name": stream.get("codec_long_name"),
        "sample_rate": parse_int(stream.get("sample_rate")),
        "channels": parse_int(stream.get("channels")),
        "channel_layout": stream.get("channel_layout"),
        "bits": bits,
        "sample_fmt": stream.get("sample_fmt"),
        "duration_ms": duration_ms,
        "bit_rate": bit_rate,
        "tags_isrc": extract_isrc(tags),
    }
    LOGGER.debug("Результат ffprobe: %s", summary)
    return summary, payload, None, False


def verify_file(
    path: Path,
    *,
    expected_duration_ms: int | None = None,
    tolerance_ms: int = DEFAULT_TOLERANCE_MS,
    expected_isrc: str | None = None,
) -> tuple[dict[str, Any], int]:
    """Проверить аудиофайл; вернуть (JSON-отчёт, код возврата)."""
    errors: list[str] = []
    checks: dict[str, Any] = {}
    input_error = False
    expected_isrc_norm = expected_isrc.strip().upper() if expected_isrc else None

    report: dict[str, Any] = {
        "ok": False,
        "status": "failed",
        "file": str(path),
        "expectations": {
            "duration_ms": expected_duration_ms,
            "tolerance_ms": tolerance_ms,
            "isrc": expected_isrc_norm,
        },
        "probe": {},
        "duration_delta_ms": None,
        "sha256": None,
        "size_bytes": None,
        "checks": checks,
        "errors": errors,
    }

    if tolerance_ms < 0:
        errors.append("Допуск длительности не может быть отрицательным")
        report["status"] = "error"
        return report, 2
    if expected_duration_ms is not None and expected_duration_ms < 0:
        errors.append("Ожидаемая длительность не может быть отрицательной")
        report["status"] = "error"
        return report, 2

    if not path.is_file():
        errors.append(f"Файл не найден: {path}")
        report["status"] = "error"
        checks["file"] = {"ok": False}
        return report, 2
    checks["file"] = {"ok": True}
    resolved_path = str(path.resolve())

    sha256, size_bytes = compute_sha256(path)
    report["sha256"] = sha256
    report["size_bytes"] = size_bytes
    checks["sha256"] = {
        "ok": sha256 is not None,
        "value": sha256,
        "size_bytes": size_bytes,
    }
    if sha256 is None:
        errors.append("Не удалось посчитать sha256")

    probe, _raw_probe, probe_error, ffprobe_missing = probe_file(path)
    # При ошибке ffprobe (не отсутствии инструмента) продолжаем проверки ниже.
    if ffprobe_missing:
        checks["ffprobe"] = {"ok": False, "error": probe_error}
        errors.append(f"ffprobe: {probe_error}")
        report["status"] = "error"
        report["ok"] = False
        return report, 2

    probe_ok = probe_error is None
    if probe_ok:
        checks["ffprobe"] = {"ok": True}
        report["probe"] = probe
    else:
        checks["ffprobe"] = {"ok": False, "error": probe_error}
        errors.append(f"ffprobe: {probe_error}")

    codec = probe.get("codec")
    sample_rate = probe.get("sample_rate")
    channels = probe.get("channels")
    audio_stream_ok = probe_ok and bool(codec) and (sample_rate or 0) > 0 and (channels or 0) > 0
    checks["audio_stream"] = {
        "ok": audio_stream_ok,
        "codec": codec,
        "sample_rate": sample_rate,
        "channels": channels,
        "bits": probe.get("bits"),
        "bit_rate": probe.get("bit_rate"),
    }
    if probe_ok and not audio_stream_ok:
        errors.append("Некорректные параметры аудиопотока (кодек/sample_rate/channels)")

    actual_ms = probe.get("duration_ms")
    duration_ok = probe_ok and actual_ms is not None
    if not probe_ok:
        pass
    elif actual_ms is None:
        errors.append("Не удалось определить длительность")
    elif expected_duration_ms is not None:
        delta = abs(int(actual_ms) - int(expected_duration_ms))
        report["duration_delta_ms"] = int(actual_ms) - int(expected_duration_ms)
        duration_ok = delta <= tolerance_ms
        if not duration_ok:
            errors.append(
                f"Длительность {actual_ms} мс отличается от ожидаемой {expected_duration_ms} мс "
                f"на {delta} мс (допуск {tolerance_ms} мс)"
            )
    elif int(actual_ms) <= 0:
        duration_ok = False
        errors.append("Длительность файла не положительна")
    checks["duration"] = {
        "ok": duration_ok,
        "actual_ms": actual_ms,
        "expected_ms": expected_duration_ms,
        "tolerance_ms": tolerance_ms,
        "delta_ms": report["duration_delta_ms"],
    }

    embedded_isrc = probe.get("tags_isrc") if probe_ok else None
    if expected_isrc_norm:
        isrc_ok = probe_ok and (embedded_isrc is None or embedded_isrc == expected_isrc_norm)
        if probe_ok and not isrc_ok:
            errors.append(
                f"ISRC в тегах {embedded_isrc!r} не совпадает с ожидаемым {expected_isrc_norm!r}"
            )
        checks["isrc"] = {
            "ok": isrc_ok,
            "applicable": True,
            "expected": expected_isrc_norm,
            "embedded": embedded_isrc,
        }
    else:
        checks["isrc"] = {
            "ok": probe_ok,
            "applicable": False,
            "expected": None,
            "embedded": embedded_isrc,
        }

    flac_applicable = codec == "flac" or path.suffix.lower() == ".flac"
    if flac_applicable:
        rc, _stdout, stderr, missing = run_command(["flac", "-t", "-s", "--", resolved_path])
        if missing:
            checks["flac_test"] = {"ok": False, "applicable": True, "error": stderr}
            errors.append("flac не найден для проверки FLAC")
            input_error = True
        else:
            flac_ok = rc == 0
            checks["flac_test"] = {
                "ok": flac_ok,
                "applicable": True,
                "returncode": rc,
                "stderr": truncate_text(stderr.strip()),
            }
            if not flac_ok:
                errors.append(f"flac -t не пройден (код {rc})")
    else:
        checks["flac_test"] = {"ok": True, "applicable": False}

    rc, _stdout, stderr, missing = run_command(
        [
            "ffmpeg",
            "-v",
            "error",
            "-nostdin",
            "-i",
            resolved_path,
            "-f",
            "null",
            "--",
            "-",
        ]
    )
    if missing:
        checks["decode"] = {"ok": False, "error": stderr}
        errors.append("ffmpeg не найден для полного декодирования")
        input_error = True
    else:
        decode_ok = rc == 0 and not stderr.strip()
        checks["decode"] = {
            "ok": decode_ok,
            "returncode": rc,
            "stderr": truncate_text(stderr.strip()),
        }
        if not decode_ok:
            errors.append(f"Полное декодирование не пройдено (код {rc})")

    ok = not errors
    report["ok"] = ok
    if ok:
        report["status"] = "ok"
    elif input_error:
        report["status"] = "error"
    else:
        report["status"] = "failed"
    exit_code = 0 if ok else (2 if input_error else 1)
    LOGGER.info(
        "Проверка %s: status=%s exit=%d checks_errors=%d",
        path,
        report["status"],
        exit_code,
        len(errors),
    )
    return report, exit_code


def print_human_report(report: dict[str, Any]) -> None:
    """Напечатать краткий человекочитаемый отчёт."""
    print(f"STATUS: {report['status']}  ok={report['ok']}")
    print(f"FILE: {report['file']}")
    probe = report.get("probe") or {}
    if probe:
        print(
            "AUDIO: codec={codec} sample_rate={sample_rate} channels={channels} "
            "bits={bits} duration_ms={duration_ms} bit_rate={bit_rate}".format(
                codec=probe.get("codec"),
                sample_rate=probe.get("sample_rate"),
                channels=probe.get("channels"),
                bits=probe.get("bits"),
                duration_ms=probe.get("duration_ms"),
                bit_rate=probe.get("bit_rate"),
            )
        )
    if report.get("sha256"):
        print(f"SHA256: {report['sha256']} ({report.get('size_bytes')} bytes)")
    if report.get("duration_delta_ms") is not None:
        print(f"DURATION_DELTA_MS: {report['duration_delta_ms']}")
    for name, check in (report.get("checks") or {}).items():
        status = "ok" if check.get("ok") else "FAIL"
        print(f"CHECK {name}: {status}")
    for error in report.get("errors") or []:
        print(f"ERROR: {error}")


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("file", type=Path, help="Проверяемый аудиофайл")
    parser.add_argument(
        "--expected-duration-ms",
        type=int,
        default=None,
        help="Ожидаемая длительность в миллисекундах",
    )
    parser.add_argument(
        "--tolerance-ms",
        type=int,
        default=DEFAULT_TOLERANCE_MS,
        help="Допуск по длительности в мс (по умолчанию 3000)",
    )
    parser.add_argument("--isrc", default=None, help="Ожидаемый ISRC (сверяется с тегом, если он есть)")
    parser.add_argument("--json", action="store_true", help="Вывести отчёт в JSON")
    parser.add_argument("-v", "--verbose", action="store_true", help="Подробные логи")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    logging.basicConfig(
        level=logging.DEBUG if args.verbose else logging.WARNING,
        format="%(asctime)s %(levelname)s %(name)s: %(message)s",
        stream=sys.stderr,
    )
    report, exit_code = verify_file(
        args.file,
        expected_duration_ms=args.expected_duration_ms,
        tolerance_ms=args.tolerance_ms,
        expected_isrc=args.isrc,
    )
    if args.json:
        print(json.dumps(report, ensure_ascii=False, indent=2))
    else:
        print_human_report(report)
    return exit_code


if __name__ == "__main__":
    raise SystemExit(main())
