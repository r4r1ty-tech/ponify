package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

const (
	statsMaxBodyBytes = 512 << 10 // 512 KiB
	statsMaxBatchSize = 200
	statsMaxListened  = 86_400_000
)

func storePendingCommand(cmdID, userID, targetDeviceID, fromDeviceID, cmdJSON, createdAt, expiresAt string) store.PendingCommand {
	return store.PendingCommand{
		CmdID:          cmdID,
		UserID:         userID,
		TargetDeviceID: targetDeviceID,
		FromDeviceID:   fromDeviceID,
		CommandJSON:    cmdJSON,
		CreatedAt:      createdAt,
		ExpiresAt:      expiresAt,
	}
}

type statsEventWire struct {
	EventID       string   `json:"event_id"`
	TrackID       string   `json:"track_id"`
	Title         string   `json:"title,omitempty"`
	Artists       []string `json:"artists,omitempty"`
	Album         string   `json:"album,omitempty"`
	Genres        []string `json:"genres,omitempty"`
	StartedAt     string   `json:"started_at"`
	ListenedMS    int64    `json:"listened_ms"`
	DurationMS    int64    `json:"duration_ms,omitempty"`
	Completed     bool     `json:"completed,omitempty"`
	SourceContext string   `json:"source_context,omitempty"`
}

type statsEventsReq struct {
	Events []statsEventWire `json:"events"`
}

func hasControlOrNUL(s string) bool {
	for _, r := range s {
		if r == 0 || r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validateStringSlice(items []string, maxCount, maxBytes int, field string) error {
	if len(items) > maxCount {
		return fmt.Errorf("%s: too many entries (max %d)", field, maxCount)
	}
	for i, s := range items {
		if s == "" || len(s) > maxBytes || !utf8.ValidString(s) || hasControlOrNUL(s) {
			return fmt.Errorf("%s[%d]: invalid value", field, i)
		}
	}
	return nil
}

func (s *Server) handleStatsEventsPost(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticate(w, r, info)
	if !ok {
		return
	}
	if r.ContentLength > statsMaxBodyBytes {
		if r.ContentLength <= maxBodyDrainBytes {
			if !drainOversizeBody(w, r, maxBodyDrainBytes) {
				w.Header().Set("Connection", "close")
			}
		} else {
			w.Header().Set("Connection", "close")
		}
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 512 KiB")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, statsMaxBodyBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 512 KiB")
			return
		}
		writeError(w, http.StatusBadRequest, "bad_request", "failed to read request body")
		return
	}
	var req statsEventsReq
	if err := protocol.DecodeStrict(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if len(req.Events) == 0 {
		writeError(w, http.StatusBadRequest, "empty_batch", "events must be a non-empty array")
		return
	}
	if len(req.Events) > statsMaxBatchSize {
		writeError(w, http.StatusBadRequest, "too_many_events", "batch exceeds 200 events")
		return
	}

	events := make([]store.ListeningEvent, 0, len(req.Events))
	for i, ev := range req.Events {
		ev.EventID = strings.TrimSpace(ev.EventID)
		ev.TrackID = strings.TrimSpace(ev.TrackID)
		if ev.EventID == "" || len(ev.EventID) > 128 || !utf8.ValidString(ev.EventID) || hasControlOrNUL(ev.EventID) {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: invalid event_id", i))
			return
		}
		if ev.TrackID == "" || len(ev.TrackID) > 128 || !utf8.ValidString(ev.TrackID) || hasControlOrNUL(ev.TrackID) {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: invalid track_id", i))
			return
		}
		startedAt, err := time.Parse(time.RFC3339Nano, ev.StartedAt)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: started_at must be RFC3339", i))
			return
		}
		if ev.ListenedMS < 0 || ev.ListenedMS > statsMaxListened {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: listened_ms out of range", i))
			return
		}
		if ev.DurationMS < 0 || ev.DurationMS > statsMaxListened {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: duration_ms out of range", i))
			return
		}
		if len(ev.Title) > 1000 || !utf8.ValidString(ev.Title) || hasControlOrNUL(ev.Title) {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: invalid title", i))
			return
		}
		if len(ev.Album) > 1000 || !utf8.ValidString(ev.Album) || hasControlOrNUL(ev.Album) {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: invalid album", i))
			return
		}
		if len(ev.SourceContext) > 128 || !utf8.ValidString(ev.SourceContext) || hasControlOrNUL(ev.SourceContext) {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: invalid source_context", i))
			return
		}
		if err := validateStringSlice(ev.Artists, 50, 500, "artists"); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: %s", i, err.Error()))
			return
		}
		if err := validateStringSlice(ev.Genres, 16, 64, "genres"); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_event", fmt.Sprintf("events[%d]: %s", i, err.Error()))
			return
		}
		events = append(events, store.ListeningEvent{
			EventID:       ev.EventID,
			UserID:        info.userID,
			DeviceID:      deviceID,
			TrackID:       ev.TrackID,
			Title:         ev.Title,
			Artists:       ev.Artists,
			Album:         ev.Album,
			Genres:        ev.Genres,
			StartedAt:     startedAt.UTC().Format(protocol.TSFormat),
			ListenedMS:    ev.ListenedMS,
			DurationMS:    ev.DurationMS,
			Completed:     ev.Completed,
			SourceContext: ev.SourceContext,
		})
	}

	nowStr := protocol.FormatTS(s.currentTime().UTC())
	accepted, duplicates, err := s.store.InsertListeningEvents(events, nowStr)
	if err != nil {
		s.logger.Error("stats_insert_error", "error", err, "device_id", deviceID)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to store listening events")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accepted":   accepted,
		"duplicates": duplicates,
	})
}

func (s *Server) handleStatsSummary(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if _, ok := s.authenticate(w, r, info); !ok {
		return
	}
	period := strings.TrimSpace(r.URL.Query().Get("period"))
	if period == "" {
		period = "30d"
	}
	now := s.currentTime().UTC()
	var sinceISO string
	switch period {
	case "7d":
		sinceISO = protocol.FormatTS(now.Add(-7 * 24 * time.Hour))
	case "30d":
		sinceISO = protocol.FormatTS(now.Add(-30 * 24 * time.Hour))
	case "365d":
		sinceISO = protocol.FormatTS(now.Add(-365 * 24 * time.Hour))
	case "all":
		sinceISO = ""
	default:
		writeError(w, http.StatusBadRequest, "invalid_query", "period must be one of 7d, 30d, 365d, all")
		return
	}

	sum, err := s.store.GetStatsSummary(info.userID, sinceISO)
	if err != nil {
		s.logger.Error("stats_summary_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to compute stats summary")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"period":            period,
		"total_listened_ms": sum.TotalListenedMS,
		"total_plays":       sum.TotalPlays,
		"top_tracks":        sum.TopTracks,
		"top_artists":       sum.TopArtists,
		"top_albums":        sum.TopAlbums,
		"top_genres":        sum.TopGenres,
		"by_device":         sum.ByDevice,
	})
}

func (s *Server) handleStatsEventsDelete(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if _, ok := s.authenticate(w, r, info); !ok {
		return
	}
	deleted, err := s.store.DeleteListeningEventsForUser(info.userID)
	if err != nil {
		s.logger.Error("stats_delete_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to delete listening events")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "deleted",
		"deleted": deleted,
	})
}
