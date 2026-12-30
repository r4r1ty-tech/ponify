package manifest

import (
	"strings"
	"testing"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

func TestDerivePathAndSanitize(t *testing.T) {
	tr := model.Track{
		Artists: []string{"Artist:Bad/Name"}, Album: `Al"bum?`, Title: "Трек <1>", TrackNo: 0,
	}
	p := DerivePath(tr, "flac")
	if !strings.HasSuffix(p, ".flac") {
		t.Fatalf("нет расширения: %q", p)
	}
	if strings.ContainsAny(p, `:"?<>/`+"\\") {
		// слэши-разделители допустимы, но не внутри сегментов
		parts := strings.Split(p, "/")
		if len(parts) != 3 {
			t.Fatalf("ожидалось 3 сегмента: %q", p)
		}
		for _, seg := range parts {
			if strings.ContainsAny(seg, `:"?<>`+"\\") {
				t.Fatalf("недопустимые символы в сегменте %q (путь %q)", seg, p)
			}
		}
	}
	if _, err := SafeRelPath(p); err != nil {
		t.Fatalf("DerivePath вернул небезопасный путь %q: %v", p, err)
	}
	tr.TrackNo = 3
	p2 := DerivePath(tr, "opus")
	if !strings.Contains(p2, "03 - ") || !strings.HasSuffix(p2, ".opus") {
		t.Fatalf("неверный путь с номером: %q", p2)
	}
	// Ограничение длины не должно ломать UTF-8.
	long := model.Track{Title: strings.Repeat("я", 300), Album: "A"}
	p3 := DerivePath(long, "")
	for _, r := range p3 {
		if r == '\uFFFD' {
			t.Fatalf("битый UTF-8 в пути: %q", p3)
		}
	}
	if ext := strings.TrimPrefix(p3[strings.LastIndex(p3, "."):], "."); ext != "bin" {
		t.Fatalf("ожидалось расширение bin, получено %q (%q)", ext, p3)
	}
}

func TestDerivePathExtSanitize(t *testing.T) {
	tr := model.Track{Artists: []string{"A"}, Album: "B", Title: "T"}
	if p := DerivePath(tr, "vorbis"); p != "A/B/T.ogg" {
		t.Fatalf("vorbis должен давать .ogg: %q", p)
	}
	if p := DerivePath(model.Track{Artists: []string{"A"}, Album: "B", Title: "T", Format: "../../x"}, "other"); p != "A/B/T.bin" {
		t.Fatalf("небезопасное расширение не санитизировано: %q", p)
	}
	if p := DerivePath(model.Track{Artists: []string{"A"}, Album: "B", Title: "T", Format: "../..\\evil?*"}, ""); p != "A/B/T.bin" {
		t.Fatalf("ожидалось .bin для мусорного формата: %q", p)
	}
}
