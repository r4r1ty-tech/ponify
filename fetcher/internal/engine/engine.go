// Package engine управляет очередью: выборка недостающих треков, рецепты, ретраи, проверка, импорт и state.
package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/executors"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/importer"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/manifest"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/state"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/tagwriter"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/verify"
)

// Engine — исполнитель синхронизации очереди.
type Engine struct {
	Cfg         config.Config
	Store       *state.Store
	Verifier    *verify.Verifier
	Tagger      *tagwriter.Tagger
	Importer    *importer.Importer
	Executors   map[string]executors.Executor
	Log         *slog.Logger
	Library     string
	Incoming    string
	DryRun      bool
	Only        string
	Limit       int
	RetryManual bool
	Force       bool
	Now         func() time.Time
}

// Summary — итоги одного прохода.
type Summary struct {
	Active         int `json:"active"`
	Present        int `json:"present"`
	Candidates     int `json:"candidates"`
	Processed      int `json:"processed"`
	Done           int `json:"done"`
	NeedsManual    int `json:"needs_manual"`
	Failed         int `json:"failed"`
	RetryScheduled int `json:"retry_scheduled"`
	Skipped        int `json:"skipped"`
	Canceled       int `json:"canceled"`
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Backoff вычисляет задержку перед повтором (экспоненциально, с потолком).
func (e *Engine) Backoff(n int) time.Duration {
	if n < 1 {
		n = 1
	}
	base := e.Cfg.Retry.BaseDelay.D()
	maxDelay := e.Cfg.Retry.MaxDelay.D()
	if base <= 0 {
		base = time.Second
	}
	if maxDelay < base {
		maxDelay = base
	}
	delay := base
	for i := 1; i < n; i++ {
		if delay > maxDelay/2 {
			return maxDelay
		}
		delay *= 2
	}
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

// RunPass обрабатывает один снимок манифеста.
func (e *Engine) RunPass(ctx context.Context, tracks []model.Track) (Summary, error) {
	var sum Summary
	seen := map[string]bool{}
	var active []model.Track
	for _, t := range tracks {
		if t.Deleted {
			continue
		}
		if t.ID == "" {
			t.ID = "trk_" + t.ISRC
		}
		if t.ID == "" || t.ID == "trk_" {
			continue
		}
		if seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		if !e.matchOnly(t) {
			continue
		}
		active = append(active, t)
	}
	sort.SliceStable(active, func(i, j int) bool {
		return active[i].ID < active[j].ID
	})
	sum.Active = len(active)
	dirty := false
	if !e.DryRun {
		if cerr := e.cleanupPending(ctx); cerr != nil {
			return sum, cerr
		}
	}

	for _, track := range active {
		if ctx.Err() != nil {
			sum.Canceled++
			break
		}
		rec := e.Store.Get(track.ID)
		present, upd, perr := e.checkLocal(ctx, track, rec)
		if perr != nil {
			e.Log.Warn("проверка локального файла", "isrc", track.Label(), "error", perr.Error())
		}
		if present {
			sum.Present++
			if upd != nil && !e.DryRun {
				if rec == nil || rec.Status != model.StatusDone || rec.SHA256 != upd.SHA256 ||
					rec.ImportedPath != upd.ImportedPath || rec.MtimeUnixNano != upd.MtimeUnixNano ||
					rec.SizeBytes != upd.SizeBytes || rec.ManifestSHA256 != upd.ManifestSHA256 ||
					rec.ManifestSizeBytes != upd.ManifestSizeBytes {
					if err := e.Store.Set(track.ID, upd); err != nil {
						return sum, err
					}
					dirty = true
				}
			}
			if e.DryRun && rec != nil && rec.Status != model.StatusDone {
				e.Log.Info("dry-run: трек уже есть локально", "isrc", track.Label(), "path", track.Path)
			}
			continue
		}

		// Трека нет локально — работаем с очередью.
		now := e.now()
		cur := &state.Record{Status: model.StatusPending}
		if rec != nil {
			cp := *rec
			cur = &cp
		}
		switch cur.Status {
		case model.StatusDone:
			cur.Status = model.StatusPending
			cur.RecipeIndex = 0
			cur.Attempts = 0
			cur.Cycles = 0
			cur.NextRetryAt = time.Time{}
			cur.LastError = "локальный файл отсутствует"
			cur.DoneAt = nil
			e.Log.Info("локальный файл исчез, возвращаю в очередь", "isrc", track.Label())
		case model.StatusNeedsManual:
			if !e.RetryManual && !e.Force {
				sum.Skipped++
				e.ensureRecord(&dirty, track, rec, cur)
				continue
			}
			cur = &state.Record{ISRC: track.ISRC, Status: model.StatusPending}
		case model.StatusFailed:
			if !e.Force && cur.NextRetryAt.After(now) {
				sum.Skipped++
				e.ensureRecord(&dirty, track, rec, cur)
				continue
			}
			cur.Status = model.StatusPending
			cur.RecipeIndex = 0
			cur.Attempts = 0
			cur.NextRetryAt = time.Time{}
		case model.StatusPending:
			if !e.Force && cur.NextRetryAt.After(now) {
				sum.Skipped++
				e.ensureRecord(&dirty, track, rec, cur)
				continue
			}
			cur.NextRetryAt = time.Time{}
		default:
			// searching/downloading/verifying/importing — следы прерванного процесса.
			cur.Status = model.StatusPending
			cur.NextRetryAt = time.Time{}
		}
		cur.ISRC = track.ISRC
		sum.Candidates++

		if e.Limit > 0 && sum.Processed >= e.Limit {
			// Лимит на попытки в этом проходе; трек остаётся pending.
			cur.Status = model.StatusPending
			e.ensureRecord(&dirty, track, rec, cur)
			continue
		}

		recipes := e.selectRecipes(track)
		if len(recipes) == 0 {
			if e.DryRun {
				e.Log.Info("dry-run: нет рецептов источника", "isrc", track.Label())
				sum.Processed++
				continue
			}
			cur.Status = model.StatusNeedsManual
			cur.LastError = "нет рецептов источника"
			cur.NextRetryAt = time.Time{}
			if serr := e.save(track.ID, cur); serr != nil {
				return sum, serr
			}
			sum.Processed++
			sum.NeedsManual++
			e.Log.Warn("трек помечен needs_manual: нет рецептов", "isrc", track.Label())
			continue
		}
		if cur.RecipeIndex < 0 || cur.RecipeIndex >= len(recipes) {
			cur.RecipeIndex = 0
		}
		if e.DryRun {
			r := recipes[cur.RecipeIndex]
			e.Log.Info("dry-run: трек будет обработан",
				"isrc", track.Label(), "status", cur.Status, "recipe_index", cur.RecipeIndex,
				"recipe_type", r.Type, "recipes_total", len(recipes))
			sum.Processed++
			continue
		}
		if serr := e.save(track.ID, cur); serr != nil {
			return sum, serr
		}
		outcome, err := e.processTrack(ctx, track, cur, recipes)
		if err != nil {
			return sum, err
		}
		sum.Processed++
		switch outcome {
		case "done":
			sum.Done++
		case "needs_manual":
			sum.NeedsManual++
		case "failed":
			sum.Failed++
		case "retry":
			sum.RetryScheduled++
		case "canceled":
			sum.Canceled++
		}
		if ctx.Err() != nil {
			break
		}
	}
	if !e.DryRun && e.Store != nil {
		if dirty || sum.Candidates > 0 || sum.Present > 0 {
			if err := e.Store.Save(); err != nil {
				return sum, err
			}
		}
	}
	e.Log.Info("проход завершён",
		"active", sum.Active, "present", sum.Present, "candidates", sum.Candidates,
		"processed", sum.Processed, "done", sum.Done, "needs_manual", sum.NeedsManual,
		"failed", sum.Failed, "retry_scheduled", sum.RetryScheduled, "skipped", sum.Skipped,
		"canceled", sum.Canceled, "dry_run", e.DryRun)
	return sum, nil
}

func (e *Engine) ensureRecord(dirty *bool, track model.Track, old, cur *state.Record) {
	if e.DryRun {
		return
	}
	if old == nil || old.Status != cur.Status || old.NextRetryAt != cur.NextRetryAt ||
		old.RecipeIndex != cur.RecipeIndex || old.Attempts != cur.Attempts || old.LastError != cur.LastError {
		cur.UpdatedAt = e.now()
		if err := e.Store.Set(track.ID, cur); err != nil {
			e.Log.Error("сохранение записи в state", "isrc", track.Label(), "error", err.Error())
			return
		}
		*dirty = true
	}
}

func (e *Engine) matchOnly(t model.Track) bool {
	if strings.TrimSpace(e.Only) == "" {
		return true
	}
	// --only принимает один ISRC/ID или список через запятую (альбом/несколько треков).
	for _, part := range strings.Split(e.Only, ",") {
		o := strings.ToUpper(strings.TrimSpace(part))
		if o == "" {
			continue
		}
		if strings.EqualFold(t.ISRC, o) || strings.EqualFold(t.ID, o) {
			return true
		}
		// Позволим также trk_<ISRC> при --only <ISRC>.
		if strings.EqualFold(t.ID, "trk_"+o) {
			return true
		}
	}
	return false
}

func (e *Engine) save(id string, rec *state.Record) error {
	rec.UpdatedAt = e.now()
	if err := e.Store.Set(id, rec); err != nil {
		e.Log.Error("сохранение записи в state", "isrc", rec.ISRC, "error", err.Error())
		return err
	}
	if err := e.Store.Save(); err != nil {
		e.Log.Error("сохранение state", "isrc", rec.ISRC, "error", err.Error())
		return err
	}
	return nil
}

func clearTorrentHashIfSwitched(rec *state.Record, oldIndex int) {
	if rec != nil && rec.RecipeIndex != oldIndex {
		rec.TorrentHash = ""
	}
}

func (e *Engine) restoreTorrentHash(exec executors.Executor, track model.Track, recipe model.Recipe, rec *state.Record) {
	if rec == nil || rec.TorrentHash == "" {
		return
	}
	if hp, ok := exec.(executors.TorrentHashProvider); ok {
		hp.RestoreHash(track, recipe, rec.TorrentHash)
	}
}

func (e *Engine) resolvedTorrentHash(exec executors.Executor, track model.Track, recipe model.Recipe) string {
	if hp, ok := exec.(executors.TorrentHashProvider); ok {
		if h := hp.ResolvedHash(track, recipe); h != "" {
			return h
		}
	}
	if strings.EqualFold(strings.TrimSpace(recipe.Type), "torrent") {
		return strings.ToLower(strings.TrimSpace(recipe.InfoHash))
	}
	return ""
}

// cleanupAfterFetch вызывает Cleaner и при ошибке сохраняет хеш для повторной остановки.
func (e *Engine) cleanupAfterFetch(track model.Track, recipe model.Recipe, exec executors.Executor, rec *state.Record) error {
	cleaner, ok := exec.(executors.Cleaner)
	if !ok {
		return nil
	}
	cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := cleaner.Cleanup(cctx, track, recipe); err != nil {
		e.Log.Warn("пост-импортная очистка", "isrc", track.Label(), "recipe_type", recipe.Type, "error", err.Error())
		hash := rec.TorrentHash
		if hash == "" {
			hash = e.resolvedTorrentHash(exec, track, recipe)
		}
		if hash != "" {
			rec.CleanupHash = hash
		}
		return err
	}
	rec.CleanupHash = ""
	e.Log.Debug("очистка торрента/рецепта выполнена", "isrc", track.Label(), "recipe_type", recipe.Type)
	return nil
}

// cleanupPending при первой возможности повторяет stop/delete торрентов, очистка которых не удалась.
func (e *Engine) cleanupPending(ctx context.Context) error {
	if e.DryRun || e.Store == nil {
		return nil
	}
	hc, ok := e.Executors["torrent"].(executors.HashCleaner)
	if !ok {
		return nil
	}
	snap := e.Store.Snapshot()
	var ids []string
	for id, rec := range snap {
		if rec.CleanupHash != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	changed := false
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		rec := e.Store.Get(id)
		if rec == nil || rec.CleanupHash == "" {
			continue
		}
		hash := rec.CleanupHash
		cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := hc.CleanupHash(cctx, hash)
		cancel()
		if err != nil {
			e.Log.Warn("повторная очистка торрента", "id", id, "isrc", rec.ISRC, "hash", hash, "error", err.Error())
			continue
		}
		rec.CleanupHash = ""
		rec.UpdatedAt = e.now()
		if err := e.Store.Set(id, rec); err != nil {
			e.Log.Error("сохранение записи при повторной очистке", "id", id, "error", err.Error())
			return err
		}
		changed = true
		e.Log.Info("повторная очистка торрента выполнена", "id", id, "isrc", rec.ISRC, "hash", hash)
	}
	if changed {
		if err := e.Store.Save(); err != nil {
			e.Log.Error("сохранение state после повторной очистки", "error", err.Error())
			return err
		}
	}
	return nil
}

func (e *Engine) processTrack(ctx context.Context, track model.Track, rec *state.Record, recipes []model.Recipe) (string, error) {
	for rec.RecipeIndex < len(recipes) {
		recipe := recipes[rec.RecipeIndex]
		workDir := filepath.Join(e.Incoming, ".work", workDirName(track.ID, rec.RecipeIndex, recipe))
		var attemptErr error
		fetched := false
		exec, ok := e.Executors[recipe.Type]
		pref := e.qualityPreference()
		switch {
		case !ok || recipe.Type == "manual":
			attemptErr = model.Manual("рецепт %q требует ручного разбора", recipe.Type)
		case isLossyOnlyRecipeType(recipe.Type) && executors.RecipePromisesLossless(recipe.Quality):
			attemptErr = model.Manual("%s: рецепт обещает lossless (%s), но источник только lossy", recipe.Type, recipe.Quality)
		case pref == config.QualityLossless && (isLossyOnlyRecipeType(recipe.Type) || isLossyRecipe(recipe)):
			// При строгой политике lossless отклоняем lossy-рецепты до запуска без ретраев.
			attemptErr = model.Manual("lossless_unavailable: %s даёт только lossy при quality=lossless", recipe.Type)
		}
		if attemptErr == nil {
			e.restoreTorrentHash(exec, track, recipe, rec)
			rec.Status = model.StatusSearching
			rec.LastError = ""
			if err := e.save(track.ID, rec); err != nil {
				return "", err
			}
			progress := func(st model.Status) {
				if st == "" || st == rec.Status {
					return
				}
				rec.Status = st
				if err := e.save(track.ID, rec); err != nil {
					e.Log.Error("сохранение state при смене статуса", "isrc", track.Label(), "error", err.Error())
				}
			}
			e.Log.Info("старт загрузки", "isrc", track.Label(), "recipe_type", recipe.Type, "recipe_index", rec.RecipeIndex, "attempt", rec.Attempts+1)
			res, ferr := exec.Fetch(ctx, track, recipe, workDir, progress)
			if ferr != nil {
				attemptErr = ferr
			} else {
				fetched = true
				if hash := e.resolvedTorrentHash(exec, track, recipe); hash != "" {
					rec.TorrentHash = hash
					// Пока импорт/очистка не завершены, хеш считается ожидающим stop (переживает рестарт).
					rec.CleanupHash = hash
					if hp, ok := exec.(executors.TorrentHashProvider); ok {
						hp.RestoreHash(track, recipe, hash)
					}
				}
				rec.Status = model.StatusVerifying
				if err := e.save(track.ID, rec); err != nil {
					return "", err
				}
				verifyTrack := track
				if pref != config.QualityLossless && isLossyRecipe(recipe) && isLosslessFormat(track.Format) {
					verifyTrack.Format = ""
				}
				media, verr := e.Verifier.Verify(ctx, verifyTrack, res.Path)
				if verr != nil {
					attemptErr = fmt.Errorf("проверка: %w", verr)
				} else {
					if isLossyOnlyRecipeType(recipe.Type) {
						// YouTube/SoundCloud — всегда lossy-источник, даже если контейнер/транскод выглядит lossless.
						media.Lossy = true
					}
					rel := strings.TrimSpace(track.Path)
					if pref == config.QualityLossless && media.Lossy {
						attemptErr = model.Manual("lossless_unavailable: фактический кодек %s lossy при quality=lossless", media.Codec)
					} else if pref != config.QualityLossy && executors.RecipePromisesLossless(recipe.Quality) && media.Lossy {
						attemptErr = fmt.Errorf("рецепт обещает lossless (%s), но фактический кодек %s lossy", recipe.Quality, media.Codec)
					} else {
						if rel == "" {
							rel = manifest.DerivePath(track, media.Format)
						}
						if _, _, perr := e.Importer.ResolveTarget(rel); perr != nil {
							attemptErr = fmt.Errorf("некорректный путь %q: %w", rel, perr)
						} else {
							manifestSHA := ""
							manifestSize := int64(0)
							if e.Cfg.Tagging.Enabled {
								preTagSHA := media.SHA256
								preTagSize := media.SizeBytes
								tg := e.Tagger
								if tg == nil {
									tg = tagwriter.New(e.Cfg.Tagging, e.Log)
								}
								tagRes, terr := tg.Tag(ctx, track, res.Path)
								if terr != nil {
									if ctx.Err() != nil {
										attemptErr = ctx.Err()
									} else {
										// Ошибка тегирования не отменяет импорт: аудио уже проверено.
										e.Log.Warn("запись тегов/обложки не удалась, импортирую без них",
											"isrc", track.Label(), "error", terr.Error())
									}
								} else if tagRes.Tagged {
									if st, serr := os.Stat(res.Path); serr != nil {
										media.SizeBytes = 0
										e.Log.Warn("stat после тегирования", "isrc", track.Label(), "error", serr.Error())
									} else if sum, herr := sha256File(ctx, res.Path); herr != nil {
										media.SizeBytes = 0
										e.Log.Warn("sha256 после тегирования", "isrc", track.Label(), "error", herr.Error())
									} else {
										media.SizeBytes = st.Size()
										media.SHA256 = sum
										if preTagSHA != "" && !strings.EqualFold(preTagSHA, sum) {
											manifestSHA = preTagSHA
										}
										if preTagSize > 0 && preTagSize != st.Size() {
											manifestSize = preTagSize
										}
									}
								}
							}
							if attemptErr == nil {
								rec.Status = model.StatusImporting
								if err := e.save(track.ID, rec); err != nil {
									return "", err
								}
								dest, ierr := e.Importer.Import(ctx, res.Path, rel, media)
								if ierr != nil {
									attemptErr = fmt.Errorf("импорт: %w", ierr)
								} else {
									st, serr := os.Stat(dest)
									if serr != nil {
										attemptErr = fmt.Errorf("stat после импорта: %w", serr)
									} else {
										now := e.now()
										doneRec := &state.Record{
											ISRC:              track.ISRC,
											Status:            model.StatusDone,
											ImportedPath:      rel,
											SourceType:        recipe.Type,
											TorrentHash:       rec.TorrentHash,
											CleanupHash:       rec.CleanupHash,
											SHA256:            media.SHA256,
											ManifestSHA256:    manifestSHA,
											ManifestSizeBytes: manifestSize,
											SizeBytes:         media.SizeBytes,
											MtimeUnixNano:     st.ModTime().UnixNano(),
											Codec:             media.Codec,
											Format:            media.Format,
											SampleRate:        media.SampleRate,
											Channels:          media.Channels,
											Bits:              media.Bits,
											DurationMS:        media.DurationMS,
											Lossy:             media.Lossy,
											DoneAt:            &now,
										}
										if err := e.save(track.ID, doneRec); err != nil {
											return "", err
										}
										_ = e.cleanupAfterFetch(track, recipe, exec, doneRec)
										if err := e.save(track.ID, doneRec); err != nil {
											return "", err
										}
										e.removeTrackWorkdirs(track.ID)
										e.Log.Info("трек импортирован",
											"isrc", track.Label(), "path", rel, "source", recipe.Type,
											"codec", media.Codec, "lossy", media.Lossy, "size", media.SizeBytes)
										return "done", nil
									}
								}
							}
						}
					}
				}
			}
		}

		if attemptErr == nil {
			attemptErr = errors.New("неизвестная ошибка")
		}
		if fetched {
			// Fetch уже завершился: при ошибке verify/import торрент нельзя оставлять сидировать.
			_ = e.cleanupAfterFetch(track, recipe, exec, rec)
		}
		if ctx.Err() != nil {
			rec.Status = model.StatusPending
			rec.LastError = attemptErr.Error()
			rec.NextRetryAt = time.Time{}
			if err := e.save(track.ID, rec); err != nil {
				return "", err
			}
			return "canceled", nil
		}
		if model.IsManual(attemptErr) {
			rec.Attempts = 0
			rec.LastError = attemptErr.Error()
			oldIndex := rec.RecipeIndex
			rec.RecipeIndex++
			rec.NextRetryAt = time.Time{}
			e.removeTrackWorkdirs(track.ID)
			if rec.RecipeIndex >= len(recipes) {
				rec.RecipeIndex = 0
				clearTorrentHashIfSwitched(rec, oldIndex)
				rec.Status = model.StatusNeedsManual
				if err := e.save(track.ID, rec); err != nil {
					return "", err
				}
				e.Log.Warn("трек требует ручного разбора", "isrc", track.Label(), "recipe_type", recipe.Type, "reason", attemptErr.Error())
				return "needs_manual", nil
			}
			clearTorrentHashIfSwitched(rec, oldIndex)
			rec.Status = model.StatusPending
			if err := e.save(track.ID, rec); err != nil {
				return "", err
			}
			e.Log.Info("рецепт требует ручного разбора, пробуем следующий",
				"isrc", track.Label(), "recipe_type", recipe.Type, "reason", attemptErr.Error())
			continue
		}
		rec.Attempts++
		rec.LastError = attemptErr.Error()
		rec.NextRetryAt = time.Time{}
		if rec.Attempts >= e.Cfg.Retry.MaxAttempts {
			e.Log.Warn("рецепт исчерпал попытки", "isrc", track.Label(), "recipe_type", recipe.Type,
				"attempts", rec.Attempts, "error", attemptErr.Error())
			oldIndex := rec.RecipeIndex
			rec.RecipeIndex++
			rec.Attempts = 0
			e.removeTrackWorkdirs(track.ID)
			if rec.RecipeIndex >= len(recipes) {
				rec.RecipeIndex = 0
				clearTorrentHashIfSwitched(rec, oldIndex)
				rec.Cycles++
				rec.Status = model.StatusFailed
				rec.NextRetryAt = e.now().Add(e.Backoff(rec.Cycles))
				if err := e.save(track.ID, rec); err != nil {
					return "", err
				}
				return "failed", nil
			}
			clearTorrentHashIfSwitched(rec, oldIndex)
			rec.Status = model.StatusPending
			if err := e.save(track.ID, rec); err != nil {
				return "", err
			}
			continue
		}
		rec.Status = model.StatusPending
		rec.NextRetryAt = e.now().Add(e.Backoff(rec.Attempts))
		if err := e.save(track.ID, rec); err != nil {
			return "", err
		}
		e.Log.Warn("ошибка попытки, возврат в очередь с backoff",
			"isrc", track.Label(), "recipe_type", recipe.Type, "attempt", rec.Attempts,
			"next_retry_in", e.Backoff(rec.Attempts).String(), "error", attemptErr.Error())
		return "retry", nil
	}
	rec.Status = model.StatusFailed
	if err := e.save(track.ID, rec); err != nil {
		return "", err
	}
	return "failed", nil
}

func recipeHash(recipe model.Recipe) string {
	data, err := json.Marshal(recipe)
	if err != nil {
		return "nohash"
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func workDirName(trackID string, recipeIndex int, recipe model.Recipe) string {
	return sanitizeWorkName(trackID) + "-" + strconv.Itoa(recipeIndex) + "-" + recipeHash(recipe)
}

// removeTrackWorkdirs удаляет все рабочие каталоги трека (включая старые рецепты).
func (e *Engine) removeTrackWorkdirs(trackID string) {
	base := filepath.Join(e.Incoming, ".work")
	prefix := sanitizeWorkName(trackID) + "-"
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, entry := range entries {
		rest, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || !isWorkDirSuffix(rest) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(base, entry.Name()))
	}
}

// isWorkDirSuffix проверяет формат "<recipeIndex>-<hash8hex>" (ровно 2 части, hash 16 hex).
func isWorkDirSuffix(rest string) bool {
	parts := strings.Split(rest, "-")
	if len(parts) != 2 || parts[0] == "" || len(parts[1]) != 16 {
		return false
	}
	for _, r := range parts[0] {
		if r < '0' || r > '9' {
			return false
		}
	}
	for _, r := range parts[1] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func isLosslessFormat(format string) bool {
	return executors.IsLosslessFormat(format)
}

// isLossyOnlyRecipeType сообщает, что источник отдаёт только lossy-аудио (yt-dlp-раннер).
func isLossyOnlyRecipeType(recipeType string) bool {
	switch strings.ToLower(strings.TrimSpace(recipeType)) {
	case "youtube", "soundcloud":
		return true
	default:
		return false
	}
}

func isLossyRecipe(r model.Recipe) bool {
	if isLossyOnlyRecipeType(r.Type) {
		return true
	}
	if executors.RecipePromisesLossy(r.Quality) {
		return true
	}
	if executors.RecipePromisesLossless(r.Quality) {
		return false
	}
	if strings.EqualFold(r.Type, "http") && r.URL != "" {
		lower := strings.ToLower(r.URL)
		for _, ext := range []string{".mp3", ".opus", ".m4a", ".aac", ".ogg", ".vorbis"} {
			if strings.Contains(lower, ext) {
				return true
			}
		}
	}
	return false
}

func (e *Engine) qualityPreference() string {
	switch strings.ToLower(strings.TrimSpace(e.Cfg.QualityPreference)) {
	case config.QualityLossless:
		return config.QualityLossless
	case config.QualityLossy:
		return config.QualityLossy
	default:
		return config.QualityBest
	}
}

func (e *Engine) selectRecipes(track model.Track) []model.Recipe {
	recipes := track.Recipes()
	if len(recipes) <= 1 {
		return recipes
	}
	switch e.qualityPreference() {
	case config.QualityBest:
		sort.SliceStable(recipes, func(i, j int) bool {
			return !isLossyRecipe(recipes[i]) && isLossyRecipe(recipes[j])
		})
	case config.QualityLossy:
		sort.SliceStable(recipes, func(i, j int) bool {
			return isLossyRecipe(recipes[i]) && !isLossyRecipe(recipes[j])
		})
	}
	return recipes
}

func sanitizeWorkName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		out = "track"
	}
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}

func (e *Engine) checkLocal(ctx context.Context, track model.Track, rec *state.Record) (bool, *state.Record, error) {
	rel := ""
	if strings.TrimSpace(track.Path) != "" {
		rel = track.Path
	} else if rec != nil && rec.ImportedPath != "" {
		rel = rec.ImportedPath
	}
	if rel == "" {
		return false, nil, nil
	}
	cleanRel, rerr := manifest.SafeRelPath(rel)
	if rerr != nil {
		return false, nil, fmt.Errorf("путь трека %q: %w", rel, rerr)
	}
	dest, _, err := e.Importer.ResolveTarget(cleanRel)
	if err != nil {
		return false, nil, err
	}
	st, err := os.Stat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return false, nil, nil
	}
	recDone := rec != nil && rec.Status == model.StatusDone && rec.ImportedPath == cleanRel
	// Файл мог быть протегирован после проверки: манифестные sha256/size_bytes относятся к
	// исходнику до записи тегов; они сохранены в manifest_sha256/manifest_size_bytes.
	// Каждое указанное в манифесте поле сверяется отдельно (sha и size не подменяют друг друга).
	// Быстрый путь: файл не менялся с момента импорта/проверки.
	if recDone && rec.SizeBytes == st.Size() && rec.MtimeUnixNano == st.ModTime().UnixNano() && rec.SHA256 != "" {
		shaOK := track.SHA256 == "" || strings.EqualFold(track.SHA256, rec.SHA256) ||
			(rec.ManifestSHA256 != "" && strings.EqualFold(track.SHA256, rec.ManifestSHA256))
		sizeOK := track.SizeBytes == 0 || track.SizeBytes == rec.SizeBytes ||
			(rec.ManifestSizeBytes > 0 && track.SizeBytes == rec.ManifestSizeBytes)
		if shaOK && sizeOK {
			cp := *rec
			return true, &cp, nil
		}
	}
	// В медленном пути manifest-сравнение допустимо только если на диске всё ещё тот самый
	// протегированный файл (совпадают фактические sum и размер с записью state).
	if track.SizeBytes > 0 && track.SizeBytes != st.Size() {
		possibleTagged := recDone && rec.SizeBytes == st.Size() &&
			rec.ManifestSizeBytes > 0 && track.SizeBytes == rec.ManifestSizeBytes
		if !possibleTagged {
			return false, nil, nil
		}
	}
	sum, err := sha256File(ctx, dest)
	if err != nil {
		return false, nil, err
	}
	diskMatchesRecord := recDone && rec.SHA256 != "" &&
		strings.EqualFold(sum, rec.SHA256) && rec.SizeBytes == st.Size()
	shaOK := track.SHA256 == "" || strings.EqualFold(track.SHA256, sum) ||
		(diskMatchesRecord && rec.ManifestSHA256 != "" && strings.EqualFold(track.SHA256, rec.ManifestSHA256))
	sizeOK := track.SizeBytes == 0 || track.SizeBytes == st.Size() ||
		(diskMatchesRecord && rec.ManifestSizeBytes > 0 && track.SizeBytes == rec.ManifestSizeBytes)
	if !shaOK || !sizeOK {
		return false, nil, nil
	}
	info := model.MediaInfo{
		SHA256:    sum,
		SizeBytes: st.Size(),
		Format:    strings.ToLower(strings.TrimPrefix(strings.TrimSpace(track.Format), ".")),
	}
	if e.Verifier != nil {
		if probed, verr := e.Verifier.ProbeDuration(ctx, dest); verr == nil {
			info = probed
			info.SHA256 = sum
			info.SizeBytes = st.Size()
			if track.DurationMS > 0 {
				tol := e.Cfg.Verify.DurationToleranceMS
				if tol <= 0 {
					tol = 3000
				}
				if abs64(info.DurationMS-track.DurationMS) > tol {
					return false, nil, nil
				}
			}
			if track.Format != "" && !(recDone && rec.Lossy) && !verify.FormatMatches(track.Format, info) {
				return false, nil, nil
			}
		} else if !errors.Is(verr, verify.ErrToolNotFound) {
			// Битый файл или ffprobe не смог его разобрать.
			return false, nil, nil
		}
	}
	now := e.now()
	cp := &state.Record{
		ISRC:          track.ISRC,
		Status:        model.StatusDone,
		ImportedPath:  cleanRel,
		SHA256:        sum,
		SizeBytes:     st.Size(),
		MtimeUnixNano: st.ModTime().UnixNano(),
		Codec:         info.Codec,
		Format:        info.Format,
		SampleRate:    info.SampleRate,
		Channels:      info.Channels,
		Bits:          info.Bits,
		DurationMS:    info.DurationMS,
		Lossy:         info.Lossy,
		UpdatedAt:     now,
		DoneAt:        &now,
	}
	if rec != nil && rec.DoneAt != nil {
		cp.DoneAt = rec.DoneAt
	}
	if diskMatchesRecord && (rec.ManifestSHA256 != "" || rec.ManifestSizeBytes > 0) {
		cp.ManifestSHA256 = rec.ManifestSHA256
		cp.ManifestSizeBytes = rec.ManifestSizeBytes
	}
	return true, cp, nil
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func sha256File(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// BuildExecutors создаёт карту исполнителей по конфигурации.
func BuildExecutors(cfg config.Config, incoming string, log *slog.Logger) map[string]executors.Executor {
	return map[string]executors.Executor{
		"torrent":    executors.NewTorrent(cfg.QBT, incoming, cfg.MaxSizeBytes, log),
		"youtube":    executors.NewYouTube(cfg.YouTube, log),
		"soundcloud": executors.NewYouTube(cfg.YouTube, log),
		"soulseek":   executors.NewSlskd(cfg.Slskd, cfg.MaxSizeBytes, log),
		"http":       executors.NewHTTP(cfg.HTTP, cfg.MaxSizeBytes, log),
	}
}
