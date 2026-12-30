package main

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseArgsDoesNotLeakEnvSecretsInUsage(t *testing.T) {
	t.Setenv("PONIFY_TOKEN", "ENV_SECRET_TOKEN")
	t.Setenv("PONIFY_SERVER", "http://env-server:8787")
	t.Setenv("PONIFY_SNAPSHOT", "/env/secret/snapshot.jsonl")
	t.Setenv("PONIFY_LIBRARY", "/env/libs")
	var buf bytes.Buffer
	_, _, _, err := parseArgs([]string{"-h"}, &buf)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("ожидался flag.ErrHelp: %v", err)
	}
	usage := buf.String()
	if strings.Contains(usage, "ENV_SECRET_TOKEN") || strings.Contains(usage, "/env/secret") || strings.Contains(usage, "env-server") {
		t.Fatalf("env-значения попали в usage: %s", usage)
	}
	buf.Reset()
	if _, _, _, err := parseArgs([]string{"--unknown-flag"}, &buf); err == nil {
		t.Fatal("ожидалась ошибка неизвестного флага")
	}
	if strings.Contains(buf.String(), "ENV_SECRET_TOKEN") {
		t.Fatalf("секрет в выводе ошибки: %s", buf.String())
	}
	// Без флагов env читается после Parse.
	_, o, _, err := parseArgs(nil, &buf)
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if o.token != "ENV_SECRET_TOKEN" || o.server != "http://env-server:8787" || o.snapshot != "/env/secret/snapshot.jsonl" || o.library != "/env/libs" {
		t.Fatalf("env не применён: %+v", o)
	}
	// Флаг перекрывает env.
	_, o, _, err = parseArgs([]string{"--token", "FLAG_TOKEN", "--server", "http://flag:1", "--snapshot", "/flag.jsonl", "--library", "/flag/lib"}, &buf)
	if err != nil {
		t.Fatalf("parseArgs flags: %v", err)
	}
	if o.token != "FLAG_TOKEN" || o.server != "http://flag:1" || o.snapshot != "/flag.jsonl" || o.library != "/flag/lib" {
		t.Fatalf("флаги не перекрыли env: %+v", o)
	}
}

func TestRunDryRunCreatesNoDirectoriesStateOrLock(t *testing.T) {
	dir := t.TempDir()
	snapshot := filepath.Join(dir, "snapshot.jsonl")
	if err := os.WriteFile(snapshot, []byte(`{"id":"trk_T","isrc":"T","title":"T","duration_ms":1000,"path":"A/t.flac","source":{"type":"manual"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"log":{"level":"error","format":"text"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "lib")
	incoming := filepath.Join(dir, "incoming")
	statePath := filepath.Join(dir, "state", "state.json")
	code := run([]string{"sync", "--snapshot", snapshot, "--library", lib, "--incoming", incoming, "--state", statePath, "--config", cfgPath, "--dry-run"})
	if code != 0 {
		t.Fatalf("run dry-run вернул код %d", code)
	}
	for _, p := range []string{lib, incoming, filepath.Join(dir, "state"), statePath, statePath + ".lock"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("dry-run не должен создавать %s: %v", p, err)
		}
	}
}

func TestOnlyMatchesRecordAcceptsCommaSeparatedList(t *testing.T) {
	if !onlyMatchesRecord("trk_A,trk_B", "trk_B", "B") {
		t.Fatal("список --only должен матчить второй ID")
	}
	if !onlyMatchesRecord("ISRC1, ISRC2", "trk_X", "ISRC2") {
		t.Fatal("список --only должен матчить ISRC с пробелом")
	}
	if onlyMatchesRecord("trk_A,trk_B", "trk_C", "C") {
		t.Fatal("не должно матчить трек вне списка")
	}
	if onlyMatchesRecord(" , ", "trk_A", "A") {
		t.Fatal("пустой список не должен матчить")
	}
}

func TestParseArgsForceAndQuality(t *testing.T) {
	var buf bytes.Buffer
	_, o, _, err := parseArgs([]string{"sync", "--force", "--quality", "lossless", "--only", "trk_1"}, &buf)
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if !o.force || o.quality != "lossless" || o.only != "trk_1" {
		t.Fatalf("unexpected opts: %+v", o)
	}
}
