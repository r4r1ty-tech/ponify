// Команда ponify-fetcher — исполнитель рецептов источников Ponify.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/engine"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/importer"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/manifest"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/state"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/tagwriter"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/verify"
)

const version = "0.1.0"

type options struct {
	snapshot    string
	server      string
	token       string
	library     string
	incoming    string
	statePath   string
	configPath  string
	dryRun      bool
	only        string
	once        bool
	watch       bool
	interval    time.Duration
	limit       int
	retryManual bool
	force       bool
	quality     string
	logLevel    string
	showVersion bool
}

func defaultStatePath() string {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "ponify-fetcher", "state.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "state.json"
	}
	return filepath.Join(home, ".local", "state", "ponify-fetcher", "state.json")
}

func defaultLibrary() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "Music/Ponify"
	}
	return filepath.Join(home, "Music", "Ponify")
}

func defaultIncoming() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "incoming"
	}
	return filepath.Join(home, "Downloads", "ponify", "incoming")
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

func parseArgs(args []string, errOut io.Writer) (string, options, *flag.FlagSet, error) {
	cmd := "sync"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "sync", "status", "version":
			cmd = args[0]
			args = args[1:]
		default:
			return "", options{}, nil, fmt.Errorf("неизвестная команда %q (доступно: sync, status, version)", args[0])
		}
	}
	var o options
	fs := flag.NewFlagSet("ponify-fetcher", flag.ContinueOnError)
	fs.SetOutput(errOut)
	// Секреты и env-значения НЕ выставляем дефолтами флагов: их увидит -h/ошибка парсинга.
	fs.StringVar(&o.snapshot, "snapshot", "", "файл снимка манифеста (JSONL или JSON)")
	fs.StringVar(&o.server, "server", "", "URL ponify-syncd для GET /v1/snapshot")
	fs.StringVar(&o.token, "token", "", "bearer-токен (не логируется; можно через PONIFY_TOKEN)")
	fs.StringVar(&o.library, "library", defaultLibrary(), "папка библиотеки")
	fs.StringVar(&o.incoming, "incoming", defaultIncoming(), "папка incoming для загрузок")
	fs.StringVar(&o.statePath, "state", defaultStatePath(), "state-файл очереди")
	fs.StringVar(&o.configPath, "config", "", "путь к config.json (по умолчанию ~/.config/ponify/fetcher.json)")
	fs.BoolVar(&o.dryRun, "dry-run", false, "показать план без загрузки и изменения state")
	fs.StringVar(&o.only, "only", "", "обработать только трек(и) с ISRC/ID (список через запятую)")
	fs.BoolVar(&o.once, "once", false, "один проход и выход (по умолчанию для sync)")
	fs.BoolVar(&o.watch, "watch", false, "работать по таймеру (--interval)")
	fs.DurationVar(&o.interval, "interval", 0, "интервал --watch (по умолчанию run.interval из конфига, 5m)")
	fs.IntVar(&o.limit, "limit", 0, "максимум попыток за проход (0 — без лимита)")
	fs.BoolVar(&o.retryManual, "retry-manual", false, "перепроверить треки в needs_manual")
	fs.BoolVar(&o.force, "force", false, "игнорировать backoff (NextRetryAt) и принудительно повторить")
	fs.StringVar(&o.quality, "quality", "", "политика качества: best | lossless | lossy")
	fs.StringVar(&o.logLevel, "log-level", "", "уровень логов: debug/info/warn/error")
	fs.BoolVar(&o.showVersion, "version", false, "показать версию")
	if err := fs.Parse(args); err != nil {
		return "", o, fs, err
	}
	if fs.NArg() > 0 {
		return "", o, fs, fmt.Errorf("лишние аргументы: %v", fs.Args())
	}
	if o.showVersion {
		cmd = "version"
	}
	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	// env читаем только после успешного Parse: флаг всегда перекрывает env.
	if !explicit["snapshot"] {
		o.snapshot = os.Getenv("PONIFY_SNAPSHOT")
	}
	if !explicit["server"] {
		o.server = os.Getenv("PONIFY_SERVER")
	}
	if !explicit["token"] {
		o.token = os.Getenv("PONIFY_TOKEN")
	}
	if !explicit["library"] {
		if v := os.Getenv("PONIFY_LIBRARY"); v != "" {
			o.library = v
		}
	}
	if !explicit["incoming"] {
		if v := os.Getenv("PONIFY_INCOMING"); v != "" {
			o.incoming = v
		}
	}
	if !explicit["state"] {
		if v := os.Getenv("PONIFY_STATE"); v != "" {
			o.statePath = v
		}
	}
	return cmd, o, fs, nil
}

func setupLogger(levelStr, format string) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(levelStr) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}
	var h slog.Handler
	if strings.EqualFold(format, "text") {
		h = slog.NewTextHandler(os.Stderr, opts)
	} else {
		h = slog.NewJSONHandler(os.Stderr, opts)
	}
	return slog.New(h)
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	cmd, o, _, err := parseArgs(args, os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "ошибка: "+err.Error())
		return 2
	}
	if cmd == "version" {
		fmt.Println("ponify-fetcher " + version)
		return 0
	}

	explicitCfg := o.configPath != ""
	cfg, err := config.Load(expandHome(o.configPath), explicitCfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ошибка конфига: "+err.Error())
		return 2
	}
	if o.interval > 0 {
		cfg.Run.Interval = config.Duration(o.interval)
	}
	if o.logLevel != "" {
		cfg.Log.Level = o.logLevel
	}
	if o.quality != "" {
		cfg.QualityPreference = o.quality
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "ошибка конфига: "+err.Error())
		return 2
	}
	log := setupLogger(cfg.Log.Level, cfg.Log.Format)

	if cmd == "status" {
		return runStatus(o, log)
	}

	if o.snapshot == "" && o.server == "" {
		fmt.Fprintln(os.Stderr, "ошибка: укажите --snapshot <file> или --server <url>")
		return 2
	}
	if o.snapshot != "" && o.server != "" {
		log.Warn("заданы и --snapshot, и --server: используется --snapshot")
	}
	library := expandHome(o.library)
	incoming := expandHome(o.incoming)
	statePath := expandHome(o.statePath)

	var store *state.Store
	if o.dryRun {
		// dry-run не создаёт каталоги, state-файл и .lock.
		store, err = state.OpenReadOnly(statePath)
	} else {
		store, err = state.Open(statePath)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ошибка state: "+err.Error())
		return 1
	}
	defer store.Close()

	eng := &engine.Engine{
		Cfg:         cfg,
		Store:       store,
		Verifier:    verify.New(cfg.Verify, log),
		Tagger:      tagwriter.New(cfg.Tagging, log),
		Importer:    importer.New(library, log),
		Executors:   engine.BuildExecutors(cfg, incoming, log),
		Log:         log,
		Library:     library,
		Incoming:    incoming,
		DryRun:      o.dryRun,
		Only:        o.only,
		Limit:       o.limit,
		RetryManual: o.retryManual,
		Force:       o.force,
	}
	if !o.dryRun {
		if err := os.MkdirAll(filepath.Join(incoming, ".work"), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "ошибка создания incoming: "+err.Error())
			return 1
		}
		if err := os.MkdirAll(library, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "ошибка создания библиотеки: "+err.Error())
			return 1
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	loadTracks := func() ([]model.Track, error) {
		if o.snapshot != "" {
			return manifest.LoadFile(expandHome(o.snapshot))
		}
		return manifest.Fetch(ctx, o.server, o.token)
	}

	log.Info("ponify-fetcher запуск",
		"version", version, "library", library, "incoming", incoming, "state", statePath,
		"snapshot", o.snapshot != "", "server", o.server != "", "dry_run", o.dryRun,
		"only", o.only, "limit", o.limit, "force", o.force, "quality", cfg.QualityPreference,
		"watch", o.watch && !o.once)

	watch := o.watch && !o.once
	for {
		tracks, lerr := loadTracks()
		if lerr != nil {
			log.Error("загрузка снимка", "error", lerr.Error())
			if !watch {
				return 1
			}
		} else {
			if _, rerr := eng.RunPass(ctx, tracks); rerr != nil {
				log.Error("проход очереди", "error", rerr.Error())
				if !watch {
					return 1
				}
			}
		}
		if !watch {
			return 0
		}
		interval := cfg.Run.Interval.D()
		log.Info("ожидание следующего прохода", "interval", interval.String())
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			log.Info("остановка по сигналу")
			return 0
		case <-timer.C:
		}
	}
}

func runStatus(o options, log *slog.Logger) int {
	statePath := expandHome(o.statePath)
	f, err := state.Load(statePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ошибка state: "+err.Error())
		return 1
	}
	counts := state.StatusCounts(f)
	type row struct {
		ID           string `json:"id"`
		ISRC         string `json:"isrc,omitempty"`
		Status       string `json:"status"`
		RecipeType   string `json:"source_type,omitempty"`
		Attempts     int    `json:"attempts,omitempty"`
		NextRetryAt  string `json:"next_retry_at,omitempty"`
		LastError    string `json:"last_error,omitempty"`
		ImportedPath string `json:"imported_path,omitempty"`
	}
	if o.only != "" {
		for id, rec := range f.Tracks {
			if rec == nil {
				continue
			}
			if !onlyMatchesRecord(o.only, id, rec.ISRC) {
				continue
			}
			printRow(log, id, rec)
		}
		return 0
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{
		"state":  statePath,
		"counts": counts,
		"total":  len(f.Tracks),
	})
	// Краткий список проблемных треков.
	for id, rec := range f.Tracks {
		if rec == nil {
			continue
		}
		if rec.Status == model.StatusNeedsManual || rec.Status == model.StatusFailed {
			printRow(log, id, rec)
		}
	}
	return 0
}

func onlyMatchesRecord(only, id, isrc string) bool {
	for _, part := range strings.Split(only, ",") {
		upper := strings.ToUpper(strings.TrimSpace(part))
		if upper == "" {
			continue
		}
		if strings.EqualFold(isrc, upper) || strings.EqualFold(id, upper) || strings.EqualFold(id, "trk_"+upper) {
			return true
		}
	}
	return false
}

func printRow(log *slog.Logger, id string, rec *state.Record) {
	log.Info("трек",
		"id", id, "isrc", rec.ISRC, "status", rec.Status, "attempts", rec.Attempts,
		"recipe_index", rec.RecipeIndex, "last_error", rec.LastError,
		"imported_path", rec.ImportedPath, "source", rec.SourceType)
}
