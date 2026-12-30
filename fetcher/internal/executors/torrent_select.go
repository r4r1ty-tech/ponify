package executors

import (
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/qbit"
)

var audioExts = map[string]bool{
	".flac": true, ".mp3": true, ".opus": true, ".m4a": true, ".aac": true,
	".wav": true, ".ogg": true, ".oga": true, ".alac": true, ".ape": true,
	".wv": true, ".aiff": true, ".aif": true, ".wma": true,
}

func isAudioName(name string) bool {
	return audioExts[strings.ToLower(path.Ext(strings.ReplaceAll(name, "\\", "/")))]
}

func baseNameAny(name string) string {
	n := strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndexByte(n, '/'); i >= 0 {
		return n[i+1:]
	}
	return n
}

func extRank(name string) int {
	switch strings.ToLower(path.Ext(strings.ReplaceAll(name, "\\", "/"))) {
	case ".flac":
		return 50
	case ".wav", ".alac", ".ape", ".aiff", ".aif", ".wv":
		return 40
	case ".opus":
		return 30
	case ".m4a", ".aac":
		return 20
	case ".ogg", ".oga":
		return 15
	case ".mp3":
		return 10
	default:
		return 0
	}
}

func formatBonus(name string, track model.Track) float64 {
	bonus := float64(extRank(name)) * 0.1
	exp := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(track.Format), "."))
	if exp != "" && strings.HasSuffix(strings.ToLower(name), "."+exp) {
		bonus += 5
	}
	return bonus
}

// SelectTorrentFile выбирает аудиофайл торрента для трека:
// по recipe.files (точное имя, подстрока, glob, re:) либо по совпадению названия с треком.
func SelectTorrentFile(files []qbit.TorrentFile, recipe model.Recipe, track model.Track) (qbit.TorrentFile, error) {
	var audio []qbit.TorrentFile
	for _, f := range files {
		if isAudioName(f.Name) {
			audio = append(audio, f)
		}
	}
	if len(audio) == 0 {
		return qbit.TorrentFile{}, fmt.Errorf("в торренте нет аудиофайлов (всего файлов: %d)", len(files))
	}
	if len(recipe.Files) > 0 {
		for _, pattern := range recipe.Files {
			pattern = strings.TrimSpace(pattern)
			if pattern == "" {
				continue
			}
			var matched []qbit.TorrentFile
			for _, f := range audio {
				if matchTorrentPattern(pattern, f.Name) {
					matched = append(matched, f)
				}
			}
			if len(matched) > 0 {
				return bestByTitle(matched, track), nil
			}
		}
		names := make([]string, 0, len(audio))
		for _, f := range audio {
			if len(names) < 8 {
				names = append(names, f.Name)
			}
		}
		return qbit.TorrentFile{}, fmt.Errorf("ни один файл торрента не подошёл под recipe.files %v (есть: %s)", recipe.Files, strings.Join(names, "; "))
	}
	if len(audio) == 1 {
		return audio[0], nil
	}
	best := bestByTitle(audio, track)
	if titleScore(best.Name, track) <= 0 {
		return qbit.TorrentFile{}, fmt.Errorf("не удалось выбрать файл торрента по названию трека %q (файлов: %d)", track.Title, len(audio))
	}
	return best, nil
}

func matchTorrentPattern(pattern, name string) bool {
	p := strings.ToLower(strings.TrimSpace(pattern))
	n := strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
	base := strings.ToLower(baseNameAny(name))
	if p == n || p == base {
		return true
	}
	if strings.HasPrefix(p, "re:") {
		re, err := regexp.Compile("(?i)" + strings.TrimPrefix(p, "re:"))
		if err == nil && (re.MatchString(name) || re.MatchString(baseNameAny(name))) {
			return true
		}
		return false
	}
	if strings.ContainsAny(p, "*?[") {
		if ok, _ := path.Match(p, n); ok {
			return true
		}
		if ok, _ := path.Match(p, base); ok {
			return true
		}
	}
	return strings.Contains(n, p) || strings.Contains(base, p)
}

func normalizeTokens(s string) []string {
	s = strings.ToLower(s)
	// Убираем расширение и разделители, но сохраняем буквы/цифры Unicode.
	var fields []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			fields = append(fields, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur = append(cur, r)
		} else {
			flush()
		}
	}
	flush()
	return fields
}

func titleScore(filename string, track model.Track) float64 {
	base := baseNameAny(filename)
	if ext := path.Ext(base); ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	desc := strings.ToLower(base)
	target := strings.ToLower(strings.TrimSpace(track.Title))
	if target == "" {
		return 0
	}
	normDesc := strings.ToLower(strings.Join(normalizeTokens(base), " "))
	normTarget := strings.ToLower(strings.Join(normalizeTokens(track.Title), " "))
	score := 0.0
	if normTarget != "" && strings.Contains(normDesc, normTarget) {
		score += 100
	}
	descSet := map[string]bool{}
	for _, tok := range normalizeTokens(base) {
		descSet[tok] = true
	}
	titleToks := normalizeTokens(track.Title)
	hit := 0
	for _, tok := range titleToks {
		if len([]rune(tok)) < 2 {
			continue
		}
		if descSet[tok] {
			hit++
		}
	}
	if len(titleToks) > 0 {
		score += 50 * float64(hit) / float64(len(titleToks))
	}
	// Бонус за артиста.
	for _, a := range append([]string{track.AlbumArtist}, track.Artists...) {
		for _, tok := range normalizeTokens(a) {
			if len([]rune(tok)) < 2 {
				continue
			}
			if descSet[tok] {
				score += 5
				break
			}
		}
	}
	if strings.Contains(desc, strings.ToLower(track.Title)) && target != "" {
		score += 20
	}
	return score
}

func bestByTitle(files []qbit.TorrentFile, track model.Track) qbit.TorrentFile {
	type scored struct {
		f     qbit.TorrentFile
		score float64
	}
	ss := make([]scored, 0, len(files))
	for _, f := range files {
		ss = append(ss, scored{f: f, score: titleScore(f.Name, track) + formatBonus(f.Name, track)})
	}
	sort.SliceStable(ss, func(i, j int) bool {
		if ss[i].score != ss[j].score {
			return ss[i].score > ss[j].score
		}
		return ss[i].f.Name < ss[j].f.Name
	})
	return ss[0].f
}

func statFile(p string) (os.FileInfo, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, errors.New("это каталог")
	}
	return st, nil
}
