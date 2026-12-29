package protocol

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// AlbumCompletionRecord is one validated import operation from an
// album-completion JSONL file.
type AlbumCompletionRecord struct {
	TrackID string
	OpID    string
	Action  SetAction
	Set     json.RawMessage
}

// AlbumCompletionImportStats reports what an album-completion file contains.
type AlbumCompletionImportStats struct {
	Lines   int `json:"lines"`
	Records int `json:"records"`
	Adds    int `json:"adds"`
	Updates int `json:"updates"`
}

type albumCompletionRow struct {
	TrackID string          `json:"track_id"`
	Set     json.RawMessage `json:"set"`
}

// ParseAlbumCompletionRecords validates an entire album-completion JSONL file
// ({"track_id":"...","set":{"add":{...}}|{"update":{...}}}) and converts each
// line into a deterministic operation. Only add and update are accepted.
func ParseAlbumCompletionRecords(r io.Reader) ([]AlbumCompletionRecord, AlbumCompletionImportStats, error) {
	stats := AlbumCompletionImportStats{}
	var out []AlbumCompletionRecord
	seen := map[string]int{}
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
		var row albumCompletionRow
		if err := DecodeStrict([]byte(line), &row); err != nil {
			return nil, stats, fmt.Errorf("line %d: %w", lineNo, err)
		}
		if row.TrackID == "" {
			return nil, stats, fmt.Errorf("line %d: field track_id: required", lineNo)
		}
		if !ValidTrackID(row.TrackID) {
			return nil, stats, fmt.Errorf("line %d (%s): field track_id: invalid track_id", lineNo, row.TrackID)
		}
		if prevLine, dup := seen[row.TrackID]; dup {
			return nil, stats, fmt.Errorf("line %d (%s): field track_id: duplicate track_id (first seen at line %d)", lineNo, row.TrackID, prevLine)
		}
		seen[row.TrackID] = lineNo
		if len(row.Set) == 0 || string(strings.TrimSpace(string(row.Set))) == "null" {
			return nil, stats, fmt.Errorf("line %d (%s): field set: required", lineNo, row.TrackID)
		}

		// Pre-normalize add.isrc before ParseSet so lowercase/whitespace input is
		// validated exactly like import-catalog and canonical output stores the
		// normalized ISRC.
		setRaw, hasISRC, err := preprocessAlbumCompletionSet(row.Set)
		if err != nil {
			return nil, stats, fmt.Errorf("line %d (%s): %v", lineNo, row.TrackID, err)
		}
		ps, err := ParseSet(setRaw)
		if err != nil {
			return nil, stats, fmt.Errorf("line %d (%s): %v", lineNo, row.TrackID, err)
		}
		switch ps.Action {
		case SetAdd:
			if hasISRC {
				isrc, _ := ps.Fields["isrc"].(string)
				if row.TrackID != "trk_"+isrc {
					return nil, stats, fmt.Errorf("line %d (%s): field track_id: must equal trk_<normalized isrc> (trk_%s)", lineNo, row.TrackID, isrc)
				}
			} else if !ulidTrackIDRe.MatchString(row.TrackID) {
				return nil, stats, fmt.Errorf("line %d (%s): field track_id: add without isrc requires trk_<ULID> (26 uppercase Crockford base32)", lineNo, row.TrackID)
			}
			stats.Adds++
		case SetUpdate:
			stats.Updates++
		case SetDelete, SetRestore:
			return nil, stats, fmt.Errorf("line %d (%s): field set: only add or update is allowed", lineNo, row.TrackID)
		default:
			return nil, stats, fmt.Errorf("line %d (%s): field set: unknown action", lineNo, row.TrackID)
		}
		canon, err := ps.Canonical()
		if err != nil {
			return nil, stats, fmt.Errorf("line %d (%s): canonical: %v", lineNo, row.TrackID, err)
		}
		sum := sha256.Sum256(canon)
		out = append(out, AlbumCompletionRecord{
			TrackID: row.TrackID,
			OpID:    "album-completion:" + row.TrackID + ":" + hex.EncodeToString(sum[:8]),
			Action:  ps.Action,
			Set:     canon,
		})
		stats.Records++
	}
	if err := sc.Err(); err != nil {
		return nil, stats, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TrackID < out[j].TrackID })
	return out, stats, nil
}

// preprocessAlbumCompletionSet normalizes add.isrc and checks the track id
// shape for add rows. It returns the (possibly rewritten) set and whether the
// add object has an isrc key.
func preprocessAlbumCompletionSet(raw json.RawMessage) (json.RawMessage, bool, error) {
	var top map[string]json.RawMessage
	if err := DecodeStrict(raw, &top); err != nil {
		return nil, false, fmt.Errorf("field set: %v", err)
	}
	rawAdd, hasAdd := top["add"]
	if !hasAdd || len(top) != 1 {
		return raw, false, nil
	}
	var addFields map[string]json.RawMessage
	if err := json.Unmarshal(rawAdd, &addFields); err != nil || addFields == nil {
		// Let ParseSet produce the canonical error for malformed add.
		return raw, false, nil
	}
	rawISRC, hasISRC := addFields["isrc"]
	if !hasISRC {
		return raw, false, nil
	}
	if string(strings.TrimSpace(string(rawISRC))) == "null" {
		return nil, false, fmt.Errorf("field isrc: explicit null is not allowed")
	}
	var rawValue string
	if err := json.Unmarshal(rawISRC, &rawValue); err != nil {
		return nil, false, fmt.Errorf("field isrc: expected string")
	}
	isrc := strings.ToUpper(strings.TrimSpace(rawValue))
	if !isrcRe.MatchString(isrc) {
		return nil, false, fmt.Errorf("field isrc: invalid ISRC %q", rawValue)
	}
	normBytes, err := json.Marshal(isrc)
	if err != nil {
		return nil, false, fmt.Errorf("field isrc: %v", err)
	}
	addFields["isrc"] = normBytes
	newAdd, err := json.Marshal(addFields)
	if err != nil {
		return nil, false, fmt.Errorf("field add: %v", err)
	}
	newSet, err := json.Marshal(map[string]json.RawMessage{"add": newAdd})
	if err != nil {
		return nil, false, fmt.Errorf("field set: %v", err)
	}
	return newSet, true, nil
}
