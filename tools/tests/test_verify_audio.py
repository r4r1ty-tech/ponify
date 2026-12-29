"""Тесты verify_audio.py на крошечных аудиофикстурах из ffmpeg (без бинарников в репо)."""

from __future__ import annotations

import hashlib
import json
import os
import shutil
import subprocess
from pathlib import Path

import pytest

import verify_audio as va


def _which_all(*names: str) -> bool:
    return all(shutil.which(name) for name in names)


pytestmark = pytest.mark.skipif(
    not _which_all("ffmpeg", "ffprobe", "flac"),
    reason="Нужны ffmpeg/ffprobe/flac",
)


@pytest.fixture(scope="session")
def audio_fixtures(tmp_path_factory: pytest.TempPathFactory) -> dict[str, Path]:
    base = tmp_path_factory.mktemp("audio_fixtures")
    result: dict[str, Path] = {}
    common = [
        "ffmpeg",
        "-v",
        "error",
        "-y",
        "-f",
        "lavfi",
        "-i",
        "sine=frequency=440:duration=0.2:sample_rate=44100",
        "-ac",
        "1",
    ]

    def generate(key: str, filename: str, args: list[str]) -> Path:
        out = base / filename
        completed = subprocess.run(common + args + [str(out)], capture_output=True, text=True)
        assert completed.returncode == 0, completed.stderr
        result[key] = out
        return out

    generate("flac", "sine.flac", ["-c:a", "flac"])
    generate("wav", "sine.wav", ["-c:a", "pcm_s16le"])
    generate("opus", "sine.opus", ["-c:a", "libopus", "-b:a", "64k"])
    generate("flac_isrc", "sine_isrc.flac", ["-c:a", "flac", "-metadata", "ISRC=USABC1234567"])
    return result


def run_cli(args: list[str], capsys: pytest.CaptureFixture[str]) -> tuple[int, str, str]:
    code = va.main(args)
    captured = capsys.readouterr()
    return code, captured.out, captured.err


def test_flac_pass_json_report(audio_fixtures: dict[str, Path], capsys: pytest.CaptureFixture[str]) -> None:
    path = audio_fixtures["flac"]
    code, out, _err = run_cli(
        ["--json", "--expected-duration-ms", "200", "--isrc", "usabc1234567", str(path)],
        capsys,
    )
    assert code == 0
    report = json.loads(out)
    assert report["ok"] is True and report["status"] == "ok"
    assert report["errors"] == []
    probe = report["probe"]
    assert probe["codec"] == "flac"
    assert probe["sample_rate"] == 44100
    assert probe["channels"] == 1
    assert probe["bits"] == 16
    assert probe["bit_rate"] > 0
    assert 190 <= probe["duration_ms"] <= 215
    assert abs(report["duration_delta_ms"]) <= 15
    assert report["checks"]["flac_test"]["applicable"] is True
    assert report["checks"]["flac_test"]["ok"] is True
    assert report["checks"]["decode"]["ok"] is True
    assert report["checks"]["duration"]["ok"] is True
    assert report["checks"]["isrc"]["embedded"] is None
    assert report["sha256"] == hashlib.sha256(path.read_bytes()).hexdigest()
    assert report["size_bytes"] == path.stat().st_size


def test_isrc_tag_match_and_mismatch(audio_fixtures: dict[str, Path], capsys: pytest.CaptureFixture[str]) -> None:
    path = audio_fixtures["flac_isrc"]
    code, out, _ = run_cli(["--json", "--isrc", "usabc1234567", str(path)], capsys)
    assert code == 0
    report = json.loads(out)
    assert report["checks"]["isrc"] == {
        "ok": True,
        "applicable": True,
        "expected": "USABC1234567",
        "embedded": "USABC1234567",
    }

    code, out, _ = run_cli(["--json", "--isrc", "USABC7654321", str(path)], capsys)
    assert code == 1
    report = json.loads(out)
    assert report["ok"] is False
    assert report["checks"]["isrc"]["ok"] is False


@pytest.mark.parametrize(
    ("key", "codec", "flac_applicable"),
    [("flac", "flac", True), ("wav", "pcm_s16le", False), ("opus", "opus", False)],
)
def test_formats_pass(
    audio_fixtures: dict[str, Path],
    key: str,
    codec: str,
    flac_applicable: bool,
    capsys: pytest.CaptureFixture[str],
) -> None:
    path = audio_fixtures[key]
    code, out, _ = run_cli(["--json", "--expected-duration-ms", "200", str(path)], capsys)
    assert code == 0
    report = json.loads(out)
    assert report["ok"] is True
    assert report["probe"]["codec"] == codec
    assert report["probe"]["sample_rate"] > 0
    assert report["probe"]["channels"] == 1
    assert report["checks"]["flac_test"]["applicable"] is flac_applicable
    assert report["checks"]["decode"]["ok"] is True
    assert report["sha256"] and len(report["sha256"]) == 64


def test_duration_tolerance(audio_fixtures: dict[str, Path], capsys: pytest.CaptureFixture[str]) -> None:
    path = audio_fixtures["flac"]
    code, out, _ = run_cli(["--json", "--expected-duration-ms", "5000", str(path)], capsys)
    assert code == 1
    report = json.loads(out)
    assert report["ok"] is False
    assert report["checks"]["duration"]["ok"] is False
    assert any("Длительность" in error for error in report["errors"])

    # При допуске по умолчанию (3000 мс) расхождение 800 мс проходит.
    code, out, _ = run_cli(["--json", "--expected-duration-ms", "1000", str(path)], capsys)
    assert code == 0
    assert json.loads(out)["ok"] is True

    # С явным маленьким допуском то же расхождение не проходит.
    code, out, _ = run_cli(
        ["--json", "--expected-duration-ms", "1000", "--tolerance-ms", "500", str(path)],
        capsys,
    )
    assert code == 1
    report = json.loads(out)
    assert report["expectations"]["tolerance_ms"] == 500
    assert report["checks"]["duration"]["ok"] is False


def test_negative_tolerance_is_input_error(audio_fixtures: dict[str, Path], capsys: pytest.CaptureFixture[str]) -> None:
    code, out, _ = run_cli(["--json", "--tolerance-ms", "-1", str(audio_fixtures["flac"])], capsys)
    assert code == 2
    report = json.loads(out)
    assert report["status"] == "error"


def test_corrupt_file_fails(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    corrupt = tmp_path / "broken.flac"
    corrupt.write_bytes(b"this is definitely not a flac file")
    code, out, _ = run_cli(["--json", str(corrupt)], capsys)
    assert code == 1
    report = json.loads(out)
    assert report["ok"] is False
    assert report["status"] == "failed"
    assert report["checks"]["audio_stream"]["ok"] is False
    assert report["checks"]["flac_test"]["ok"] is False
    assert report["checks"]["decode"]["ok"] is False
    assert report["errors"]


def test_missing_file_exit_2(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    code, out, _ = run_cli(["--json", str(tmp_path / "nope.flac")], capsys)
    assert code == 2
    report = json.loads(out)
    assert report["status"] == "error"
    assert report["checks"]["file"]["ok"] is False
    assert any("не найден" in error for error in report["errors"])


def test_human_output_without_json(audio_fixtures: dict[str, Path], capsys: pytest.CaptureFixture[str]) -> None:
    code, out, _ = run_cli([str(audio_fixtures["flac"])], capsys)
    assert code == 0
    assert "STATUS: ok" in out
    assert "CHECK flac_test: ok" in out
    assert "SHA256:" in out


def test_flac_test_failure_monkeypatch(
    audio_fixtures: dict[str, Path],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    original = va.run_command

    def fake(cmd: list[str], *, timeout: int = va.COMMAND_TIMEOUT_SEC) -> tuple[int, str, str, bool]:
        if cmd and cmd[0] == "flac":
            return 1, "", "broken frame", False
        return original(cmd, timeout=timeout)

    monkeypatch.setattr(va, "run_command", fake)
    report, code = va.verify_file(audio_fixtures["flac"], expected_duration_ms=200)
    assert code == 1
    assert report["ok"] is False
    assert report["checks"]["flac_test"]["ok"] is False
    assert any("flac" in error for error in report["errors"])


def test_decode_failure_monkeypatch(
    audio_fixtures: dict[str, Path],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    original = va.run_command

    def fake(cmd: list[str], *, timeout: int = va.COMMAND_TIMEOUT_SEC) -> tuple[int, str, str, bool]:
        if cmd and cmd[0] == "ffmpeg":
            return 1, "", "decode error", False
        return original(cmd, timeout=timeout)

    monkeypatch.setattr(va, "run_command", fake)
    report, code = va.verify_file(audio_fixtures["flac"], expected_duration_ms=200)
    assert code == 1
    assert report["ok"] is False
    assert report["checks"]["decode"]["ok"] is False


def test_ffprobe_missing_is_tool_error(
    audio_fixtures: dict[str, Path],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    def fake(cmd: list[str], *, timeout: int = va.COMMAND_TIMEOUT_SEC) -> tuple[int, str, str, bool]:
        return 127, "", "Инструмент не найден: ffprobe", True

    monkeypatch.setattr(va, "run_command", fake)
    report, code = va.verify_file(audio_fixtures["flac"])
    assert code == 2
    assert report["status"] == "error"
    assert report["ok"] is False


def test_negative_expected_duration_is_input_error(
    audio_fixtures: dict[str, Path],
    capsys: pytest.CaptureFixture[str],
) -> None:
    code, out, _ = run_cli(
        ["--json", "--expected-duration-ms", "-5", str(audio_fixtures["flac"])],
        capsys,
    )
    assert code == 2
    report = json.loads(out)
    assert report["status"] == "error"
    assert report["ok"] is False
    assert any("длительность" in error.lower() for error in report["errors"])


def test_fake_ffprobe_failure_continues_other_checks(
    audio_fixtures: dict[str, Path],
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    capsys: pytest.CaptureFixture[str],
) -> None:
    fake_bin = tmp_path / "bin"
    fake_bin.mkdir()
    fake_ffprobe = fake_bin / "ffprobe"
    fake_ffprobe.write_text("#!/bin/sh\necho 'simulated ffprobe failure' >&2\nexit 1\n", encoding="utf-8")
    fake_ffprobe.chmod(0o755)
    monkeypatch.setenv("PATH", f"{fake_bin}:{os.environ.get('PATH', '')}")

    code, out, _ = run_cli(
        ["--json", "--expected-duration-ms", "200", str(audio_fixtures["flac"])],
        capsys,
    )
    assert code == 1
    report = json.loads(out)
    assert report["ok"] is False
    assert report["status"] == "failed"
    assert report["probe"] == {}
    expected_check_keys = {
        "file",
        "sha256",
        "ffprobe",
        "audio_stream",
        "duration",
        "isrc",
        "flac_test",
        "decode",
    }
    assert expected_check_keys <= set(report["checks"])
    assert report["checks"]["ffprobe"]["ok"] is False
    assert "simulated ffprobe failure" in report["checks"]["ffprobe"]["error"]
    assert report["checks"]["audio_stream"]["ok"] is False
    assert report["checks"]["duration"]["ok"] is False
    assert report["checks"]["isrc"]["ok"] is False
    assert report["checks"]["flac_test"]["applicable"] is True
    assert report["checks"]["flac_test"]["ok"] is True
    assert report["checks"]["decode"]["ok"] is True
    assert any("ffprobe" in error for error in report["errors"])


def test_commands_use_double_dash_and_resolved_path(
    audio_fixtures: dict[str, Path],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    original = va.run_command
    captured: list[list[str]] = []

    def recording(
        cmd: list[str], *, timeout: int = va.COMMAND_TIMEOUT_SEC
    ) -> tuple[int, str, str, bool]:
        captured.append(list(cmd))
        return original(cmd, timeout=timeout)

    monkeypatch.setattr(va, "run_command", recording)
    path = audio_fixtures["flac"]
    report, code = va.verify_file(path, expected_duration_ms=200)
    assert code == 0 and report["ok"] is True
    resolved = str(path.resolve())
    ffprobe_cmds = [cmd for cmd in captured if cmd[0] == "ffprobe"]
    ffmpeg_cmds = [cmd for cmd in captured if cmd[0] == "ffmpeg"]
    flac_cmds = [cmd for cmd in captured if cmd[0] == "flac"]
    assert len(ffprobe_cmds) == 1 and len(ffmpeg_cmds) == 1 and len(flac_cmds) == 1
    for cmd in ffprobe_cmds + flac_cmds:
        assert "--" in cmd
        assert cmd.index("--") < cmd.index(resolved)
    assert "--" in ffmpeg_cmds[0]
    assert resolved in ffmpeg_cmds[0]
