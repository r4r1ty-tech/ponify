package store

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
)

const maxTopItems = 50

// ListeningEvent represents a single listening event persisted for stats.
type ListeningEvent struct {
	EventID       string
	UserID        string
	DeviceID      string
	TrackID       string
	Title         string
	Artists       []string
	Album         string
	Genres        []string
	StartedAt     string
	ListenedMS    int64
	DurationMS    int64
	Completed     bool
	SourceContext string
	ReceivedAt    string
}

// TopTrack is an aggregated track entry in StatsSummary.
type TopTrack struct {
	TrackID    string   `json:"track_id"`
	Title      string   `json:"title"`
	Artists    []string `json:"artists"`
	Album      string   `json:"album"`
	Plays      int64    `json:"plays"`
	ListenedMS int64    `json:"listened_ms"`
}

// TopNameStat is an aggregated artist/album/genre entry in StatsSummary.
type TopNameStat struct {
	Name       string `json:"name"`
	Plays      int64  `json:"plays"`
	ListenedMS int64  `json:"listened_ms"`
}

// DeviceStats is an aggregated per-device entry in StatsSummary.
type DeviceStats struct {
	DeviceID   string `json:"device_id"`
	Plays      int64  `json:"plays"`
	ListenedMS int64  `json:"listened_ms"`
}

// StatsSummary holds aggregated listening statistics for a user.
type StatsSummary struct {
	TotalListenedMS int64         `json:"total_listened_ms"`
	TotalPlays      int64         `json:"total_plays"`
	TopTracks       []TopTrack    `json:"top_tracks"`
	TopArtists      []TopNameStat `json:"top_artists"`
	TopAlbums       []TopNameStat `json:"top_albums"`
	TopGenres       []TopNameStat `json:"top_genres"`
	ByDevice        []DeviceStats `json:"by_device"`
}

// InsertListeningEvents inserts listening events idempotently by event_id.
func (s *Store) InsertListeningEvents(events []ListeningEvent, now string) (accepted, duplicates int, err error) {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return 0, 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	stmt, err := tx.Prepare(`
INSERT OR IGNORE INTO listening_events(
  event_id, user_id, device_id, track_id, title, artists_json, album, genres_json,
  started_at, listened_ms, duration_ms, completed, source_context, received_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, 0, err
	}
	defer stmt.Close()

	for _, ev := range events {
		artists := ev.Artists
		if artists == nil {
			artists = []string{}
		}
		genres := ev.Genres
		if genres == nil {
			genres = []string{}
		}
		artistsJSON, err := json.Marshal(artists)
		if err != nil {
			return 0, 0, fmt.Errorf("marshal artists: %w", err)
		}
		genresJSON, err := json.Marshal(genres)
		if err != nil {
			return 0, 0, fmt.Errorf("marshal genres: %w", err)
		}
		completed := 0
		if ev.Completed {
			completed = 1
		}
		res, execErr := stmt.Exec(
			ev.EventID, ev.UserID, ev.DeviceID, ev.TrackID, ev.Title, string(artistsJSON),
			ev.Album, string(genresJSON), ev.StartedAt, ev.ListenedMS, ev.DurationMS,
			completed, ev.SourceContext, now,
		)
		if execErr != nil {
			err = execErr
			return 0, 0, fmt.Errorf("insert listening event: %w", err)
		}
		n, raErr := res.RowsAffected()
		if raErr != nil {
			err = raErr
			return 0, 0, raErr
		}
		if n > 0 {
			accepted++
		} else {
			duplicates++
		}
	}

	if err = tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("commit listening events: %w", err)
	}
	return accepted, duplicates, nil
}

// GetStatsSummary aggregates listening statistics for userID starting at sinceISO
// (empty string means all events).
func (s *Store) GetStatsSummary(userID, sinceISO string) (StatsSummary, error) {
	query := `
SELECT device_id, track_id, title, artists_json, album, genres_json, listened_ms
FROM listening_events
WHERE user_id = ?`
	args := []any{userID}
	if sinceISO != "" {
		query += ` AND started_at >= ?`
		args = append(args, sinceISO)
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return StatsSummary{}, fmt.Errorf("query listening events: %w", err)
	}
	defer rows.Close()

	var totalMS, totalPlays int64
	tracks := map[string]*TopTrack{}
	artists := map[string]*TopNameStat{}
	albums := map[string]*TopNameStat{}
	genres := map[string]*TopNameStat{}
	devices := map[string]*DeviceStats{}

	for rows.Next() {
		var devID, trackID, title, artistsJSON, album, genresJSON string
		var listenedMS int64
		if err := rows.Scan(&devID, &trackID, &title, &artistsJSON, &album, &genresJSON, &listenedMS); err != nil {
			return StatsSummary{}, err
		}
		totalMS += listenedMS
		totalPlays++

		var artistList []string
		_ = json.Unmarshal([]byte(artistsJSON), &artistList)
		var genreList []string
		_ = json.Unmarshal([]byte(genresJSON), &genreList)

		tt, ok := tracks[trackID]
		if !ok {
			tt = &TopTrack{TrackID: trackID, Title: title, Artists: artistList, Album: album}
			if tt.Artists == nil {
				tt.Artists = []string{}
			}
			tracks[trackID] = tt
		} else {
			if tt.Title == "" && title != "" {
				tt.Title = title
			}
			if len(tt.Artists) == 0 && len(artistList) > 0 {
				tt.Artists = artistList
			}
			if tt.Album == "" && album != "" {
				tt.Album = album
			}
		}
		tt.Plays++
		tt.ListenedMS += listenedMS

		for _, a := range artistList {
			if a == "" {
				continue
			}
			st, ok := artists[a]
			if !ok {
				st = &TopNameStat{Name: a}
				artists[a] = st
			}
			st.Plays++
			st.ListenedMS += listenedMS
		}

		if album != "" {
			st, ok := albums[album]
			if !ok {
				st = &TopNameStat{Name: album}
				albums[album] = st
			}
			st.Plays++
			st.ListenedMS += listenedMS
		}

		for _, g := range genreList {
			if g == "" {
				continue
			}
			st, ok := genres[g]
			if !ok {
				st = &TopNameStat{Name: g}
				genres[g] = st
			}
			st.Plays++
			st.ListenedMS += listenedMS
		}

		ds, ok := devices[devID]
		if !ok {
			ds = &DeviceStats{DeviceID: devID}
			devices[devID] = ds
		}
		ds.Plays++
		ds.ListenedMS += listenedMS
	}
	if err := rows.Err(); err != nil {
		return StatsSummary{}, err
	}

	topTracks := make([]TopTrack, 0, len(tracks))
	for _, v := range tracks {
		topTracks = append(topTracks, *v)
	}
	sort.Slice(topTracks, func(i, j int) bool {
		if topTracks[i].ListenedMS != topTracks[j].ListenedMS {
			return topTracks[i].ListenedMS > topTracks[j].ListenedMS
		}
		if topTracks[i].Plays != topTracks[j].Plays {
			return topTracks[i].Plays > topTracks[j].Plays
		}
		return topTracks[i].TrackID < topTracks[j].TrackID
	})
	if len(topTracks) > maxTopItems {
		topTracks = topTracks[:maxTopItems]
	}

	sortNameStats := func(m map[string]*TopNameStat) []TopNameStat {
		out := make([]TopNameStat, 0, len(m))
		for _, v := range m {
			out = append(out, *v)
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].ListenedMS != out[j].ListenedMS {
				return out[i].ListenedMS > out[j].ListenedMS
			}
			if out[i].Plays != out[j].Plays {
				return out[i].Plays > out[j].Plays
			}
			return out[i].Name < out[j].Name
		})
		if len(out) > maxTopItems {
			out = out[:maxTopItems]
		}
		return out
	}

	byDevice := make([]DeviceStats, 0, len(devices))
	for _, v := range devices {
		byDevice = append(byDevice, *v)
	}
	sort.Slice(byDevice, func(i, j int) bool {
		if byDevice[i].ListenedMS != byDevice[j].ListenedMS {
			return byDevice[i].ListenedMS > byDevice[j].ListenedMS
		}
		if byDevice[i].Plays != byDevice[j].Plays {
			return byDevice[i].Plays > byDevice[j].Plays
		}
		return byDevice[i].DeviceID < byDevice[j].DeviceID
	})

	return StatsSummary{
		TotalListenedMS: totalMS,
		TotalPlays:      totalPlays,
		TopTracks:       topTracks,
		TopArtists:      sortNameStats(artists),
		TopAlbums:       sortNameStats(albums),
		TopGenres:       sortNameStats(genres),
		ByDevice:        byDevice,
	}, nil
}

// DeleteListeningEventsForUser removes all listening events belonging to userID.
func (s *Store) DeleteListeningEventsForUser(userID string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM listening_events WHERE user_id = ?`, userID)
	if err != nil {
		return 0, fmt.Errorf("delete listening events: %w", err)
	}
	return res.RowsAffected()
}
