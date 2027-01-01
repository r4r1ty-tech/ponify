// Command ponify-syncd is the Ponify manifest synchronization daemon and CLI.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/r4r1ty-tech/ponify/server/internal/api"
	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

const version = "0.4.0"

const defaultDB = "/var/lib/ponify/manifest.db"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "ponify-syncd: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  ponify-syncd serve [--addr 127.0.0.1:8787] [--db PATH] [--tokens FILE|dev=token,...]
      [--rate-limit-unauth-per-min 60] [--rate-limit-device-per-min 300]
      [--rate-limit-burst N] [--rate-limit-unauth-burst 20] [--rate-limit-device-burst 60]
      [--trusted-proxies 127.0.0.1/32,::1/128|none]
  ponify-syncd token add <device_id> [--db PATH]
  ponify-syncd token list [--db PATH]
  ponify-syncd token revoke <device_id> [--db PATH]
  ponify-syncd import-catalog <catalog.jsonl> [--db PATH]
  ponify-syncd import-album-completion <album-completion.jsonl> [--db PATH]
  ponify-syncd backup <dest.db> [--db PATH]
  ponify-syncd --version`)
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("no command")
	}
	if args[0] == "--version" || args[0] == "version" {
		fmt.Println(version)
		return nil
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		usage()
		return nil
	}
	switch args[0] {
	case "serve":
		return cmdServe(args[1:])
	case "token":
		return cmdToken(args[1:])
	case "import-catalog":
		return cmdImportCatalog(args[1:])
	case "import-album-completion":
		return cmdImportAlbumCompletion(args[1:])
	case "backup":
		return cmdBackup(args[1:])
	default:
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// parseArgs parses --flag value / --flag=value anywhere and returns positionals.
func parseArgs(args []string, allowed ...string) (map[string]string, []string, error) {
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	flags := map[string]string{}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "--") {
			pos = append(pos, a)
			continue
		}
		name := strings.TrimPrefix(a, "--")
		val := ""
		if k, v, found := strings.Cut(name, "="); found {
			name, val = k, v
		} else {
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("flag --%s requires a value", name)
			}
			i++
			val = args[i]
		}
		if !ok[name] {
			return nil, nil, fmt.Errorf("unknown flag --%s", name)
		}
		flags[name] = val
	}
	return flags, pos, nil
}

func dbPath(flags map[string]string) string {
	if v := flags["db"]; v != "" {
		return v
	}
	if v := os.Getenv("PONIFY_DB"); v != "" {
		return v
	}
	return defaultDB
}

func newLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func nowTS() string { return protocol.FormatTS(time.Now()) }

func cmdToken(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("token: missing subcommand")
	}
	sub := args[0]
	flags, pos, err := parseArgs(args[1:], "db")
	if err != nil {
		return err
	}
	st, err := store.Open(dbPath(flags))
	if err != nil {
		return err
	}
	defer st.Close()
	logger := newLogger()
	switch sub {
	case "add":
		if len(pos) != 1 {
			return errors.New("usage: token add <device_id>")
		}
		deviceID := pos[0]
		if !protocol.ValidDeviceID(deviceID) {
			return errors.New("invalid device_id (allowed: letters, digits, _ . -; max 64)")
		}
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return fmt.Errorf("generate token: %w", err)
		}
		token := base64.RawURLEncoding.EncodeToString(raw)
		if err := st.UpsertDeviceToken(deviceID, protocol.HashToken(token), nowTS()); err != nil {
			return err
		}
		logger.Info("token_issued", "device_id", deviceID)
		fmt.Println(token)
		return nil
	case "list":
		if len(pos) != 0 {
			return errors.New("usage: token list [--db PATH]")
		}
		devs, err := st.ListDevices()
		if err != nil {
			return err
		}
		if devs == nil {
			devs = []store.Device{}
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(devs)
	case "revoke":
		if len(pos) != 1 {
			return errors.New("usage: token revoke <device_id>")
		}
		found, err := st.RevokeDevice(pos[0])
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("device %q not found", pos[0])
		}
		logger.Info("token_revoked", "device_id", pos[0])
		return nil
	default:
		return fmt.Errorf("unknown token subcommand %q", sub)
	}
}

// catalogImportTime returns the single HLC timestamp for a catalog import:
// max(now, lastCatalogTS+1ms), keeping monotonicity over every previous
// catalog op so changed rows win conflicts. If legacy catalog ops are in the
// future, ts is still last+1ms; future=true signals a warning to log.
func catalogImportTime(lastCatalogTS string, now time.Time) (ts string, future bool) {
	base := protocol.NextHLC(lastCatalogTS, now)
	if protocol.ValidTS(lastCatalogTS) {
		lt, err := time.Parse(protocol.TSFormat, lastCatalogTS)
		if err == nil && lt.After(now.UTC().Truncate(time.Millisecond)) {
			future = true
		}
	}
	return base, future
}

func cmdImportCatalog(args []string) error {
	flags, pos, err := parseArgs(args, "db")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: import-catalog <catalog.jsonl>")
	}
	f, err := os.Open(pos[0])
	if err != nil {
		return err
	}
	defer f.Close()
	tracks, stats, err := protocol.ParseCatalog(f)
	if err != nil {
		return fmt.Errorf("parse catalog: %w", err)
	}
	st, err := store.Open(dbPath(flags))
	if err != nil {
		return err
	}
	defer st.Close()
	logger := newLogger()
	now := time.Now().UTC()
	lastCatTS, err := st.MaxTSByDevice("catalog")
	if err != nil {
		return err
	}
	// Single timestamp for the whole import: max(now, last catalog ts + 1ms).
	// Keeps monotonicity over legacy future-dated catalog ops (changed rows must win).
	baseTS, legacyFuture := catalogImportTime(lastCatTS, now)
	if legacyFuture {
		logger.Warn("catalog_last_ts_future", "last_catalog_ts", lastCatTS, "import_ts", baseTS)
	}
	acceptedTotal := 0
	duplicateTotal := 0
	var maxSeq int64
	const chunk = 500
	start := time.Now()
	for i := 0; i < len(tracks); i += chunk {
		end := i + chunk
		if end > len(tracks) {
			end = len(tracks)
		}
		ins := make([]protocol.OpInsert, 0, end-i)
		for j := i; j < end; j++ {
			t := tracks[j]
			ins = append(ins, protocol.OpInsert{
				OpID:     t.OpID,
				DeviceID: "catalog",
				TrackID:  t.TrackID,
				TS:       baseTS,
				Payload:  string(t.Set),
			})
		}
		accepted, duplicates, seq, err := st.InsertOps(ins, nowTS())
		if err != nil {
			return err
		}
		acceptedTotal += len(accepted)
		duplicateTotal += len(duplicates)
		maxSeq = seq
	}
	logger.Info("catalog_imported", "tracks", stats.Tracks, "accepted", acceptedTotal, "duplicates", duplicateTotal, "max_seq", maxSeq, "duration_ms", time.Since(start).Milliseconds())
	result := map[string]any{
		"coverage":   stats,
		"accepted":   acceptedTotal,
		"duplicates": duplicateTotal,
		"max_seq":    maxSeq,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}

func cmdImportAlbumCompletion(args []string) error {
	flags, pos, err := parseArgs(args, "db")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: import-album-completion <album-completion.jsonl>")
	}
	return importAlbumCompletionFile(pos[0], dbPath(flags), os.Stdout)
}

func importAlbumCompletionFile(path, db string, stdout io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	records, stats, err := protocol.ParseAlbumCompletionRecords(f)
	if err != nil {
		return fmt.Errorf("parse album completion: %w", err)
	}
	st, err := store.Open(db)
	if err != nil {
		return err
	}
	defer st.Close()
	logger := newLogger()
	now := time.Now().UTC()
	lastCatTS, err := st.MaxTSByDevice("catalog")
	if err != nil {
		return err
	}
	// Same catalog device and monotonic timestamp chain as import-catalog.
	baseTS, legacyFuture := catalogImportTime(lastCatTS, now)
	if legacyFuture {
		logger.Warn("catalog_last_ts_future", "last_catalog_ts", lastCatTS, "import_ts", baseTS)
	}
	acceptedTotal := 0
	duplicateTotal := 0
	var maxSeq int64
	const chunk = 500
	start := time.Now()
	for i := 0; i < len(records); i += chunk {
		end := i + chunk
		if end > len(records) {
			end = len(records)
		}
		ins := make([]protocol.OpInsert, 0, end-i)
		for j := i; j < end; j++ {
			rec := records[j]
			ins = append(ins, protocol.OpInsert{
				OpID:     rec.OpID,
				DeviceID: "catalog",
				TrackID:  rec.TrackID,
				TS:       baseTS,
				Payload:  string(rec.Set),
			})
		}
		accepted, duplicates, seq, err := st.InsertOps(ins, nowTS())
		if err != nil {
			return err
		}
		acceptedTotal += len(accepted)
		duplicateTotal += len(duplicates)
		maxSeq = seq
	}
	logger.Info("album_completion_imported",
		"records", stats.Records,
		"adds", stats.Adds,
		"updates", stats.Updates,
		"accepted", acceptedTotal,
		"duplicates", duplicateTotal,
		"max_seq", maxSeq,
		"duration_ms", time.Since(start).Milliseconds(),
	)
	result := map[string]any{
		"coverage":   stats,
		"records":    stats.Records,
		"adds":       stats.Adds,
		"updates":    stats.Updates,
		"accepted":   acceptedTotal,
		"duplicates": duplicateTotal,
		"max_seq":    maxSeq,
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}

func cmdBackup(args []string) error {
	flags, pos, err := parseArgs(args, "db")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: backup <dest.db>")
	}
	st, err := store.Open(dbPath(flags))
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.BackupTo(pos[0]); err != nil {
		return err
	}
	newLogger().Info("backup_created", "dest", pos[0])
	return nil
}

func parseBootstrapTokens(spec string) (map[string]string, error) {
	out := map[string]string{}
	parsePair := func(line string) error {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			return nil
		}
		dev, tok, ok := strings.Cut(line, "=")
		if !ok || !protocol.ValidDeviceID(dev) || len(tok) < 16 {
			return errors.New("token file/lines must be device_id=token")
		}
		out[dev] = tok
		return nil
	}
	path := spec
	if strings.HasPrefix(spec, "@") {
		path = strings.TrimPrefix(spec, "@")
	}
	if st, err := os.Stat(path); err == nil && !st.IsDir() {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if err := parsePair(sc.Text()); err != nil {
				return nil, err
			}
		}
		return out, sc.Err()
	}
	for _, item := range strings.Split(spec, ",") {
		if err := parsePair(item); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func cmdServe(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, args)
}

func optionalIntSetting(flags map[string]string, flagName, envName string) (int, bool, error) {
	val, ok := flags[flagName]
	if !ok {
		val = os.Getenv(envName)
		ok = val != ""
	}
	if !ok || val == "" {
		return 0, false, nil
	}
	n, err := strconv.Atoi(val)
	if err != nil {
		return 0, false, fmt.Errorf("invalid %s: %w", flagName, err)
	}
	if n < 0 {
		return 0, false, fmt.Errorf("%s must be >= 0", flagName)
	}
	return n, true, nil
}

func intSetting(flags map[string]string, flagName, envName string, def int) (int, error) {
	n, ok, err := optionalIntSetting(flags, flagName, envName)
	if err != nil {
		return 0, err
	}
	if !ok {
		return def, nil
	}
	return n, nil
}

func serveOptions(flags map[string]string) (api.Options, error) {
	opts := api.DefaultOptions()
	var err error
	if opts.UnauthPerMin, err = intSetting(flags, "rate-limit-unauth-per-min", "PONIFY_RATE_LIMIT_UNAUTH_PER_MIN", opts.UnauthPerMin); err != nil {
		return opts, err
	}
	if opts.DevicePerMin, err = intSetting(flags, "rate-limit-device-per-min", "PONIFY_RATE_LIMIT_DEVICE_PER_MIN", opts.DevicePerMin); err != nil {
		return opts, err
	}
	if common, ok, err := optionalIntSetting(flags, "rate-limit-burst", "PONIFY_RATE_LIMIT_BURST"); err != nil {
		return opts, err
	} else if ok {
		opts.UnauthBurst = common
		opts.DeviceBurst = common
	}
	if opts.UnauthBurst, err = intSetting(flags, "rate-limit-unauth-burst", "PONIFY_RATE_LIMIT_UNAUTH_BURST", opts.UnauthBurst); err != nil {
		return opts, err
	}
	if opts.DeviceBurst, err = intSetting(flags, "rate-limit-device-burst", "PONIFY_RATE_LIMIT_DEVICE_BURST", opts.DeviceBurst); err != nil {
		return opts, err
	}
	spec := flags["trusted-proxies"]
	if spec == "" {
		spec = flags["trust-proxy"]
	}
	if spec == "" {
		spec = os.Getenv("PONIFY_TRUSTED_PROXIES")
	}
	if spec == "" {
		spec = "127.0.0.1/32,::1/128"
	}
	if strings.EqualFold(strings.TrimSpace(spec), "none") {
		opts.TrustedProxies = nil
	} else {
		prefixes, err := api.ParseTrustedProxies(spec)
		if err != nil {
			return opts, fmt.Errorf("trusted-proxies: %w", err)
		}
		opts.TrustedProxies = prefixes
	}
	opts.AuthSecret = strSetting(flags, "auth-secret", "PONIFY_AUTH_SECRET")
	opts.TgBotToken = strSetting(flags, "tg-bot-token", "PONIFY_TG_BOT_TOKEN")
	opts.TgBotUsername = strSetting(flags, "tg-bot-username", "PONIFY_TG_BOT_USERNAME")
	opts.TgWebhookSecret = strSetting(flags, "tg-webhook-secret", "PONIFY_TG_WEBHOOK_SECRET")
	opts.TgAPIBaseURL = strSetting(flags, "tg-api-base-url", "PONIFY_TG_API_BASE_URL")
	if rawIDs := strSetting(flags, "allowed-tg-ids", "PONIFY_ALLOWED_TG_IDS"); rawIDs != "" {
		ids, err := parseAllowedTgIDs(rawIDs)
		if err != nil {
			return opts, fmt.Errorf("allowed-tg-ids: %w", err)
		}
		opts.AllowedTgIDs = ids
	}
	opts.NtfyPublicURL = strSetting(flags, "ntfy-public-url", "PONIFY_NTFY_PUBLIC_URL")
	opts.NtfyInternalURL = strSetting(flags, "ntfy-internal-url", "PONIFY_NTFY_INTERNAL_URL")
	opts.NtfyToken = strSetting(flags, "ntfy-token", "PONIFY_NTFY_TOKEN")

	if raw := strings.TrimSpace(os.Getenv("PONIFY_PROXY_ENABLED")); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return opts, fmt.Errorf("PONIFY_PROXY_ENABLED: %w", err)
		}
		opts.ProxyDisabled = !enabled
	}
	if v := strings.TrimSpace(os.Getenv("PONIFY_PROXY_YTDLP_BIN")); v != "" {
		opts.ProxyYtdlpBin = v
	}
	if opts.ProxyMaxGlobal, err = intSetting(flags, "proxy-max-global", "PONIFY_PROXY_MAX_GLOBAL", opts.ProxyMaxGlobal); err != nil {
		return opts, err
	}
	if opts.ProxyMaxPerUser, err = intSetting(flags, "proxy-max-per-user", "PONIFY_PROXY_MAX_PER_USER", opts.ProxyMaxPerUser); err != nil {
		return opts, err
	}
	if raw := strings.TrimSpace(os.Getenv("PONIFY_PROXY_CONNECT_TIMEOUT")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return opts, fmt.Errorf("invalid PONIFY_PROXY_CONNECT_TIMEOUT %q", raw)
		}
		opts.ProxyConnectTimeout = d
	}
	if raw := strings.TrimSpace(os.Getenv("PONIFY_PROXY_ALLOW_PRIVATE_UPSTREAM")); raw != "" {
		allow, err := strconv.ParseBool(raw)
		if err != nil {
			return opts, fmt.Errorf("PONIFY_PROXY_ALLOW_PRIVATE_UPSTREAM: %w", err)
		}
		opts.ProxyAllowPrivateUpstream = allow
	}
	if raw := strings.TrimSpace(os.Getenv("PONIFY_PROXY_YTSEARCH_ENABLED")); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return opts, fmt.Errorf("PONIFY_PROXY_YTSEARCH_ENABLED: %w", err)
		}
		opts.ProxyYtSearchDisabled = !enabled
	}
	if raw := strings.TrimSpace(os.Getenv("PONIFY_PROXY_RESOLVE_CACHE_TTL")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return opts, fmt.Errorf("invalid PONIFY_PROXY_RESOLVE_CACHE_TTL %q", raw)
		}
		opts.ProxyResolveCacheTTL = d
	}
	if raw := strings.TrimSpace(os.Getenv("PONIFY_PROXY_UPSTREAM_RETRIES")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return opts, fmt.Errorf("invalid PONIFY_PROXY_UPSTREAM_RETRIES %q: %w", raw, err)
		}
		if n < 1 {
			n = 1
		} else if n > 5 {
			n = 5
		}
		opts.ProxyUpstreamRetries = n
	}
	return opts, nil
}

func strSetting(flags map[string]string, flagName, envName string) string {
	if v := flags[flagName]; v != "" {
		return v
	}
	return os.Getenv(envName)
}

func parseAllowedTgIDs(spec string) ([]int64, error) {
	var ids []int64
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid telegram user id %q", part)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func serve(ctx context.Context, args []string) error {
	flags, pos, err := parseArgs(args, "addr", "db", "tokens",
		"rate-limit-unauth-per-min", "rate-limit-device-per-min", "rate-limit-burst",
		"rate-limit-unauth-burst", "rate-limit-device-burst", "trusted-proxies", "trust-proxy",
		"auth-secret", "tg-bot-token", "tg-bot-username", "tg-webhook-secret", "tg-api-base-url", "allowed-tg-ids",
		"ntfy-public-url", "ntfy-internal-url", "ntfy-token",
		"proxy-max-global", "proxy-max-per-user")
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return fmt.Errorf("serve: unexpected arguments: %v", pos)
	}
	opts, err := serveOptions(flags)
	if err != nil {
		return err
	}
	addr := flags["addr"]
	if addr == "" {
		addr = os.Getenv("PONIFY_ADDR")
	}
	if addr == "" {
		addr = "127.0.0.1:8787"
	}
	logger := newLogger()
	db := dbPath(flags)
	st, err := store.Open(db)
	if err != nil {
		return err
	}
	defer st.Close()
	bootstrap := flags["tokens"]
	if bootstrap == "" {
		bootstrap = os.Getenv("PONIFY_TOKENS")
	}
	if bootstrap != "" {
		pairs, err := parseBootstrapTokens(bootstrap)
		if err != nil {
			return err
		}
		for dev, tok := range pairs {
			created, err := st.BootstrapDeviceToken(dev, protocol.HashToken(tok), nowTS())
			if err != nil {
				return err
			}
			if created {
				logger.Info("token_bootstrapped", "device_id", dev)
			} else {
				logger.Info("token_bootstrap_skipped", "device_id", dev)
			}
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	srv := &http.Server{
		Handler:           api.New(st, logger, version, opts),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				nowUTC := now.UTC()
				if _, err := st.CleanupExpiredChallenges(
					protocol.FormatTS(nowUTC),
					protocol.FormatTS(nowUTC.Add(-time.Hour)),
				); err != nil {
					logger.Warn("auth_cleanup_error", "error", err)
				}
				if _, err := st.CleanupExpiredCommands(protocol.FormatTS(nowUTC.Add(-time.Hour))); err != nil {
					logger.Warn("connect_cleanup_error", "error", err)
				}
			}
		}
	}()
	logger.Info("server_started",
		"addr", ln.Addr().String(),
		"db", db,
		"version", version,
		"rate_limit_unauth_per_min", opts.UnauthPerMin,
		"rate_limit_device_per_min", opts.DevicePerMin,
		"rate_limit_unauth_burst", opts.UnauthBurst,
		"rate_limit_device_burst", opts.DeviceBurst,
		"trusted_proxies", len(opts.TrustedProxies),
		"auth_telegram_enabled", opts.TgBotToken != "" && opts.TgBotUsername != "" && opts.TgWebhookSecret != "",
		"allowed_tg_ids_count", len(opts.AllowedTgIDs),
		"proxy_download_enabled", !opts.ProxyDisabled,
	)
	select {
	case <-ctx.Done():
		logger.Info("server_stopping")
	case err := <-errCh:
		<-cleanupDone
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		<-cleanupDone
		logger.Error("shutdown_error", "error", err)
		return err
	}
	<-cleanupDone
	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	logger.Info("server_stopped")
	return nil
}
