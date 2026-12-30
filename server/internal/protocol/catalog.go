package protocol

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// CatalogRow mirrors one line of catalog.jsonl.
type CatalogRow struct {
	ID             string          `json:"id"`
	ISRC           string          `json:"isrc"`
	Title          string          `json:"title"`
	Artists        []string        `json:"artists"`
	Album          string          `json:"album"`
	ReleaseDate    string          `json:"release_date"`
	DurationMS     int64           `json:"duration_ms"`
	Label          string          `json:"label"`
	SpotifyURI     string          `json:"spotify_uri"`
	SpotifyTrackID string          `json:"spotify_track_id"`
	AddedAt        string          `json:"added_at"`
	Contexts       []string        `json:"contexts"`
	Aliases        []CatalogAlias  `json:"aliases"`
	TopRank        *int64          `json:"top_rank"`
	ArtworkURL     json.RawMessage `json:"artwork_url"`
	Lyrics         json.RawMessage `json:"lyrics"`
	SyncedLyrics   json.RawMessage `json:"synced_lyrics"`
}

// CatalogAlias is an alternate Spotify row merged by ISRC in catalog.jsonl.
type CatalogAlias struct {
	TrackURI       string   `json:"track_uri"`
	SpotifyTrackID string   `json:"spotify_track_id"`
	Title          string   `json:"title"`
	Artists        []string `json:"artists"`
	Album          string   `json:"album"`
	DurationMS     int64    `json:"duration_ms"`
	Context        string   `json:"context"`
}

// CatalogTrack is a validated import operation for one catalog track.
type CatalogTrack struct {
	TrackID string
	OpID    string
	Set     json.RawMessage
}

// CatalogStats is the import coverage report.
type CatalogStats struct {
	Lines             int            `json:"lines"`
	Tracks            int            `json:"tracks"`
	UniqueISRC        int            `json:"unique_isrc"`
	AliasEntries      int            `json:"alias_entries"`
	TracksWithAliases int            `json:"tracks_with_aliases"`
	TopRank           int            `json:"top_rank"`
	Contexts          map[string]int `json:"contexts"`
	MissingSpotifyID  int            `json:"missing_spotify_track_id"`
}

// ParseCatalog validates all lines and converts each track into an add op.
func ParseCatalog(r io.Reader) ([]CatalogTrack, CatalogStats, error) {
	stats := CatalogStats{Contexts: map[string]int{}}
	var out []CatalogTrack
	seenIDs := map[string]bool{}
	seenISRC := map[string]bool{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		stats.Lines++
		var row CatalogRow
		if err := DecodeStrict([]byte(line), &row); err != nil {
			return nil, stats, fmt.Errorf("line %d: %w", lineNo, err)
		}
		isrc := strings.ToUpper(strings.TrimSpace(row.ISRC))
		if isrc == "" {
			return nil, stats, fmt.Errorf("line %d (%s): field isrc: required", lineNo, row.ID)
		}
		if !isrcRe.MatchString(isrc) {
			return nil, stats, fmt.Errorf("line %d (%s): field isrc: invalid ISRC %q", lineNo, row.ID, row.ISRC)
		}
		if row.ID != "trk_"+isrc {
			return nil, stats, fmt.Errorf("line %d (%s): field id: must equal trk_<normalized isrc> (trk_%s)", lineNo, row.ID, isrc)
		}
		if !ValidTrackID(row.ID) {
			return nil, stats, fmt.Errorf("line %d (%s): field id: invalid id", lineNo, row.ID)
		}
		if seenIDs[row.ID] {
			return nil, stats, fmt.Errorf("line %d (%s): field id: duplicate id", lineNo, row.ID)
		}
		seenIDs[row.ID] = true
		if seenISRC[isrc] {
			return nil, stats, fmt.Errorf("line %d (%s): field isrc: duplicate isrc %q", lineNo, row.ID, isrc)
		}
		seenISRC[isrc] = true

		artists := make([]string, len(row.Artists))
		copy(artists, row.Artists)
		contexts := make([]string, len(row.Contexts))
		copy(contexts, row.Contexts)
		aliases := make([]map[string]any, 0, len(row.Aliases))
		for _, a := range row.Aliases {
			aliasArtists := make([]string, len(a.Artists))
			copy(aliasArtists, a.Artists)
			ca := map[string]any{
				"spotify_uri":      a.TrackURI,
				"spotify_track_id": a.SpotifyTrackID,
				"title":            a.Title,
				"artists":          aliasArtists,
				"album":            a.Album,
				"duration_ms":      a.DurationMS,
			}
			if a.Context != "" {
				ca["contexts"] = []string{a.Context}
			}
			aliases = append(aliases, ca)
		}
		fields := map[string]any{
			"isrc":         isrc,
			"title":        row.Title,
			"artists":      artists,
			"album":        row.Album,
			"release_date": row.ReleaseDate,
			"duration_ms":  row.DurationMS,
			"label":        row.Label,
			"added_at":     row.AddedAt,
			"contexts":     contexts,
			"top_rank":     row.TopRank,
			"aliases":      aliases,
			"ids": map[string]any{
				"spotify_track_id": row.SpotifyTrackID,
				"spotify_uri":      row.SpotifyURI,
			},
		}
		if raw, present := row.ArtworkURL, len(bytes.TrimSpace(row.ArtworkURL)) > 0; present {
			v, err := validateField("artwork_url", raw)
			if err != nil {
				return nil, stats, fmt.Errorf("line %d (%s): field artwork_url: %v", lineNo, row.ID, err)
			}
			if v != nil {
				fields["artwork_url"] = v
			}
		}
		if raw, present := row.Lyrics, len(bytes.TrimSpace(row.Lyrics)) > 0; present {
			v, err := validateField("lyrics", raw)
			if err != nil {
				return nil, stats, fmt.Errorf("line %d (%s): field lyrics: %v", lineNo, row.ID, err)
			}
			if v != nil {
				fields["lyrics"] = v
			}
		}
		if raw, present := row.SyncedLyrics, len(bytes.TrimSpace(row.SyncedLyrics)) > 0; present {
			v, err := validateField("synced_lyrics", raw)
			if err != nil {
				return nil, stats, fmt.Errorf("line %d (%s): field synced_lyrics: %v", lineNo, row.ID, err)
			}
			if v != nil {
				fields["synced_lyrics"] = v
			}
		}
		rawSet, err := json.Marshal(map[string]any{"add": fields})
		if err != nil {
			return nil, stats, fmt.Errorf("line %d (%s): marshal: %w", lineNo, row.ID, err)
		}
		ps, err := ParseSet(rawSet)
		if err != nil {
			return nil, stats, fmt.Errorf("line %d (%s): %w", lineNo, row.ID, err)
		}
		canon, err := ps.Canonical()
		if err != nil {
			return nil, stats, fmt.Errorf("line %d (%s): canonical: %w", lineNo, row.ID, err)
		}
		sum := sha256.Sum256(canon)
		out = append(out, CatalogTrack{
			TrackID: row.ID,
			OpID:    "catalog:" + row.ID + ":" + hex.EncodeToString(sum[:8]),
			Set:     canon,
		})
		stats.Tracks++
		stats.UniqueISRC++
		stats.AliasEntries += len(row.Aliases)
		if len(row.Aliases) > 0 {
			stats.TracksWithAliases++
		}
		if row.TopRank != nil {
			stats.TopRank++
		}
		if row.SpotifyTrackID == "" {
			stats.MissingSpotifyID++
		}
		for _, c := range contexts {
			stats.Contexts[c]++
		}
	}
	if err := sc.Err(); err != nil {
		return nil, stats, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TrackID < out[j].TrackID })
	return out, stats, nil
}
