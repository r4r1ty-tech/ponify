package executors

import (
	"strings"
	"testing"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/qbit"
)

func testFiles() []qbit.TorrentFile {
	return []qbit.TorrentFile{
		{Index: 0, Name: "Artist - Album/01 - Intro.flac", Size: 100},
		{Index: 1, Name: "Artist - Album/cover.jpg", Size: 10},
		{Index: 2, Name: "Artist - Album/02 - Нужный трек.flac", Size: 200},
		{Index: 3, Name: "Artist - Album/02 - Нужный трек (bonus).mp3", Size: 50},
	}
}

func TestSelectTorrentFileByRecipeFiles(t *testing.T) {
	files := testFiles()
	tr := model.Track{Title: "Нужный трек", Artists: []string{"Artist"}}

	// Точное имя (case-insensitive).
	f, err := SelectTorrentFile(files, model.Recipe{Files: []string{"artist - album/02 - нужный трек.flac"}}, tr)
	if err != nil || f.Index != 2 {
		t.Fatalf("exact: %+v %v", f, err)
	}
	// Подстрока.
	f, err = SelectTorrentFile(files, model.Recipe{Files: []string{"02 - Нужный"}}, tr)
	if err != nil || f.Index != 2 {
		t.Fatalf("substring: %+v %v", f, err)
	}
	// Glob.
	f, err = SelectTorrentFile(files, model.Recipe{Files: []string{"*/02 - *.flac"}}, tr)
	if err != nil || f.Index != 2 {
		t.Fatalf("glob: %+v %v", f, err)
	}
	// Regexp.
	f, err = SelectTorrentFile(files, model.Recipe{Files: []string{`re:\(bonus\)\.mp3$`}}, tr)
	if err != nil || f.Index != 3 {
		t.Fatalf("regex: %+v %v", f, err)
	}
	// Несколько шаблонов: берётся первый с совпадением, не аудио игнорируется.
	f, err = SelectTorrentFile(files, model.Recipe{Files: []string{"cover.jpg", "Нужный трек.flac"}}, tr)
	if err != nil || f.Index != 2 {
		t.Fatalf("first matched audio: %+v %v", f, err)
	}
	// Нет совпадений — ошибка со списком файлов.
	if _, err := SelectTorrentFile(files, model.Recipe{Files: []string{"нет такого"}}, tr); err == nil || !strings.Contains(err.Error(), "не подошёл") {
		t.Fatalf("ожидалась ошибка отсутствия совпадения: %v", err)
	}
}

func TestSelectTorrentFileByTitle(t *testing.T) {
	files := testFiles()
	tr := model.Track{Title: "Нужный трек", Artists: []string{"Artist"}}
	f, err := SelectTorrentFile(files, model.Recipe{}, tr)
	if err != nil || f.Index != 2 {
		t.Fatalf("best by title: %+v %v", f, err)
	}
	// Единственный аудиофайл выбирается всегда.
	only := []qbit.TorrentFile{{Index: 5, Name: "x/song.flac"}, {Index: 6, Name: "x/song.nfo"}}
	f, err = SelectTorrentFile(only, model.Recipe{}, model.Track{Title: "Совсем другое"})
	if err != nil || f.Index != 5 {
		t.Fatalf("single audio: %+v %v", f, err)
	}
	// Нет совпадения по названию среди нескольких.
	if _, err := SelectTorrentFile(files, model.Recipe{}, model.Track{Title: "Неизвестно"}); err == nil {
		t.Fatal("ожидалась ошибка выбора по названию")
	}
	// Нет аудио.
	if _, err := SelectTorrentFile([]qbit.TorrentFile{{Index: 0, Name: "x.exe"}}, model.Recipe{}, tr); err == nil || !strings.Contains(err.Error(), "нет аудиофайлов") {
		t.Fatalf("ожидалась ошибка отсутствия аудио: %v", err)
	}
}

func TestParseMagnetHash(t *testing.T) {
	hex := "0123456789abcdef0123456789abcdef01234567"
	if h, ok := parseMagnetHash("magnet:?xt=urn:btih:" + strings.ToUpper(hex) + "&dn=test"); !ok || h != hex {
		t.Fatalf("hex: %q %v", h, ok)
	}
	// base32 для тех же 20 байт.
	// 0123456789abcdef... -> base32 "AERUKZ4JVPG66AJDIVTYTK6N54ASGRLH"
	b32 := "aerukz4jvpg66ajdivtytk6n54asgrlh"
	if h, ok := parseMagnetHash("magnet:?xt=urn:btih:" + b32); !ok || h != hex {
		t.Fatalf("base32: %q %v", h, ok)
	}
	if _, ok := parseMagnetHash("magnet:?xt=urn:btih:zzz"); ok {
		t.Fatal("битый хеш не должен парситься")
	}
}

func TestTorrentSource(t *testing.T) {
	tr := model.Track{Title: "Трек", Artists: []string{"Артист"}}
	urls, hash, err := torrentSource(model.Recipe{InfoHash: "ABCDEF"}, tr)
	if err != nil || len(urls) != 1 || !strings.HasPrefix(urls[0], "magnet:?xt=urn:btih:abcdef&dn=") || hash != "abcdef" {
		t.Fatalf("urls=%v hash=%q err=%v", urls, hash, err)
	}
	urls, hash, err = torrentSource(model.Recipe{Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("a", 40)}, tr)
	if err != nil || hash != strings.Repeat("a", 40) || urls[0] != "magnet:?xt=urn:btih:"+strings.Repeat("a", 40) {
		t.Fatalf("magnet: urls=%v hash=%q err=%v", urls, hash, err)
	}
	urls, hash, err = torrentSource(model.Recipe{URL: "https://example.org/a.torrent"}, tr)
	if err != nil || hash != "" || len(urls) != 1 || urls[0] != "https://example.org/a.torrent" {
		t.Fatalf("url: urls=%v hash=%q err=%v", urls, hash, err)
	}
	if _, _, err := torrentSource(model.Recipe{}, tr); err == nil {
		t.Fatal("ожидалась ошибка пустого рецепта")
	}
}
