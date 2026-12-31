package executors

import (
	"io"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

const progressLogInterval = 600 * time.Millisecond

type progressReporter struct {
	log        *slog.Logger
	track      model.Track
	recipeType string

	mu       sync.Mutex
	lastEmit time.Time
}

func newProgressReporter(log *slog.Logger, track model.Track, recipeType string) *progressReporter {
	return &progressReporter{
		log:        log,
		track:      track,
		recipeType: recipeType,
	}
}

func (r *progressReporter) emit(downloaded, total int64, percent int, speedBps, etaSec int64) {
	if r == nil || r.log == nil {
		return
	}
	now := time.Now()
	r.mu.Lock()
	if !r.lastEmit.IsZero() && now.Sub(r.lastEmit) < progressLogInterval {
		r.mu.Unlock()
		return
	}
	r.lastEmit = now
	r.mu.Unlock()

	if percent < 0 && total > 0 && downloaded >= 0 {
		percent = int((downloaded * 100) / total)
	}
	if percent > 100 {
		percent = 100
	}
	if etaSec < 0 && total > downloaded && speedBps > 0 {
		etaSec = (total - downloaded) / speedBps
	}

	r.log.Info("прогресс загрузки",
		"isrc", r.track.Label(),
		"id", r.track.ID,
		"recipe_type", r.recipeType,
		"downloaded_bytes", downloaded,
		"total_bytes", total,
		"percent", percent,
		"speed_bps", speedBps,
		"eta_sec", etaSec,
	)
}

type progressReader struct {
	r         io.Reader
	offset    int64
	total     int64
	readBytes int64
	startedAt time.Time
	lastAt    time.Time
	lastBytes int64
	speedBps  int64
	reporter  *progressReporter
	onRead    func(n int)
}

func newProgressReader(r io.Reader, offset, total int64, reporter *progressReporter, onRead func(n int)) *progressReader {
	now := time.Now()
	return &progressReader{
		r:         r,
		offset:    offset,
		total:     total,
		startedAt: now,
		lastAt:    now,
		reporter:  reporter,
		onRead:    onRead,
	}
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.r.Read(p)
	if n > 0 {
		if pr.onRead != nil {
			pr.onRead(n)
		}
		pr.readBytes += int64(n)
		now := time.Now()
		if dt := now.Sub(pr.lastAt); dt >= 250*time.Millisecond {
			delta := pr.readBytes - pr.lastBytes
			pr.speedBps = int64(float64(delta) / dt.Seconds())
			pr.lastAt = now
			pr.lastBytes = pr.readBytes
		} else if pr.speedBps == 0 {
			if totalDt := now.Sub(pr.startedAt); totalDt > 0 {
				pr.speedBps = int64(float64(pr.readBytes) / totalDt.Seconds())
			}
		}
		downloaded := pr.offset + pr.readBytes
		percent := -1
		if pr.total > 0 {
			percent = int((downloaded * 100) / pr.total)
		}
		etaSec := int64(-1)
		if pr.total > downloaded && pr.speedBps > 0 {
			etaSec = (pr.total - downloaded) / pr.speedBps
		}
		pr.reporter.emit(downloaded, pr.total, percent, pr.speedBps, etaSec)
	}
	return n, err
}

var (
	ytPctRE   = regexp.MustCompile(`(\d+(?:\.\d+)?)%`)
	ytTotalRE = regexp.MustCompile(`\bof\s+~?\s*([0-9]+(?:\.[0-9]+)?\s*[KMGTP]?i?B)\b`)
	ytSpeedRE = regexp.MustCompile(`\bat\s+([0-9]+(?:\.[0-9]+)?\s*[KMGTP]?i?B)/s\b`)
	ytETARE   = regexp.MustCompile(`\bETA\s+(\d+:\d+(?::\d+)?)\b`)
)

type ytdlpProgress struct {
	percent         int
	downloadedBytes int64
	totalBytes      int64
	speedBps        int64
	etaSec          int64
}

func parseYTDLPProgress(line string) (ytdlpProgress, bool) {
	mPct := ytPctRE.FindStringSubmatch(line)
	if mPct == nil {
		return ytdlpProgress{}, false
	}
	pct, err := strconv.ParseFloat(mPct[1], 64)
	if err != nil || math.IsNaN(pct) || math.IsInf(pct, 0) {
		return ytdlpProgress{}, false
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	out := ytdlpProgress{
		percent: int(math.Round(pct)),
		etaSec:  -1,
	}
	if mTot := ytTotalRE.FindStringSubmatch(line); mTot != nil {
		if b, ok := parseByteSize(mTot[1]); ok {
			out.totalBytes = b
			out.downloadedBytes = int64(math.Round((pct / 100.0) * float64(b)))
		}
	}
	if mSpd := ytSpeedRE.FindStringSubmatch(line); mSpd != nil {
		if b, ok := parseByteSize(mSpd[1]); ok {
			out.speedBps = b
		}
	}
	if mETA := ytETARE.FindStringSubmatch(line); mETA != nil {
		if s, ok := parseETASeconds(mETA[1]); ok {
			out.etaSec = s
		}
	}
	if out.etaSec < 0 && out.totalBytes > out.downloadedBytes && out.speedBps > 0 {
		out.etaSec = (out.totalBytes - out.downloadedBytes) / out.speedBps
	}
	return out, true
}

func parseByteSize(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	i := 0
	for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == '.') {
		i++
	}
	if i == 0 {
		return 0, false
	}
	val, err := strconv.ParseFloat(s[:i], 64)
	if err != nil || val < 0 {
		return 0, false
	}
	unit := strings.ToUpper(strings.TrimSpace(s[i:]))
	var mult float64 = 1
	switch unit {
	case "", "B":
		mult = 1
	case "K", "KB":
		mult = 1000
	case "KIB":
		mult = 1024
	case "M", "MB":
		mult = 1000 * 1000
	case "MIB":
		mult = 1024 * 1024
	case "G", "GB":
		mult = 1000 * 1000 * 1000
	case "GIB":
		mult = 1024 * 1024 * 1024
	case "T", "TB":
		mult = 1000 * 1000 * 1000 * 1000
	case "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0, false
	}
	return int64(math.Round(val * mult)), true
}

func parseETASeconds(raw string) (int64, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	var total int64
	for _, p := range parts {
		v, err := strconv.ParseInt(p, 10, 64)
		if err != nil || v < 0 {
			return 0, false
		}
		total = total*60 + v
	}
	return total, true
}
