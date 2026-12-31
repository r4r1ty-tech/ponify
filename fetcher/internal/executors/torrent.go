// Package executors реализует исполнителей рецептов: torrent, youtube, soulseek, http.
package executors

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/qbit"
)

// Executor — интерфейс исполнителя рецепта.
// progress вызывается для перевода трека в статус searching/downloading (может быть nil).
type Executor interface {
	Fetch(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error)
}

// Cleaner — опциональный интерфейс пост-импортной очистки (например, удаление торрента).
type Cleaner interface {
	Cleanup(ctx context.Context, track model.Track, recipe model.Recipe) error
}

// TorrentHashProvider сохраняет и восстанавливает resolved infohash для .torrent-URL без infohash.
type TorrentHashProvider interface {
	ResolvedHash(track model.Track, recipe model.Recipe) string
	RestoreHash(track model.Track, recipe model.Recipe, hash string)
}

// HashCleaner умеет остановить/удалить торрент по известному infohash (повторная очистка после рестарта).
type HashCleaner interface {
	CleanupHash(ctx context.Context, hash string) error
}

func report(progress func(model.Status), st model.Status) {
	if progress != nil {
		progress(st)
	}
}

// —— torrent ——

const defaultTorrentStallTimeout = 120 * time.Second

// Torrent — исполнитель рецепта torrent через qBittorrent.
type Torrent struct {
	CFG          config.QBT
	Incoming     string
	MaxSizeBytes int64
	Client       *qbit.Client
	Log          *slog.Logger
	StallTimeout time.Duration

	mu             sync.Mutex
	resolvedHashes map[string]string
}

func torrentCacheKey(track model.Track, recipe model.Recipe) string {
	return track.ID + "\x00" + track.ISRC + "\x00" + recipe.InfoHash + "\x00" + recipe.Magnet + "\x00" + recipe.URL
}

func (t *Torrent) rememberHash(track model.Track, recipe model.Recipe, hash string) {
	if hash == "" {
		return
	}
	t.mu.Lock()
	if t.resolvedHashes == nil {
		t.resolvedHashes = make(map[string]string)
	}
	t.resolvedHashes[torrentCacheKey(track, recipe)] = hash
	t.mu.Unlock()
}

func (t *Torrent) recallHash(track model.Track, recipe model.Recipe) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.resolvedHashes[torrentCacheKey(track, recipe)]
}

func (t *Torrent) forgetHash(track model.Track, recipe model.Recipe) {
	t.mu.Lock()
	delete(t.resolvedHashes, torrentCacheKey(track, recipe))
	t.mu.Unlock()
}

// ResolvedHash возвращает infohash для рецепта/трека (из памяти или из recipe).
func (t *Torrent) ResolvedHash(track model.Track, recipe model.Recipe) string {
	if h := t.recallHash(track, recipe); h != "" {
		return h
	}
	if _, h, err := torrentSource(recipe, track); err == nil {
		return h
	}
	return ""
}

// RestoreHash восстанавливает сохранённый в state infohash после рестарта.
func (t *Torrent) RestoreHash(track model.Track, recipe model.Recipe, hash string) {
	t.rememberHash(track, recipe, strings.ToLower(strings.TrimSpace(hash)))
}

// NewTorrent создаёт исполнителя торрентов с общим лимитом размера файла maxSize байт.
func NewTorrent(cfg config.QBT, incoming string, maxSize int64, log *slog.Logger) *Torrent {
	return &Torrent{
		CFG:          cfg,
		Incoming:     incoming,
		MaxSizeBytes: maxSize,
		Client:       qbit.New(cfg.URL, cfg.Username, cfg.Password, log),
		Log:          log,
	}
}

// Fetch добавляет magnet/торрент в qBittorrent запущенным, дожидается filelist,
// останавливает торрент для выбора приоритетов, снова запускает и ждёт завершения файла.
func (t *Torrent) Fetch(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
	if !t.Client.Configured() {
		return model.FetchResult{}, fmt.Errorf("qBittorrent не настроен (qbt.url пуст)")
	}
	if strings.TrimSpace(t.Incoming) == "" {
		return model.FetchResult{}, fmt.Errorf("не задана папка incoming")
	}
	report(progress, model.StatusSearching)
	urls, hash, err := torrentSource(recipe, track)
	if err != nil {
		return model.FetchResult{}, err
	}
	if err := t.Client.Login(ctx); err != nil {
		return model.FetchResult{}, err
	}

	var info *qbit.TorrentInfo
	if hash == "" {
		// Для .torrent-URL без infohash сначала проверяем запомненный ранее хеш (повторный Fetch/очистка).
		if remembered := t.recallHash(track, recipe); remembered != "" {
			ri, ierr := t.Client.Info(ctx, remembered)
			if ierr != nil {
				return model.FetchResult{}, ierr
			}
			if ri != nil {
				hash = remembered
				info = ri
			} else {
				t.forgetHash(track, recipe)
			}
		}
	}
	if hash != "" && info == nil {
		var ierr error
		info, ierr = t.Client.Info(ctx, hash)
		if ierr != nil {
			return model.FetchResult{}, ierr
		}
	}
	existing := info != nil
	addedByUs := false

	// Ошибка до старта загрузки: останавливаем торрент; только что добавленный — удаляем с файлами.
	abortMetadataWait := func(waitErr error) (model.FetchResult, error) {
		if hash != "" {
			t.stopTorrent(hash)
			if addedByUs {
				if derr := t.deleteTorrent(hash); derr != nil && t.Log != nil {
					t.Log.Warn("торрент: не удалось удалить добавленный торрент после ошибки", "isrc", track.Label(), "hash", shortHash(hash), "error", derr.Error())
				}
			}
		} else if addedByUs && t.Log != nil {
			t.Log.Warn("торрент: добавленный торрент остался без хеша — не удалось остановить/удалить", "isrc", track.Label(), "error", waitErr.Error())
		}
		return model.FetchResult{}, waitErr
	}

	if info == nil {
		if hash == "" {
			// Хеш неизвестен (.torrent-URL без infohash): запоминаем список до добавления и ждём
			// появления ровно одного нового хеша — qBittorrent добавляет .torrent асинхронно.
			before, lerr := t.Client.ListHashes(ctx)
			if lerr != nil {
				return model.FetchResult{}, lerr
			}
			if err := t.Client.AddTorrent(ctx, urls, t.Incoming, t.CFG.Category); err != nil {
				return model.FetchResult{}, err
			}
			addedByUs = true
			found, werr := t.waitAddedHash(ctx, before)
			if werr != nil {
				// Best-effort: если ошибка/таймаут разовые, ищем ровно один новый хеш, чтобы остановить/удалить его.
				cleanupHash := found
				if cleanupHash == "" {
					if h, derr := t.discoverAddedHashOnce(before); derr == nil && h != "" {
						cleanupHash = h
					}
				}
				if cleanupHash != "" {
					hash = cleanupHash
					return abortMetadataWait(werr)
				}
				if t.Log != nil {
					t.Log.Warn("торрент: не удалось определить хеш добавленного торрента", "isrc", track.Label(), "error", werr.Error())
				}
				return model.FetchResult{}, werr
			}
			hash = found
		} else {
			if err := t.Client.AddTorrent(ctx, urls, t.Incoming, t.CFG.Category); err != nil {
				return model.FetchResult{}, err
			}
			addedByUs = true
		}
		t.rememberHash(track, recipe, hash)
		if t.Log != nil {
			t.Log.Debug("торрент добавлен запущенным", "isrc", track.Label(), "hash", shortHash(hash), "category", t.CFG.Category)
		}
		// Info после add может быть ещё не готов (особенно для .torrent URL) — waitMetadata опросит его сам.
		info, err = t.Client.Info(ctx, hash)
		if err != nil {
			return abortMetadataWait(err)
		}
	} else {
		t.rememberHash(track, recipe, hash)
	}
	if t.Log != nil {
		t.Log.Debug("торрент: ожидание filelist", "isrc", track.Label(), "hash", shortHash(hash), "existing", existing, "added", addedByUs)
	}

	// Существующий незавершённый остановленный торрент стартуем, чтобы получить/обновить filelist.
	if existing && info != nil && info.Progress < 0.9999 && isStoppedTorrentState(info.State) {
		if err := t.Client.StartTorrent(ctx, hash); err != nil {
			return abortMetadataWait(err)
		}
	}

	files, curInfo, err := t.waitMetadata(ctx, hash)
	if err != nil {
		return abortMetadataWait(err)
	}
	info = curInfo

	sel, err := SelectTorrentFile(files, recipe, track)
	if err != nil {
		t.stopTorrent(hash)
		return model.FetchResult{}, err
	}
	if t.MaxSizeBytes > 0 && sel.Size > t.MaxSizeBytes {
		t.stopTorrent(hash)
		return model.FetchResult{}, fmt.Errorf("файл торрента %q размером %d байт превышает лимит %d", baseNameAny(sel.Name), sel.Size, t.MaxSizeBytes)
	}

	// Завершённый существующий торрент не перезапускаем только если выбранный файл действительно
	// скачан и лежит на диске; иначе (файл отсутствует или priority 0/progress<1) нужен stop→filePrio→start.
	completedExisting := existing && info.Progress >= 0.9999
	target := torrentTargetPath(info, t.Incoming, sel)
	skipRestart := false
	if completedExisting && torrentFileProgress(files, sel.Index) >= 0.9999 {
		if st, serr := statFile(target); serr == nil && st.Size() > 0 && (sel.Size <= 0 || st.Size() == sel.Size) {
			skipRestart = true
		}
	}
	if !skipRestart {
		// Останавливаем торрент и дожидаемся состояния paused*/stopped*, чтобы безопасно выставить filePrio.
		if !isStoppedTorrentState(info.State) {
			if err := t.Client.StopTorrent(ctx, hash); err != nil {
				return abortMetadataWait(err)
			}
			if err := t.waitStopped(ctx, hash); err != nil {
				return abortMetadataWait(err)
			}
		}

		// Приоритеты: нужный файл 1, остальные 0.
		var excluded []int
		for _, f := range files {
			if f.Index != sel.Index {
				excluded = append(excluded, f.Index)
			}
		}
		if err := t.Client.SetFilePriority(ctx, hash, excluded, 0); err != nil {
			t.stopTorrent(hash)
			return model.FetchResult{}, err
		}
		if err := t.Client.SetFilePriority(ctx, hash, []int{sel.Index}, 1); err != nil {
			t.stopTorrent(hash)
			return model.FetchResult{}, err
		}
		if err := t.Client.StartTorrent(ctx, hash); err != nil {
			return model.FetchResult{}, err
		}
	}
	restartedFromCompleted := completedExisting && !skipRestart
	report(progress, model.StatusDownloading)

	timeout := t.CFG.Timeout.D()
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	stallTimeout := t.StallTimeout
	if stallTimeout <= 0 {
		stallTimeout = defaultTorrentStallTimeout
	}
	poll := t.pollInterval()
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	lastProgress := -1.0
	lastAdvance := time.Now()
	reporter := newProgressReporter(t.Log, track, "torrent")

	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		cur, ierr := t.Client.Info(waitCtx, hash)
		if ierr != nil {
			// Транзиентная ошибка опроса — останавливаем торрент, чтобы не качал вхолостую.
			t.stopTorrent(hash)
			if waitCtx.Err() != nil {
				if ctx.Err() != nil {
					return model.FetchResult{}, ctx.Err()
				}
				return model.FetchResult{}, fmt.Errorf("таймаут ожидания торрента %s (%s)", shortHash(hash), timeout)
			}
			return model.FetchResult{}, ierr
		}
		if cur == nil {
			t.stopTorrent(hash)
			return model.FetchResult{}, fmt.Errorf("торрент %s исчез из qBittorrent", shortHash(hash))
		}
		switch cur.State {
		case "error", "missingFiles":
			t.stopTorrent(hash)
			return model.FetchResult{}, fmt.Errorf("торрент %s в состоянии %s", shortHash(hash), cur.State)
		}
		// Ждём завершения именно выбранного файла (Progress), а не только торрента целиком.
		filesNow, ferr := t.Client.Files(waitCtx, hash)
		if ferr != nil {
			t.stopTorrent(hash)
			if waitCtx.Err() != nil {
				if ctx.Err() != nil {
					return model.FetchResult{}, ctx.Err()
				}
				return model.FetchResult{}, fmt.Errorf("таймаут ожидания торрента %s (%s)", shortHash(hash), timeout)
			}
			return model.FetchResult{}, ferr
		}
		var curSel *qbit.TorrentFile
		for i := range filesNow {
			if filesNow[i].Index == sel.Index {
				curSel = &filesNow[i]
				break
			}
		}
		if curSel == nil {
			t.stopTorrent(hash)
			return model.FetchResult{}, fmt.Errorf("выбранный файл %q исчез из торрента %s", sel.Name, shortHash(hash))
		}
		if curSel.Progress >= 0.9999 {
			if st, serr := statFile(target); serr == nil && st.Size() > 0 && (sel.Size <= 0 || st.Size() == sel.Size) {
				if t.MaxSizeBytes > 0 && st.Size() > t.MaxSizeBytes {
					t.stopTorrent(hash)
					return model.FetchResult{}, fmt.Errorf("файл торрента %q размером %d байт превышает лимит %d", sel.Name, st.Size(), t.MaxSizeBytes)
				}
				if t.Log != nil {
					t.Log.Info("торрент скачан", "isrc", track.Label(), "hash", shortHash(hash), "file", sel.Name)
				}
				return model.FetchResult{Path: target, SourceType: "torrent"}, nil
			}
			if restartedFromCompleted {
				t.stopTorrent(hash)
				return model.FetchResult{}, fmt.Errorf("файл торрента %q отсутствует на диске после перезапуска завершённого торрента %s", sel.Name, shortHash(hash))
			}
		}
		if curSel.Progress > lastProgress {
			lastProgress = curSel.Progress
			lastAdvance = time.Now()
		} else if time.Since(lastAdvance) >= stallTimeout {
			t.stopTorrent(hash)
			return model.FetchResult{}, fmt.Errorf("торрент %s: нет прогресса %s (stall, state=%s)", shortHash(hash), stallTimeout, cur.State)
		}
		totalBytes := sel.Size
		if totalBytes <= 0 {
			totalBytes = cur.Size
		}
		downloadedBytes := cur.Downloaded
		if totalBytes > 0 {
			downloadedBytes = int64(curSel.Progress * float64(totalBytes))
		}
		etaSec := int64(-1)
		if cur.ETA >= 0 && cur.ETA < 8640000 {
			etaSec = cur.ETA
		} else if totalBytes > downloadedBytes && cur.DlSpeed > 0 {
			etaSec = (totalBytes - downloadedBytes) / cur.DlSpeed
		}
		reporter.emit(downloadedBytes, totalBytes, int(curSel.Progress*100), cur.DlSpeed, etaSec)
		select {
		case <-waitCtx.Done():
			t.stopTorrent(hash)
			if ctx.Err() != nil {
				return model.FetchResult{}, ctx.Err()
			}
			return model.FetchResult{}, fmt.Errorf("таймаут ожидания торрента %s (%s)", shortHash(hash), timeout)
		case <-ticker.C:
		}
	}
}

func torrentTargetPath(info *qbit.TorrentInfo, incoming string, sel qbit.TorrentFile) string {
	savePath := ""
	if info != nil {
		savePath = info.SavePath
	}
	if savePath == "" {
		savePath = incoming
	}
	return filepath.Join(savePath, filepath.FromSlash(sel.Name))
}

func torrentFileProgress(files []qbit.TorrentFile, index int) float64 {
	for i := range files {
		if files[i].Index == index {
			return files[i].Progress
		}
	}
	return 0
}

// waitAddedHash опрашивает ListHashes до появления ровно одного нового хеша (async .torrent URL).
func (t *Torrent) waitAddedHash(ctx context.Context, before map[string]struct{}) (string, error) {
	timeout := t.metadataTimeout()
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	poll := t.pollInterval()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		after, err := t.Client.ListHashes(waitCtx)
		if err != nil {
			if waitCtx.Err() != nil {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				return "", fmt.Errorf("таймаут поиска хеша добавленного торрента (%s)", timeout)
			}
			return "", fmt.Errorf("поиск хеша добавленного торрента: %w", err)
		}
		added := addedHashes(before, after)
		switch {
		case len(added) == 1:
			return added[0], nil
		case len(added) > 1:
			return "", fmt.Errorf("не удалось однозначно определить хеш добавленного торрента (новых: %d)", len(added))
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("таймаут поиска хеша добавленного торрента (%s)", timeout)
		case <-ticker.C:
		}
	}
}

func (t *Torrent) discoverAddedHashOnce(before map[string]struct{}) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	after, err := t.Client.ListHashes(ctx)
	if err != nil {
		return "", err
	}
	added := addedHashes(before, after)
	if len(added) == 1 {
		return added[0], nil
	}
	if len(added) > 1 {
		return "", fmt.Errorf("новых хешей: %d", len(added))
	}
	return "", nil
}

func addedHashes(before, after map[string]struct{}) []string {
	var added []string
	for h := range after {
		if _, ok := before[h]; !ok {
			added = append(added, h)
		}
	}
	return added
}

// waitMetadata опрашивает Info/Files до появления непустого filelist (метаданных) или таймаута.
func (t *Torrent) waitMetadata(ctx context.Context, hash string) ([]qbit.TorrentFile, *qbit.TorrentInfo, error) {
	timeout := t.metadataTimeout()
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	poll := t.pollInterval()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		info, ierr := t.Client.Info(waitCtx, hash)
		if ierr != nil {
			if waitCtx.Err() != nil {
				if ctx.Err() != nil {
					return nil, nil, ctx.Err()
				}
				return nil, nil, fmt.Errorf("таймаут ожидания метаданных торрента %s (%s)", shortHash(hash), timeout)
			}
			return nil, nil, ierr
		}
		if info != nil {
			if isErrorTorrentState(info.State) {
				return nil, nil, fmt.Errorf("торрент %s в состоянии %s", shortHash(hash), info.State)
			}
			files, ferr := t.Client.Files(waitCtx, hash)
			if ferr != nil {
				if waitCtx.Err() != nil {
					if ctx.Err() != nil {
						return nil, nil, ctx.Err()
					}
					return nil, nil, fmt.Errorf("таймаут ожидания метаданных торрента %s (%s)", shortHash(hash), timeout)
				}
				return nil, nil, ferr
			}
			if len(files) > 0 {
				return files, info, nil
			}
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			return nil, nil, fmt.Errorf("таймаут ожидания метаданных торрента %s (%s)", shortHash(hash), timeout)
		case <-ticker.C:
		}
	}
}

// waitStopped ждёт перехода торрента в paused*/stopped* (qBittorrent 4.x/5.x) или ошибки.
func (t *Torrent) waitStopped(ctx context.Context, hash string) error {
	timeout := t.metadataTimeout()
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	poll := t.pollInterval()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		info, err := t.Client.Info(waitCtx, hash)
		if err != nil {
			if waitCtx.Err() != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("таймаут ожидания остановки торрента %s (%s)", shortHash(hash), timeout)
			}
			return err
		}
		if info == nil {
			return fmt.Errorf("торрент %s исчез из qBittorrent", shortHash(hash))
		}
		if isErrorTorrentState(info.State) {
			return fmt.Errorf("торрент %s в состоянии %s", shortHash(hash), info.State)
		}
		if isStoppedTorrentState(info.State) {
			return nil
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("таймаут ожидания остановки торрента %s (%s)", shortHash(hash), timeout)
		case <-ticker.C:
		}
	}
}

// isStoppedTorrentState распознаёт остановленные состояния qBittorrent 4.x (paused*) и 5.x (stopped*).
func isStoppedTorrentState(state string) bool {
	s := strings.ToLower(strings.TrimSpace(state))
	return strings.HasPrefix(s, "paused") || strings.HasPrefix(s, "stopped")
}

func isErrorTorrentState(state string) bool {
	s := strings.ToLower(strings.TrimSpace(state))
	return s == "error" || s == "missingfiles"
}

func (t *Torrent) metadataTimeout() time.Duration {
	if d := t.CFG.MetadataTimeout.D(); d > 0 {
		return d
	}
	return 2 * time.Minute
}

func (t *Torrent) pollInterval() time.Duration {
	if d := t.CFG.PollInterval.D(); d > 0 {
		return d
	}
	return 2 * time.Second
}

// Cleanup после успешного импорта: при delete_after_import=true удаляет торрент с файлами,
// иначе обязательно останавливает его (seeding off по умолчанию).
func (t *Torrent) Cleanup(ctx context.Context, track model.Track, recipe model.Recipe) error {
	_, hash, err := torrentSource(recipe, track)
	if err != nil {
		return err
	}
	if hash == "" {
		// Для .torrent URL без infohash используем хеш, найденный при добавлении в Fetch/восстановленный из state.
		hash = t.recallHash(track, recipe)
	}
	if hash == "" {
		return nil
	}
	return t.CleanupHash(ctx, hash)
}

// CleanupHash останавливает (или удаляет при delete_after_import) торрент по известному infohash.
func (t *Torrent) CleanupHash(ctx context.Context, hash string) error {
	hash = strings.ToLower(strings.TrimSpace(hash))
	if hash == "" {
		return nil
	}
	if t.CFG.DeleteAfterImport {
		if t.Log != nil {
			t.Log.Debug("торрент: удаление после импорта", "hash", shortHash(hash))
		}
		return t.Client.DeleteTorrent(ctx, hash, true)
	}
	if t.Log != nil {
		t.Log.Debug("торрент: остановка после импорта (seeding off)", "hash", shortHash(hash))
	}
	return t.Client.StopTorrent(ctx, hash)
}

func (t *Torrent) stopTorrent(hash string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := t.Client.StopTorrent(ctx, hash); err != nil && t.Log != nil {
		t.Log.Warn("торрент: ошибка остановки", "hash", shortHash(hash), "error", err.Error())
	}
}

func (t *Torrent) deleteTorrent(hash string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return t.Client.DeleteTorrent(ctx, hash, true)
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func torrentSource(recipe model.Recipe, track model.Track) ([]string, string, error) {
	hash := strings.ToLower(strings.TrimSpace(recipe.InfoHash))
	magnet := strings.TrimSpace(recipe.Magnet)
	rawURL := strings.TrimSpace(recipe.URL)
	if magnet == "" && strings.HasPrefix(strings.ToLower(rawURL), "magnet:") {
		magnet = rawURL
		rawURL = ""
	}
	if magnet == "" && rawURL == "" {
		if hash == "" {
			return nil, "", fmt.Errorf("torrent-рецепт без infohash/magnet/url")
		}
		dn := ""
		if track.ArtistLine() != "" && track.Title != "" {
			dn = "&dn=" + urlEscape(track.ArtistLine()+" - "+track.Title)
		}
		magnet = "magnet:?xt=urn:btih:" + hash + dn
	}
	if hash == "" && magnet != "" {
		if h, ok := parseMagnetHash(magnet); ok {
			hash = h
		}
	}
	var urls []string
	if rawURL != "" && magnet == "" {
		urls = []string{rawURL}
	} else if rawURL != "" && magnet != "" {
		// Если заданы и .torrent URL, и magnet — передаём оба (qBittorrent использует URL с приоритетом).
		if strings.HasPrefix(strings.ToLower(rawURL), "magnet:") {
			urls = []string{rawURL}
		} else {
			urls = []string{rawURL, magnet}
		}
	} else {
		urls = []string{magnet}
	}
	return urls, hash, nil
}

func parseMagnetHash(magnet string) (string, bool) {
	// magnet:?xt=urn:btih:<hex40|base32-32>&...
	lower := strings.ToLower(magnet)
	idx := strings.Index(lower, "xt=urn:btih:")
	if idx < 0 {
		return "", false
	}
	rest := magnet[idx+len("xt=urn:btih:"):]
	end := strings.IndexAny(rest, "&")
	if end >= 0 {
		rest = rest[:end]
	}
	rest = strings.ToLower(strings.TrimSpace(rest))
	if len(rest) == 40 && isHex(rest) {
		return rest, true
	}
	if len(rest) == 32 {
		if h, ok := base32DecodeHex(rest); ok {
			return h, true
		}
	}
	return "", false
}

func isHex(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return len(s) > 0
}

func base32DecodeHex(s string) (string, bool) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	var bits uint64
	var nbits uint
	out := make([]byte, 0, 20)
	for _, r := range s {
		i := strings.IndexRune(alphabet, r)
		if i < 0 {
			return "", false
		}
		bits = bits<<5 | uint64(i)
		nbits += 5
		if nbits >= 8 {
			nbits -= 8
			out = append(out, byte(bits>>nbits))
		}
	}
	if len(out) != 20 {
		return "", false
	}
	const hexd = "0123456789abcdef"
	res := make([]byte, 40)
	for i, b := range out {
		res[i*2] = hexd[b>>4]
		res[i*2+1] = hexd[b&0x0f]
	}
	return string(res), true
}

func urlEscape(s string) string {
	// Простой escape для dn в magnet.
	var b strings.Builder
	for _, r := range []byte(s) {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == '~' {
			b.WriteByte(r)
		} else {
			b.WriteString(fmt.Sprintf("%%%02X", r))
		}
	}
	return b.String()
}
