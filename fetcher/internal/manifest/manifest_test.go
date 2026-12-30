package manifest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseJSONL(t *testing.T) {
	data := `{"id":"trk_RUUM72100689","isrc":"ruum72100689","title":"Но уже","artists":["LILDRUGHILL"],"duration_ms":125434,"source":{"type":"TORRENT","infohash":"ABCDEF"},"alt_sources":[{"type":"YouTube","video_id":"abc","quality":"opus_128"}]}
{"id":"trk_X","isrc":"X","title":"Second","deleted":true,"alt_sources":[{"type":"soulseek","query":"q"}]}
`
	tracks, err := Parse([]byte(data))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("len=%d", len(tracks))
	}
	if tracks[0].ISRC != "RUUM72100689" {
		t.Fatalf("isrc не нормализован: %q", tracks[0].ISRC)
	}
	recipes := tracks[0].Recipes()
	if len(recipes) != 2 || recipes[0].Type != "torrent" || recipes[0].InfoHash != "abcdef" || recipes[1].Type != "youtube" {
		t.Fatalf("recipes: %+v", recipes)
	}
	if !tracks[1].Deleted {
		t.Fatal("deleted потерян")
	}
}

func TestParseSnapshotObjectAndArray(t *testing.T) {
	obj := `{"seq":5,"tracks":[{"id":"trk_A","isrc":"A","title":"A","source":null}]}`
	tracks, err := Parse([]byte(obj))
	if err != nil || len(tracks) != 1 || tracks[0].ID != "trk_A" {
		t.Fatalf("object: %v %+v", err, tracks)
	}
	arr := `[{"id":"trk_A","isrc":"A"},{"id":"trk_B","isrc":"B"}]`
	tracks, err = Parse([]byte(arr))
	if err != nil || len(tracks) != 2 {
		t.Fatalf("array: %v %+v", err, tracks)
	}
	if _, err := Parse([]byte("   ")); err == nil {
		t.Fatal("ожидалась ошибка пустого снимка")
	}
	if _, err := Parse([]byte("{bad json")); err == nil {
		t.Fatal("ожидалась ошибка битого JSON")
	}
}

func TestFetchSnapshot(t *testing.T) {
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"seq":1,"tracks":[{"id":"trk_A","isrc":"A","title":"A"}]}`))
	}))
	defer srv.Close()
	tracks, err := Fetch(context.Background(), srv.URL+"/", "secret-token")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(tracks) != 1 || gotPath != "/v1/snapshot" || gotAuth != "Bearer secret-token" {
		t.Fatalf("tracks=%d path=%q auth=%q", len(tracks), gotPath, gotAuth)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer bad.Close()
	if _, err := Fetch(context.Background(), bad.URL, "tok"); err == nil || strings.Contains(err.Error(), "tok") {
		t.Fatalf("ожидалась ошибка 401 без утечки токена: %v", err)
	}
}

func TestSafeRelPath(t *testing.T) {
	good := []string{"a/b/c.flac", "Исполнитель/Альбом/01 - Трек.flac"}
	for _, p := range good {
		if _, err := SafeRelPath(p); err != nil {
			t.Errorf("SafeRelPath(%q): %v", p, err)
		}
	}
	bad := []string{"", "/abs.flac", "../x.flac", "a/../../x", "a\\b.flac", "a/./b", "a/\x00b"}
	for _, p := range bad {
		if _, err := SafeRelPath(p); err == nil {
			t.Errorf("SafeRelPath(%q) ожидалась ошибка", p)
		}
	}
}

func TestParseArtworkLyricsLabelAndReleaseFields(t *testing.T) {
	data := `{"id":"trk_RUUM72100689","isrc":"ruum72100689","title":"Но уже","artists":["A","B"],"album":"glow","album_artist":"A","release_date":"2024-05-01","track_no":3,"disc_no":2,"label":"  Label  ","artwork_url":" https://cdn.example/cover.jpg ","lyrics":"[00:01.00]Первая строка\nВторая строка","source":null}
`
	tracks, err := Parse([]byte(data))
	if err != nil || len(tracks) != 1 {
		t.Fatalf("Parse JSONL: %v %+v", err, tracks)
	}
	tr := tracks[0]
	if tr.ArtworkURL != "https://cdn.example/cover.jpg" || tr.RecordLabel != "Label" ||
		tr.ReleaseDate != "2024-05-01" || tr.DiscNo != 2 ||
		tr.Lyrics != "[00:01.00]Первая строка\nВторая строка" {
		t.Fatalf("поля трека потеряны: %+v", tr)
	}
	obj := `{"seq":1,"tracks":[{"id":"trk_A","isrc":"A","artwork_url":"https://example.org/a.png","lyrics":"la la"}]}`
	tracks, err = Parse([]byte(obj))
	if err != nil || len(tracks) != 1 || tracks[0].ArtworkURL != "https://example.org/a.png" || tracks[0].Lyrics != "la la" {
		t.Fatalf("JSON-объект: %v %+v", err, tracks)
	}
	arr := `[{"id":"trk_B","isrc":"B","artwork_url":"https://example.org/b.jpg","lyrics":"text"}]`
	tracks, err = Parse([]byte(arr))
	if err != nil || len(tracks) != 1 || tracks[0].ArtworkURL == "" || tracks[0].Lyrics != "text" {
		t.Fatalf("JSON-массив: %v %+v", err, tracks)
	}
}
