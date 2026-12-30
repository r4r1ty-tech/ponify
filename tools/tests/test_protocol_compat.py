"""Кросс-тест манифеста, album-completion и тест-векторов v2 против Go-сервера.

Файл-обёртка Go-теста подключается через `go test -overlay` во временном
каталоге, поэтому файлы server/ не изменяются.
"""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

import pytest

import build_manifest as bm

REPO_ROOT = Path(__file__).resolve().parent.parent.parent
CATALOG_PATH = REPO_ROOT / "catalog.jsonl"
SOURCES_PATH = REPO_ROOT / "sources" / "sources.jsonl"
ALBUM_COMPLETION_PATH = REPO_ROOT / "album-completion.jsonl"
VECTORS_V1_PATH = REPO_ROOT / "docs" / "protocol-test-vectors.json"
VECTORS_V2_PATH = REPO_ROOT / "docs" / "protocol-test-vectors-v2.json"
SERVER_DIR = REPO_ROOT / "server"
PROTOCOL_DIR = SERVER_DIR / "internal" / "protocol"

GO_COMPAT_TEST = r'''package protocol

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func canonicalSetFields(t *testing.T, canon string, action string) map[string]json.RawMessage {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canon), &top); err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(top[action], &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func compatPermuteStoredOps(ops []StoredOp, visit func([]StoredOp)) {
	var rec func(int)
	rec = func(i int) {
		if i == len(ops) {
			visit(ops)
			return
		}
		for j := i; j < len(ops); j++ {
			ops[i], ops[j] = ops[j], ops[i]
			rec(i + 1)
			ops[i], ops[j] = ops[j], ops[i]
		}
	}
	rec(0)
}

func TestToolsInitialOpsCompat(t *testing.T) {
	opsEnv := os.Getenv("PONIFY_OPS_FILES")
	catPath := os.Getenv("PONIFY_CATALOG")
	if opsEnv == "" {
		t.Fatal("PONIFY_OPS_FILES is empty")
	}
	files := strings.Split(opsEnv, string(os.PathListSeparator))
	ours := map[string]map[string]json.RawMessage{}
	for _, opsPath := range files {
		opsData, err := os.ReadFile(opsPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(opsData) > 1<<20 {
			t.Fatalf("%s: size %d > 1 MiB", opsPath, len(opsData))
		}
		var batch struct {
			Ops []json.RawMessage `json:"ops"`
		}
		if err := DecodeStrict(opsData, &batch); err != nil {
			t.Fatalf("%s: batch decode: %v", opsPath, err)
		}
		if len(batch.Ops) == 0 || len(batch.Ops) > 500 {
			t.Fatalf("%s: invalid batch size %d (must be 1..500)", opsPath, len(batch.Ops))
		}
		for i, raw := range batch.Ops {
			w, _, canon, err := ParseWireOp(raw)
			if err != nil {
				t.Fatalf("%s op %d (%s): %v", opsPath, i, w.TrackID, err)
			}
			add := canonicalSetFields(t, canon, "add")
			if _, dup := ours[w.TrackID]; dup {
				t.Fatalf("%s op %d: duplicate track %s", opsPath, i, w.TrackID)
			}
			ours[w.TrackID] = add
		}
	}
	catFile, err := os.Open(catPath)
	if err != nil {
		t.Fatal(err)
	}
	defer catFile.Close()
	catTracks, _, err := ParseCatalog(catFile)
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	if len(catTracks) != len(ours) {
		t.Fatalf("catalog tracks %d != ops %d", len(catTracks), len(ours))
	}
	catalogKeys := []string{
		"isrc", "title", "artists", "album", "release_date", "duration_ms",
		"label", "added_at", "contexts", "top_rank", "aliases", "ids",
		"artwork_url", "lyrics", "synced_lyrics",
	}
	for _, ct := range catTracks {
		catAdd := canonicalSetFields(t, string(ct.Set), "add")
		ourAdd, ok := ours[ct.TrackID]
		if !ok {
			t.Fatalf("missing op for %s", ct.TrackID)
		}
		for _, key := range catalogKeys {
			catRaw, catHas := catAdd[key]
			ourRaw, ourHas := ourAdd[key]
			if key == "top_rank" || key == "artwork_url" || key == "lyrics" || key == "synced_lyrics" {
				catNull := !catHas || string(catRaw) == "null"
				ourNull := !ourHas || string(ourRaw) == "null"
				if catNull && ourNull {
					continue
				}
				if catNull != ourNull || string(catRaw) != string(ourRaw) {
					t.Fatalf("%s field %s mismatch: server=%s ours=%s", ct.TrackID, key, catRaw, ourRaw)
				}
				continue
			}
			if !ourHas || string(catRaw) != string(ourRaw) {
				t.Fatalf("%s field %s mismatch:\nserver: %s\nours:   %s", ct.TrackID, key, catRaw, ourRaw)
			}
		}
		if _, has := ourAdd["album_artist"]; has {
			t.Fatalf("%s: album_artist must not be sent (server import does not set it)", ct.TrackID)
		}
	}
}

func TestToolsInitialOpsSourcesCompat(t *testing.T) {
	opsEnv := os.Getenv("PONIFY_OPS_FILES")
	catPath := os.Getenv("PONIFY_CATALOG")
	if opsEnv == "" || catPath == "" {
		t.Fatal("PONIFY_OPS_FILES/PONIFY_CATALOG is empty")
	}
	files := strings.Split(opsEnv, string(os.PathListSeparator))
	sourceTypes := map[string]int{}
	total := 0
	withAlt := 0
	ops := make([]StoredOp, 0, 1745)
	for _, opsPath := range files {
		opsData, err := os.ReadFile(opsPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(opsData) > 1<<20 {
			t.Fatalf("%s: size %d > 1 MiB", opsPath, len(opsData))
		}
		var batch struct {
			Ops []json.RawMessage `json:"ops"`
		}
		if err := DecodeStrict(opsData, &batch); err != nil {
			t.Fatalf("%s: batch decode: %v", opsPath, err)
		}
		if len(batch.Ops) == 0 || len(batch.Ops) > 500 {
			t.Fatalf("%s: invalid batch size %d (must be 1..500)", opsPath, len(batch.Ops))
		}
		for i, raw := range batch.Ops {
			w, ps, canon, err := ParseWireOp(raw)
			if err != nil {
				t.Fatalf("%s op %d (%s): %v", opsPath, i, w.TrackID, err)
			}
			if ps.Action != SetAdd {
				t.Fatalf("%s op %d: action=%s, want add", opsPath, i, ps.Action)
			}
			// Канонический set должен повторно проходить ParseSet без изменений.
			if _, err := ParseSet([]byte(canon)); err != nil {
				t.Fatalf("%s op %d: canonical set parse: %v", opsPath, i, err)
			}
			if rawSource, ok := ps.Fields["source"]; ok {
				obj, ok := rawSource.(map[string]any)
				if !ok {
					t.Fatalf("%s op %d: source must be an object", opsPath, i)
				}
				typ, _ := obj["type"].(string)
				if typ == "" {
					t.Fatalf("%s op %d: source requires type", opsPath, i)
				}
				sourceTypes[typ]++
				if _, err := json.Marshal(obj); err != nil {
					t.Fatalf("%s op %d: source marshal: %v", opsPath, i, err)
				}
			} else {
				sourceTypes["none"]++
			}
			if rawAlt, ok := ps.Fields["alt_sources"]; ok {
				arr, ok := rawAlt.([]map[string]any)
				if !ok {
					t.Fatalf("%s op %d: alt_sources must be an array", opsPath, i)
				}
				if len(arr) > 64 {
					t.Fatalf("%s op %d: alt_sources too many: %d", opsPath, i, len(arr))
				}
				prev := ""
				for j, obj := range arr {
					b, err := json.Marshal(obj)
					if err != nil {
						t.Fatalf("%s op %d: alt_sources[%d] marshal: %v", opsPath, i, j, err)
					}
					key := string(b)
					if j > 0 && key <= prev {
						t.Fatalf("%s op %d: alt_sources not sorted/unique", opsPath, i)
					}
					prev = key
					typ, _ := obj["type"].(string)
					if typ == "" {
						t.Fatalf("%s op %d: alt_sources[%d] requires type", opsPath, i, j)
					}
				}
				if len(arr) > 0 {
					withAlt++
				}
			}
			total++
			ops = append(ops, StoredOp{
				Seq: int64(total), OpID: w.OpID, DeviceID: "seed", TrackID: w.TrackID,
				TS: w.TS, Set: []byte(canon),
			})
		}
	}
	if total != 1745 {
		t.Fatalf("expected 1745 ops with sources, got %d", total)
	}
	if sourceTypes["youtube"]+sourceTypes["torrent"]+sourceTypes["http"]+sourceTypes["none"] != 1745 {
		t.Fatalf("unexpected source types: %v", sourceTypes)
	}
	if sourceTypes["youtube"]+sourceTypes["torrent"]+sourceTypes["http"] != 1745-sourceTypes["none"] {
		t.Fatalf("unexpected source type split: %v", sourceTypes)
	}
	if withAlt != 1745 {
		t.Fatalf("expected 1745 tracks with alt_sources, got %d", withAlt)
	}
	snap, err := Reduce(ops)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if len(snap.Tracks) != 1745 {
		t.Fatalf("expected 1745 reduced tracks, got %d", len(snap.Tracks))
	}
	withSource := 0
	for _, tr := range snap.Tracks {
		if len(tr.Source) > 0 {
			withSource++
			if typ, _ := tr.Source["type"].(string); typ == "" {
				t.Fatalf("%s: empty source type after reduce", tr.ID)
			}
		}
		if len(tr.AltSources) == 0 {
			t.Fatalf("%s: empty alt_sources after reduce", tr.ID)
		}
	}
	if withSource != 1745-sourceTypes["none"] {
		t.Fatalf("expected %d tracks with source after reduce, got %d", 1745-sourceTypes["none"], withSource)
	}

	// v1 import-catalog (ParseCatalog, strict DecodeStrict) по-прежнему
	// отклоняет строки с source/alt_sources.
	catData, err := os.ReadFile(catPath)
	if err != nil {
		t.Fatal(err)
	}
	catLines := strings.Split(strings.TrimSpace(string(catData)), "\n")
	if len(catLines) == 0 {
		t.Fatal("empty catalog")
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(catLines[0]), &row); err != nil {
		t.Fatal(err)
	}
	row["source"] = map[string]any{"type": "youtube", "query": "x", "quality": "opus_128"}
	row["alt_sources"] = []any{map[string]any{"type": "soulseek", "query": "x", "quality": "flac"}}
	poisoned, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ParseCatalog(bytes.NewReader(append(poisoned, '\n'))); err == nil {
		t.Fatal("v1 ParseCatalog must reject catalog rows with source/alt_sources")
	}
}

func TestToolsAlbumCompletionCompat(t *testing.T) {
	acPath := os.Getenv("PONIFY_ALBUM_COMPLETION")
	catPath := os.Getenv("PONIFY_CATALOG")
	if acPath == "" || catPath == "" {
		t.Fatal("PONIFY_ALBUM_COMPLETION/PONIFY_CATALOG is empty")
	}
	acData, err := os.ReadFile(acPath)
	if err != nil {
		t.Fatal(err)
	}
	records, stats, err := ParseAlbumCompletionRecords(bytes.NewReader(acData))
	if err != nil {
		t.Fatalf("parse album completion: %v", err)
	}
	if stats.Lines != 416 || stats.Records != 416 || stats.Adds != 124 || stats.Updates != 292 {
		t.Fatalf("unexpected album-completion stats: %+v", stats)
	}
	if _, _, err := ParseCatalog(bytes.NewReader(acData)); err == nil {
		t.Fatal("v1 ParseCatalog must reject album-completion rows")
	}
	catFile, err := os.Open(catPath)
	if err != nil {
		t.Fatal(err)
	}
	defer catFile.Close()
	catTracks, _, err := ParseCatalog(catFile)
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	catIDs := map[string]bool{}
	ops := make([]StoredOp, 0, len(catTracks)+len(records))
	var seq int64
	for _, ct := range catTracks {
		catIDs[ct.TrackID] = true
		seq++
		ops = append(ops, StoredOp{
			Seq: seq, OpID: ct.OpID, DeviceID: "catalog", TrackID: ct.TrackID,
			TS: "2026-12-29T12:00:00.000Z", Set: ct.Set,
		})
	}
	for _, rec := range records {
		ps, err := ParseSet(rec.Set)
		if err != nil {
			t.Fatalf("%s: canonical set parse: %v", rec.TrackID, err)
		}
		canon, err := ps.Canonical()
		if err != nil || string(canon) != string(rec.Set) {
			t.Fatalf("%s: canonical set not stable", rec.TrackID)
		}
		switch rec.Action {
		case SetUpdate:
			if !catIDs[rec.TrackID] {
				t.Fatalf("%s: update row targets non-catalog track", rec.TrackID)
			}
			fields := canonicalSetFields(t, string(rec.Set), "update")
			for name := range fields {
				if name != "album_completion" && name != "album_artist" {
					t.Fatalf("%s: update touches unexpected field %s", rec.TrackID, name)
				}
			}
		case SetAdd:
			if catIDs[rec.TrackID] {
				t.Fatalf("%s: add row targets existing catalog track", rec.TrackID)
			}
			if _, hasAC := canonicalSetFields(t, string(rec.Set), "add")["album_completion"]; !hasAC {
				t.Fatalf("%s: add row missing album_completion", rec.TrackID)
			}
		default:
			t.Fatalf("%s: unexpected action %s", rec.TrackID, rec.Action)
		}
		seq++
		ops = append(ops, StoredOp{
			Seq: seq, OpID: rec.OpID, DeviceID: "catalog", TrackID: rec.TrackID,
			TS: "2026-12-29T12:00:01.000Z", Set: rec.Set,
		})
	}
	snap, err := Reduce(ops)
	if err != nil {
		t.Fatalf("reduce: %v", err)
	}
	if len(snap.Tracks) != len(catTracks)+stats.Adds {
		t.Fatalf("expected %d tracks, got %d", len(catTracks)+stats.Adds, len(snap.Tracks))
	}
	withAC, withContext := 0, 0
	for _, tr := range snap.Tracks {
		hasContext := false
		for _, c := range tr.Contexts {
			if c == "album_complete" {
				hasContext = true
			}
		}
		if hasContext {
			withContext++
		}
		if tr.AlbumCompletion == nil {
			continue
		}
		withAC++
		ac := tr.AlbumCompletion
		if !ac.Complete {
			t.Fatalf("%s: album_completion.complete must be true", tr.ID)
		}
		if len(ac.ExpectedTrackIDs) != ac.ExpectedTotal || ac.ExpectedTotal < 1 || ac.ExpectedTotal > 500 {
			t.Fatalf("%s: bad expected_total/ids: %+v", tr.ID, ac)
		}
		for i := 1; i < len(ac.ExpectedTrackIDs); i++ {
			if ac.ExpectedTrackIDs[i-1] >= ac.ExpectedTrackIDs[i] {
				t.Fatalf("%s: expected_track_ids not sorted unique: %v", tr.ID, ac.ExpectedTrackIDs)
			}
		}
		if tr.Title == nil || tr.Album == nil {
			t.Fatalf("%s: track with album_completion lacks title/album: %+v", tr.ID, tr)
		}
	}
	if withAC != stats.Records {
		t.Fatalf("expected %d tracks with album_completion, got %d", stats.Records, withAC)
	}
	if withContext != stats.Adds {
		t.Fatalf("expected %d tracks with album_complete context, got %d", stats.Adds, withContext)
	}
}

func TestToolsVectorsV2Compat(t *testing.T) {
	path := os.Getenv("PONIFY_VECTORS_V2")
	if path == "" {
		t.Fatal("PONIFY_VECTORS_V2 is empty")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 3 {
		t.Fatalf("v2 vectors top-level keys must be version/description/cases, got %v", raw)
	}
	var vf struct {
		Version int `json:"version"`
		Cases   []struct {
			Name             string     `json:"name"`
			Ops              []StoredOp `json:"ops"`
			ExpectedSnapshot Snapshot   `json:"expected_snapshot"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &vf); err != nil {
		t.Fatal(err)
	}
	if vf.Version != 2 {
		t.Fatalf("version=%d, want 2", vf.Version)
	}
	if len(vf.Cases) < 10 {
		t.Fatalf("expected at least 10 cases, got %d", len(vf.Cases))
	}
	for _, tc := range vf.Cases {
		check := func(ops []StoredOp, label string) {
			got, err := Reduce(ops)
			if err != nil {
				t.Fatalf("%s (%s): reduce: %v", tc.Name, label, err)
			}
			if !reflect.DeepEqual(got, tc.ExpectedSnapshot) {
				gb, _ := json.MarshalIndent(got, "", "  ")
				eb, _ := json.MarshalIndent(tc.ExpectedSnapshot, "", "  ")
				t.Fatalf("%s (%s): snapshot mismatch\ngot:\n%s\nexpected:\n%s", tc.Name, label, gb, eb)
			}
		}
		check(tc.Ops, "forward")
		work := append([]StoredOp(nil), tc.Ops...)
		if len(tc.Ops) <= 4 {
			count := 0
			compatPermuteStoredOps(work, func(perm []StoredOp) {
				count++
				if !t.Failed() {
					check(perm, "permutation")
				}
			})
			if count == 0 {
				t.Fatalf("%s: no permutations checked", tc.Name)
			}
		} else {
			rev := make([]StoredOp, len(tc.Ops))
			for i := range tc.Ops {
				rev[len(tc.Ops)-1-i] = tc.Ops[i]
			}
			check(rev, "reversed")
		}
	}
}
'''


def _require_go() -> str:
    go_bin = shutil.which("go")
    if not go_bin:
        pytest.skip("go не установлен")
    if not (SERVER_DIR / "go.mod").is_file() or not PROTOCOL_DIR.is_dir():
        pytest.skip("server/internal/protocol недоступен")
    return go_bin


def _run_overlay_go_test(
    tmp_path: Path,
    test_name: str,
    env_extra: dict[str, str],
    *,
    subdir: str = "overlay",
) -> str:
    go_bin = _require_go()
    work = tmp_path / subdir
    work.mkdir(parents=True, exist_ok=True)
    overlay_test = work / "tools_compat_test.go"
    overlay_test.write_text(GO_COMPAT_TEST, encoding="utf-8")
    overlay_path = work / "overlay.json"
    overlay_path.write_text(
        json.dumps(
            {
                "Replace": {
                    str((PROTOCOL_DIR / "tools_compat_test.go").resolve()): str(
                        overlay_test.resolve()
                    )
                }
            }
        ),
        encoding="utf-8",
    )
    env = {**os.environ, **env_extra}
    completed = subprocess.run(
        [
            go_bin,
            "test",
            "-overlay",
            str(overlay_path),
            "./internal/protocol",
            "-run",
            test_name,
            "-count=1",
            "-v",
        ],
        cwd=SERVER_DIR,
        env=env,
        capture_output=True,
        text=True,
        timeout=180,
        check=False,
    )
    output = completed.stdout + completed.stderr
    assert completed.returncode == 0, f"go test failed:\n{output}"
    plain_name = test_name.strip("^$")
    assert f"--- PASS: {plain_name}" in output, output
    assert "no tests to run" not in output, output
    return output


@pytest.mark.skipif(not CATALOG_PATH.is_file(), reason="catalog.jsonl недоступен")
def test_initial_ops_chunks_parse_with_server_protocol(tmp_path: Path) -> None:
    _require_go()
    catalog = bm.load_catalog(CATALOG_PATH)
    manifest = bm.build_manifest_records(catalog)
    ops = bm.build_initial_ops(manifest)
    bm.write_outputs(tmp_path, manifest, ops)

    chunk_files = sorted(tmp_path.glob("initial-ops-*.json"))
    assert chunk_files, "должны быть сгенерированы чанки initial-ops-NNN.json"
    total_ops = 0
    for chunk in chunk_files:
        raw = chunk.read_bytes()
        assert len(raw) <= bm.MAX_BATCH_BYTES, f"{chunk.name}: {len(raw)} байт > 1 MiB"
        batch = json.loads(raw.decode("utf-8"))
        assert 0 < len(batch["ops"]) <= bm.MAX_OPS_PER_BATCH
        total_ops += len(batch["ops"])
    assert total_ops == len(ops) == 1745
    full_batch = json.loads((tmp_path / "initial-ops.json").read_text(encoding="utf-8"))
    assert len(full_batch["ops"]) == 1745

    _run_overlay_go_test(
        tmp_path,
        "TestToolsInitialOpsCompat",
        {
            "PONIFY_OPS_FILES": os.pathsep.join(str(path.resolve()) for path in chunk_files),
            "PONIFY_CATALOG": str(CATALOG_PATH.resolve()),
        },
        subdir="overlay-initial-ops",
    )


@pytest.mark.skipif(
    not (SOURCES_PATH.is_file() and CATALOG_PATH.is_file()),
    reason="sources.jsonl или catalog.jsonl недоступен",
)
def test_initial_ops_with_sources_parse_with_server_protocol(tmp_path: Path) -> None:
    _require_go()
    catalog = bm.load_catalog(CATALOG_PATH)
    source_rows = bm.load_sources(SOURCES_PATH)
    mapping, _ = bm.build_track_sources(
        source_rows,
        catalog_by_id={str(row["id"]): row for row in catalog},
    )
    manifest = bm.build_manifest_records(catalog, track_sources=mapping)
    ops = bm.build_initial_ops(manifest)
    bm.write_outputs(tmp_path, manifest, ops)

    chunk_files = sorted(tmp_path.glob("initial-ops-*.json"))
    assert chunk_files
    total_ops = 0
    for chunk in chunk_files:
        raw = chunk.read_bytes()
        assert len(raw) <= bm.MAX_BATCH_BYTES, f"{chunk.name}: {len(raw)} байт > 1 MiB"
        batch = json.loads(raw.decode("utf-8"))
        assert 0 < len(batch["ops"]) <= bm.MAX_OPS_PER_BATCH
        total_ops += len(batch["ops"])
    assert total_ops == len(ops) == 1745

    _run_overlay_go_test(
        tmp_path,
        "TestToolsInitialOpsSourcesCompat",
        {
            "PONIFY_OPS_FILES": os.pathsep.join(str(path.resolve()) for path in chunk_files),
            "PONIFY_CATALOG": str(CATALOG_PATH.resolve()),
        },
        subdir="overlay-initial-ops-sources",
    )


@pytest.mark.skipif(
    not (ALBUM_COMPLETION_PATH.is_file() and CATALOG_PATH.is_file()),
    reason="album-completion.jsonl или catalog.jsonl недоступен",
)
def test_album_completion_file_parses_with_server_protocol(tmp_path: Path) -> None:
    _require_go()
    stats_proc = subprocess.run(
        [
            sys.executable,
            str(REPO_ROOT / "tools" / "build_album_completion.py"),
            "--dry-run",
            "--stats-json",
        ],
        cwd=REPO_ROOT,
        capture_output=True,
        text=True,
        timeout=120,
        check=False,
    )
    # Skip stat inspection if interpreter lacks deps (stdlib only, so should pass).
    assert stats_proc.returncode == 0, stats_proc.stderr
    stats = json.loads(stats_proc.stdout)
    assert stats["records"] == 416 and stats["updates"] == 292 and stats["adds"] == 124
    _run_overlay_go_test(
        tmp_path,
        "TestToolsAlbumCompletionCompat",
        {
            "PONIFY_ALBUM_COMPLETION": str(ALBUM_COMPLETION_PATH.resolve()),
            "PONIFY_CATALOG": str(CATALOG_PATH.resolve()),
        },
        subdir="overlay-album-completion",
    )


@pytest.mark.skipif(not VECTORS_V2_PATH.is_file(), reason="protocol-test-vectors-v2.json недоступен")
def test_protocol_vectors_v2_match_go_reducer(tmp_path: Path) -> None:
    _require_go()
    v1 = json.loads(VECTORS_V1_PATH.read_text(encoding="utf-8"))
    assert v1["version"] == 1
    assert [case["name"] for case in v1["cases"]] == [
        "add_creates_track",
        "field_lww_by_ts",
        "tie_break_device_then_op_id",
        "delete_tombstone",
        "restore_after_delete",
        "merge_aliases_and_alt_sources",
        "add_after_delete_resurrects",
        "merge_duplicate_alias_in_one_op",
    ]
    v2 = json.loads(VECTORS_V2_PATH.read_text(encoding="utf-8"))
    assert set(v2.keys()) == set(v1.keys())
    assert v2["version"] == 2
    assert len(v2["cases"]) >= 10
    for case in v2["cases"]:
        for track in case["expected_snapshot"]["tracks"]:
            assert "album_completion" in track, f"{case['name']}: album_completion key must be present"
    # v1 vectors must still pass the Go reducer unchanged.
    _run_overlay_go_test(
        tmp_path,
        "^TestProtocolVectors$",
        {},
        subdir="overlay-vectors-v1",
    )
    _run_overlay_go_test(
        tmp_path,
        "TestToolsVectorsV2Compat",
        {"PONIFY_VECTORS_V2": str(VECTORS_V2_PATH.resolve())},
        subdir="overlay-vectors-v2",
    )
