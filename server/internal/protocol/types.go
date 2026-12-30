// Package protocol implements the Ponify manifest wire format, validation and deterministic reducer.
package protocol

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const TSFormat = "2006-01-02T15:04:05.000Z"

// ProtocolVersion is the server protocol version reported by GET /healthz.
const ProtocolVersion = 2

// ProtocolFeatures lists optional protocol capabilities reported by GET /healthz.
var ProtocolFeatures = []string{"album_completion", "artwork", "lyrics", "synced_lyrics"}

// MaxFutureSkew limits how far in the future an accepted ts/deleted_at may be.
// Past timestamps are accepted so offline outboxes can sync later.
const MaxFutureSkew = 5 * time.Minute

var (
	tsRe          = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`)
	isrcRe        = regexp.MustCompile(`^[A-Z0-9]{12}$`)
	sha256Re      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	trackIDRe     = regexp.MustCompile(`^trk_[A-Za-z0-9_-]{1,64}$`)
	opIDRe        = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
	deviceRe      = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	ulidTrackIDRe = regexp.MustCompile(`^trk_[0-9A-HJKMNP-TV-Z]{26}$`)
)

// ValidationError is a client-visible schema error.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func verr(format string, a ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...)}
}

// Alias is a canonical alias entry attached to a track.
type Alias struct {
	SpotifyURI     string   `json:"spotify_uri"`
	SpotifyTrackID *string  `json:"spotify_track_id"`
	Title          *string  `json:"title"`
	Artists        []string `json:"artists"`
	Album          *string  `json:"album"`
	DurationMS     *int64   `json:"duration_ms"`
	Contexts       []string `json:"contexts"`
	TopRank        *int64   `json:"top_rank"`
}

// AlbumCompletion is the protocol v2 album completion marker attached to a track.
// Struct field order is the canonical JSON key order:
// album, album_artist, complete, expected_total, expected_track_ids.
type AlbumCompletion struct {
	Album            string   `json:"album"`
	AlbumArtist      *string  `json:"album_artist"`
	Complete         bool     `json:"complete"`
	ExpectedTotal    int      `json:"expected_total"`
	ExpectedTrackIDs []string `json:"expected_track_ids"`
}

// Track is the materialized canonical track snapshot.
type Track struct {
	ID              string             `json:"id"`
	ISRC            *string            `json:"isrc"`
	Title           *string            `json:"title"`
	Artists         []string           `json:"artists"`
	Album           *string            `json:"album"`
	AlbumArtist     *string            `json:"album_artist"`
	ReleaseDate     *string            `json:"release_date"`
	DurationMS      *int64             `json:"duration_ms"`
	TrackNo         *int64             `json:"track_no"`
	DiscNo          *int64             `json:"disc_no"`
	Label           *string            `json:"label"`
	Path            *string            `json:"path"`
	Format          *string            `json:"format"`
	SizeBytes       *int64             `json:"size_bytes"`
	SHA256          *string            `json:"sha256"`
	Source          map[string]any     `json:"source"`
	AltSources      []map[string]any   `json:"alt_sources"`
	IDs             map[string]*string `json:"ids"`
	Contexts        []string           `json:"contexts"`
	TopRank         *int64             `json:"top_rank"`
	AddedAt         *string            `json:"added_at"`
	Aliases         []Alias            `json:"aliases"`
	AlbumCompletion *AlbumCompletion   `json:"album_completion"`
	ArtworkURL      *string            `json:"artwork_url"`
	Lyrics          *string            `json:"lyrics"`
	SyncedLyrics    *string            `json:"synced_lyrics"`
	Genres          []string           `json:"genres,omitempty"`
	Deleted         bool               `json:"deleted"`
	DeletedAt       *string            `json:"deleted_at"`
	UpdatedAt       string             `json:"updated_at"`
	UpdatedBy       string             `json:"updated_by"`
}

// Snapshot is a materialized manifest state at Seq.
type Snapshot struct {
	Seq    int64   `json:"seq"`
	Tracks []Track `json:"tracks"`
}

// WireOp is an operation as sent by a client in POST /v1/ops.
type WireOp struct {
	OpID     string          `json:"op_id"`
	DeviceID *string         `json:"device_id,omitempty"`
	TrackID  string          `json:"track_id"`
	TS       string          `json:"ts"`
	Set      json.RawMessage `json:"set"`
}

// StoredOp is an operation as stored and returned by the server.
type StoredOp struct {
	Seq        int64           `json:"seq"`
	OpID       string          `json:"op_id"`
	DeviceID   string          `json:"device_id"`
	TrackID    string          `json:"track_id"`
	TS         string          `json:"ts"`
	Set        json.RawMessage `json:"set"`
	ReceivedAt string          `json:"received_at,omitempty"`
}

// OpInsert is an operation ready to be persisted.
type OpInsert struct {
	OpID     string
	DeviceID string
	TrackID  string
	TS       string
	Payload  string
}

type SetAction string

const (
	SetAdd     SetAction = "add"
	SetUpdate  SetAction = "update"
	SetDelete  SetAction = "delete"
	SetRestore SetAction = "restore"
)

// ParsedSet is a validated, normalized operation set.
type ParsedSet struct {
	Action    SetAction
	Fields    map[string]any
	DeletedAt *string
}

// Canonical returns the canonical JSON representation of the set.
func (p ParsedSet) Canonical() (json.RawMessage, error) {
	m := map[string]any{}
	switch p.Action {
	case SetAdd:
		m["add"] = p.Fields
	case SetUpdate:
		m["update"] = p.Fields
	case SetDelete:
		m["deleted"] = true
		if p.DeletedAt != nil {
			m["deleted_at"] = *p.DeletedAt
		}
	case SetRestore:
		m["restore"] = true
	default:
		return nil, verr("unknown set action")
	}
	return json.Marshal(m)
}

// ValidTS checks the canonical HLC timestamp format (UTC, millisecond precision).
func ValidTS(s string) bool {
	if !tsRe.MatchString(s) {
		return false
	}
	_, err := time.Parse(TSFormat, s)
	return err == nil
}

func validRFC3339(s string) bool {
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

// CheckTSNotFuture rejects timestamps more than MaxFutureSkew ahead of now.
func CheckTSNotFuture(ts string, now time.Time) error {
	if !ValidTS(ts) {
		return verr("invalid timestamp")
	}
	t, err := time.Parse(TSFormat, ts)
	if err != nil {
		return verr("invalid timestamp")
	}
	if t.Sub(now.UTC()) > MaxFutureSkew {
		return verr("timestamp is more than %s ahead of server time", MaxFutureSkew)
	}
	return nil
}

// FormatTS formats time as canonical HLC timestamp.
func FormatTS(t time.Time) string {
	return t.UTC().Truncate(time.Millisecond).Format(TSFormat)
}

// NextHLC returns max(now, last+1ms) in canonical format.
func NextHLC(last string, now time.Time) string {
	cur := now.UTC().Truncate(time.Millisecond)
	if ValidTS(last) {
		prev, _ := time.Parse(TSFormat, last)
		if !prev.Before(cur) {
			cur = prev.Add(time.Millisecond)
		}
	}
	return FormatTS(cur)
}

// ValidTrackID validates a track id.
func ValidTrackID(s string) bool { return trackIDRe.MatchString(s) }

// ValidOpID validates an operation id.
func ValidOpID(s string) bool { return opIDRe.MatchString(s) }

// ValidDeviceID validates a device id.
func ValidDeviceID(s string) bool { return deviceRe.MatchString(s) }

// DecodeStrict decodes one JSON value, rejecting unknown fields and trailing data.
func DecodeStrict(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return verr("invalid JSON: %v", err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err == nil || !errors.Is(err, io.EOF) {
		return verr("trailing data after JSON value")
	}
	return nil
}

// ParseWireOp validates an operation from a request (without device_id ownership check).
func ParseWireOp(raw json.RawMessage) (WireOp, ParsedSet, string, error) {
	var w WireOp
	if err := DecodeStrict(raw, &w); err != nil {
		return w, ParsedSet{}, "", err
	}
	if !ValidOpID(w.OpID) {
		return w, ParsedSet{}, "", verr("invalid op_id")
	}
	if w.DeviceID != nil && !ValidDeviceID(*w.DeviceID) {
		return w, ParsedSet{}, "", verr("invalid device_id")
	}
	if !ValidTrackID(w.TrackID) {
		return w, ParsedSet{}, "", verr("invalid track_id")
	}
	if !ValidTS(w.TS) {
		return w, ParsedSet{}, "", verr("invalid ts (expected YYYY-MM-DDTHH:MM:SS.mmmZ)")
	}
	if len(w.Set) == 0 || string(bytes.TrimSpace(w.Set)) == "null" {
		return w, ParsedSet{}, "", verr("missing set")
	}
	ps, err := ParseSet(w.Set)
	if err != nil {
		return w, ParsedSet{}, "", err
	}
	canon, err := ps.Canonical()
	if err != nil {
		return w, ParsedSet{}, "", err
	}
	return w, ps, string(canon), nil
}

// ParseSet validates and normalizes the set object.
func ParseSet(raw json.RawMessage) (ParsedSet, error) {
	var top map[string]json.RawMessage
	if err := DecodeStrict(raw, &top); err != nil {
		return ParsedSet{}, verr("set must be a JSON object")
	}
	if len(top) == 0 {
		return ParsedSet{}, verr("empty set")
	}
	if rawAdd, ok := top["add"]; ok && len(top) == 1 {
		fields, err := parseFields(rawAdd, true)
		return ParsedSet{Action: SetAdd, Fields: fields}, err
	}
	if rawUpd, ok := top["update"]; ok && len(top) == 1 {
		fields, err := parseFields(rawUpd, false)
		return ParsedSet{Action: SetUpdate, Fields: fields}, err
	}
	if rawDel, ok := top["deleted"]; ok {
		for k := range top {
			if k != "deleted" && k != "deleted_at" {
				return ParsedSet{}, verr("unexpected key %q in delete set", k)
			}
		}
		var del bool
		if err := json.Unmarshal(rawDel, &del); err != nil || !del {
			return ParsedSet{}, verr("deleted must be true")
		}
		ps := ParsedSet{Action: SetDelete}
		if rawAt, ok := top["deleted_at"]; ok {
			if string(bytes.TrimSpace(rawAt)) != "null" {
				var at string
				if err := json.Unmarshal(rawAt, &at); err != nil || !ValidTS(at) {
					return ParsedSet{}, verr("invalid deleted_at")
				}
				ps.DeletedAt = &at
			}
		}
		return ps, nil
	}
	if rawRestore, ok := top["restore"]; ok && len(top) == 1 {
		var r bool
		if err := json.Unmarshal(rawRestore, &r); err != nil || !r {
			return ParsedSet{}, verr("restore must be true")
		}
		return ParsedSet{Action: SetRestore}, nil
	}
	return ParsedSet{}, verr("set must contain exactly one of add, update, deleted, restore")
}

func parseFields(raw json.RawMessage, isAdd bool) (map[string]any, error) {
	if string(bytes.TrimSpace(raw)) == "null" {
		return nil, verr("add/update must be a JSON object")
	}
	var obj map[string]json.RawMessage
	if err := DecodeStrict(raw, &obj); err != nil {
		return nil, verr("add/update must be a JSON object")
	}
	if len(obj) == 0 {
		return nil, verr("add/update must not be empty")
	}
	fields := make(map[string]any, len(obj))
	for name, rv := range obj {
		v, err := validateField(name, rv)
		if err != nil {
			return nil, verr("%s: %v", name, err)
		}
		fields[name] = v
	}
	if isAdd {
		title, _ := fields["title"].(string)
		if title == "" {
			return nil, verr("add requires non-empty title")
		}
	}
	return fields, nil
}

func validateField(name string, raw json.RawMessage) (any, error) {
	switch name {
	case "isrc":
		s, err := parseString(raw, false, 64)
		if err != nil || !isrcRe.MatchString(s) {
			return nil, verr("isrc must be 12 uppercase alphanumeric characters")
		}
		return s, nil
	case "title":
		return parseString(raw, false, 1000)
	case "artists":
		return parseStringList(raw, 50, 500, false)
	case "album", "album_artist", "label":
		return parseString(raw, true, 1000)
	case "release_date":
		return parseString(raw, true, 32)
	case "duration_ms":
		return parseInt(raw, 0, 86_400_000)
	case "track_no", "disc_no":
		return parseInt(raw, 0, 10000)
	case "path":
		s, err := parseString(raw, false, 1024)
		if err != nil {
			return nil, err
		}
		if err := ValidPath(s); err != nil {
			return nil, err
		}
		return s, nil
	case "format":
		return parseString(raw, false, 32)
	case "size_bytes":
		return parseInt(raw, 0, 1<<50)
	case "sha256":
		s, err := parseString(raw, false, 64)
		if err != nil || !sha256Re.MatchString(s) {
			return nil, verr("sha256 must be 64 lowercase hex characters")
		}
		return s, nil
	case "source":
		return parseSource(raw)
	case "alt_sources":
		var arr []json.RawMessage
		if err := json.Unmarshal(raw, &arr); err != nil || arr == nil {
			return nil, verr("alt_sources must be an array")
		}
		if len(arr) > 64 {
			return nil, verr("alt_sources: too many entries")
		}
		type keyedRecipe struct {
			key string
			obj map[string]any
		}
		items := make([]keyedRecipe, 0, len(arr))
		seen := map[string]bool{}
		total := 0
		for _, item := range arr {
			obj, err := parseRecipeObject(item)
			if err != nil {
				return nil, err
			}
			b, err := json.Marshal(obj)
			if err != nil {
				return nil, verr("alt_sources: invalid entry")
			}
			total += len(b)
			if total > 65536 {
				return nil, verr("alt_sources too large")
			}
			if !seen[string(b)] {
				seen[string(b)] = true
				items = append(items, keyedRecipe{key: string(b), obj: obj})
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].key < items[j].key })
		out := make([]map[string]any, len(items))
		for i := range items {
			out[i] = items[i].obj
		}
		return out, nil
	case "ids":
		var m map[string]json.RawMessage
		if err := DecodeStrict(raw, &m); err != nil || m == nil {
			return nil, verr("ids must be an object")
		}
		if len(m) > 32 {
			return nil, verr("ids: too many keys")
		}
		out := make(map[string]*string, len(m))
		for k, v := range m {
			if k == "" || len(k) > 64 {
				return nil, verr("ids: invalid key")
			}
			if string(bytes.TrimSpace(v)) == "null" {
				out[k] = nil
				continue
			}
			var s string
			if err := json.Unmarshal(v, &s); err != nil || len(s) > 512 {
				return nil, verr("ids[%q] must be a string or null", k)
			}
			out[k] = &s
		}
		return out, nil
	case "contexts":
		list, err := parseStringList(raw, 32, 64, true)
		if err != nil {
			return nil, err
		}
		return list, nil
	case "top_rank":
		if string(bytes.TrimSpace(raw)) == "null" {
			return nil, nil
		}
		return parseInt(raw, 1, 1_000_000)
	case "added_at":
		s, err := parseString(raw, false, 64)
		if err != nil || !validRFC3339(s) {
			return nil, verr("added_at must be RFC3339")
		}
		return s, nil
	case "aliases":
		return parseAliases(raw)
	case "album_completion":
		ac, err := parseAlbumCompletion(raw)
		if err != nil {
			return nil, err
		}
		if ac == nil {
			return nil, nil
		}
		return ac, nil
	case "artwork_url":
		return parseArtworkURL(raw)
	case "lyrics":
		return parseLyrics(raw, "lyrics")
	case "synced_lyrics":
		return parseLyrics(raw, "synced_lyrics")
	case "genres":
		if string(bytes.TrimSpace(raw)) == "null" {
			return nil, nil
		}
		return parseStringList(raw, 16, 64, true)
	default:
		return nil, verr("unknown field %q", name)
	}
}

// parseArtworkURL validates artwork_url: null clears the field, otherwise an
// absolute http(s) URL (<=2048 bytes, UTF-8, no controls/edge whitespace,
// non-empty host, no userinfo). The URL is stored verbatim (no canonicalization).
func parseArtworkURL(raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "null" {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return nil, verr("expected string or null")
	}
	if s == "" {
		return nil, verr("must not be empty")
	}
	if len(s) > 2048 {
		return nil, verr("string too long (max 2048 bytes)")
	}
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return nil, verr("invalid UTF-8 or NUL in string")
	}
	if strings.TrimSpace(s) != s {
		return nil, verr("must not have leading or trailing whitespace")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return nil, verr("control character in URL")
		}
		if unicode.IsSpace(r) {
			return nil, verr("whitespace in URL")
		}
	}
	u, err := url.Parse(s)
	if err != nil || !u.IsAbs() || u.Host == "" || u.Hostname() == "" {
		return nil, verr("must be an absolute http(s) URL with non-empty host")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, verr("scheme must be http or https")
	}
	if u.User != nil {
		return nil, verr("userinfo is not allowed in URL")
	}
	return s, nil
}

// parseLyrics validates a lyrics-like field (lyrics, synced_lyrics): null
// clears the field, otherwise a UTF-8 string up to 65536 bytes with no NUL and
// no control characters except newline, CR and tab. The value is stored
// verbatim; an empty string is valid and distinct from null (use null for
// clearing).
func parseLyrics(raw json.RawMessage, field string) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "null" {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return nil, verr("expected string or null")
	}
	if len(s) > 65536 {
		return nil, verr("string too long (max 65536 bytes)")
	}
	if !utf8.ValidString(s) {
		return nil, verr("invalid UTF-8")
	}
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if r == 0 || unicode.IsControl(r) {
			return nil, verr("control character in %s", field)
		}
	}
	return s, nil
}

// parseAlbumCompletion validates album_completion. It returns nil for JSON null
// (a field-level clear) and a canonical object otherwise.
func parseAlbumCompletion(raw json.RawMessage) (*AlbumCompletion, error) {
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "null" {
		return nil, nil
	}
	var obj map[string]json.RawMessage
	if err := DecodeStrict(trimmed, &obj); err != nil || obj == nil {
		return nil, verr("must be an object or null")
	}
	required := []string{"album", "album_artist", "complete", "expected_total", "expected_track_ids"}
	allowed := map[string]bool{}
	for _, k := range required {
		allowed[k] = true
	}
	for k := range obj {
		if !allowed[k] {
			return nil, verr("unknown field %q", k)
		}
	}
	for _, k := range required {
		if _, ok := obj[k]; !ok {
			return nil, verr("missing field %q", k)
		}
	}
	album, err := parseAlbumCompletionText(obj["album"], false, "album")
	if err != nil {
		return nil, err
	}
	ac := &AlbumCompletion{Album: album}
	if string(bytes.TrimSpace(obj["album_artist"])) == "null" {
		ac.AlbumArtist = nil
	} else {
		artist, err := parseAlbumCompletionText(obj["album_artist"], false, "album_artist")
		if err != nil {
			return nil, err
		}
		ac.AlbumArtist = &artist
	}
	complete, err := parseStrictBool(obj["complete"])
	if err != nil {
		return nil, verr("complete: expected boolean")
	}
	ac.Complete = complete
	total, err := parseInt(obj["expected_total"], 1, 500)
	if err != nil {
		return nil, verr("expected_total: %v", err)
	}
	ac.ExpectedTotal = int(total)
	rawIDs := bytes.TrimSpace(obj["expected_track_ids"])
	if string(rawIDs) == "null" {
		return nil, verr("expected_track_ids must be an array")
	}
	var ids []string
	if err := json.Unmarshal(rawIDs, &ids); err != nil {
		return nil, verr("expected_track_ids must be an array of strings")
	}
	if len(ids) > 500 {
		return nil, verr("expected_track_ids: too many entries")
	}
	for i, id := range ids {
		if !ValidTrackID(id) {
			return nil, verr("expected_track_ids[%d]: invalid track_id %q", i, id)
		}
	}
	sort.Strings(ids)
	ids = uniqueStrings(ids)
	if len(ids) != ac.ExpectedTotal {
		return nil, verr("expected_total (%d) must equal unique expected_track_ids count (%d)", ac.ExpectedTotal, len(ids))
	}
	if ids == nil {
		ids = []string{}
	}
	ac.ExpectedTrackIDs = ids
	return ac, nil
}

func parseAlbumCompletionText(raw json.RawMessage, allowEmpty bool, field string) (string, error) {
	s, err := parseString(raw, allowEmpty, 1024)
	if err != nil {
		return "", verr("%s: %v", field, err)
	}
	if !norm.NFC.IsNormalString(s) {
		return "", verr("%s: must be Unicode NFC", field)
	}
	return s, nil
}

func parseStrictBool(raw json.RawMessage) (bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "true" {
		return true, nil
	}
	if string(trimmed) == "false" {
		return false, nil
	}
	return false, verr("expected boolean")
}

func parseString(raw json.RawMessage, allowEmpty bool, maxLen int) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", verr("expected string")
	}
	if !allowEmpty && s == "" {
		return "", verr("string must not be empty")
	}
	if len(s) > maxLen {
		return "", verr("string too long")
	}
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return "", verr("invalid UTF-8 or NUL in string")
	}
	return s, nil
}

func parseInt(raw json.RawMessage, min, max int64) (int64, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return 0, verr("expected integer")
	}
	n, ok := v.(json.Number)
	if !ok {
		return 0, verr("expected integer")
	}
	i, err := n.Int64()
	if err != nil {
		return 0, verr("expected integer")
	}
	if i < min || i > max {
		return 0, verr("integer out of range")
	}
	return i, nil
}

func parseStringList(raw json.RawMessage, maxItems, maxLen int, sortUnique bool) ([]string, error) {
	var arr []string
	if err := json.Unmarshal(raw, &arr); err != nil || arr == nil {
		return nil, verr("expected array of strings")
	}
	if len(arr) > maxItems {
		return nil, verr("too many array items")
	}
	for i, s := range arr {
		if s == "" || len(s) > maxLen || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return nil, verr("invalid array string at %d", i)
		}
	}
	if sortUnique {
		sort.Strings(arr)
		out := arr[:0]
		for i, s := range arr {
			if i == 0 || s != arr[i-1] {
				out = append(out, s)
			}
		}
		arr = out
	}
	return arr, nil
}

// ValidPath validates a POSIX relative library path.
func ValidPath(p string) error {
	if p == "" || len(p) > 1024 {
		return verr("path: invalid length")
	}
	if !utf8.ValidString(p) || strings.ContainsRune(p, 0) {
		return verr("path: invalid UTF-8 or NUL")
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, "\\") {
		return verr("path: must be a relative POSIX path")
	}
	if !norm.NFC.IsNormalString(p) {
		return verr("path: must be Unicode NFC")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return verr("path: control character")
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return verr("path: traversal or empty segment")
		}
		if len(seg) > 255 || !utf8.ValidString(seg) {
			return verr("path: segment too long")
		}
	}
	return nil
}

var secretKeys = []string{"cookie", "token", "authorization", "password", "secret", "session", "arl"}

func checkNoSecretKeys(v any, depth int) error {
	if depth > 8 {
		return verr("source recipe nested too deep")
	}
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			lk := strings.ToLower(k)
			for _, bad := range secretKeys {
				if lk == bad || strings.Contains(lk, bad) {
					return verr("source recipe must not contain secret field %q", k)
				}
			}
			if err := checkNoSecretKeys(val, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for _, val := range t {
			if err := checkNoSecretKeys(val, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseRecipeObject(raw json.RawMessage) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, verr("recipe must be an object")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, verr("recipe must be an object")
	}
	t, ok := obj["type"].(string)
	if !ok || t == "" || len(t) > 64 {
		return nil, verr("recipe requires non-empty string type")
	}
	if err := checkNoSecretKeys(obj, 0); err != nil {
		return nil, err
	}
	b, err := json.Marshal(obj)
	if err != nil || len(b) > 65536 {
		return nil, verr("recipe too large")
	}
	return obj, nil
}

func parseSource(raw json.RawMessage) (map[string]any, error) {
	return parseRecipeObject(raw)
}

func parseAliases(raw json.RawMessage) ([]Alias, error) {
	if string(bytes.TrimSpace(raw)) == "null" {
		return nil, verr("aliases must be an array")
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, verr("aliases must be an array")
	}
	if len(arr) > 100 {
		return nil, verr("aliases: too many entries")
	}
	merged := make(map[string]*Alias, len(arr))
	for _, item := range arr {
		a, err := parseAlias(item)
		if err != nil {
			return nil, err
		}
		if dst, ok := merged[a.SpotifyURI]; ok {
			mergeAliasInto(dst, a)
		} else {
			cp := a
			merged[a.SpotifyURI] = &cp
		}
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Alias, 0, len(keys))
	for _, k := range keys {
		a := merged[k]
		if a.Artists == nil {
			a.Artists = []string{}
		}
		if a.Contexts == nil {
			a.Contexts = []string{}
		}
		sort.Strings(a.Contexts)
		a.Contexts = uniqueStrings(a.Contexts)
		out = append(out, *a)
	}
	return out, nil
}

// mergeAliasInto merges a later duplicate (same spotify_uri in one op) into dst:
// non-null scalars / non-empty artists from the later entry win, contexts union.
func mergeAliasInto(dst *Alias, src Alias) {
	if src.SpotifyTrackID != nil {
		dst.SpotifyTrackID = src.SpotifyTrackID
	}
	if src.Title != nil {
		dst.Title = src.Title
	}
	if len(src.Artists) > 0 {
		dst.Artists = src.Artists
	}
	if src.Album != nil {
		dst.Album = src.Album
	}
	if src.DurationMS != nil {
		dst.DurationMS = src.DurationMS
	}
	if src.TopRank != nil {
		dst.TopRank = src.TopRank
	}
	dst.Contexts = append(dst.Contexts, src.Contexts...)
	sort.Strings(dst.Contexts)
	dst.Contexts = uniqueStrings(dst.Contexts)
}

func uniqueStrings(in []string) []string {
	out := in[:0]
	for i, s := range in {
		if i == 0 || s != in[i-1] {
			out = append(out, s)
		}
	}
	return out
}

func parseAlias(raw json.RawMessage) (Alias, error) {
	var m map[string]json.RawMessage
	if err := DecodeStrict(raw, &m); err != nil {
		return Alias{}, verr("alias must be an object")
	}
	allowed := map[string]bool{
		"spotify_uri": true, "spotify_track_id": true, "title": true, "artists": true,
		"album": true, "duration_ms": true, "contexts": true, "top_rank": true,
	}
	var a Alias
	for k := range m {
		if !allowed[k] {
			return Alias{}, verr("alias: unknown field %q", k)
		}
	}
	rawURI, ok := m["spotify_uri"]
	if !ok {
		return Alias{}, verr("alias requires spotify_uri")
	}
	uri, err := parseString(rawURI, false, 256)
	if err != nil || !strings.HasPrefix(uri, "spotify:") {
		return Alias{}, verr("alias: invalid spotify_uri")
	}
	a.SpotifyURI = uri
	optString := func(key string) (*string, error) {
		r, ok := m[key]
		if !ok || string(bytes.TrimSpace(r)) == "null" {
			return nil, nil
		}
		s, err := parseString(r, true, 1000)
		if err != nil {
			return nil, err
		}
		return &s, nil
	}
	if a.SpotifyTrackID, err = optString("spotify_track_id"); err != nil {
		return Alias{}, verr("alias.spotify_track_id invalid")
	}
	if a.Title, err = optString("title"); err != nil {
		return Alias{}, verr("alias.title invalid")
	}
	if a.Album, err = optString("album"); err != nil {
		return Alias{}, verr("alias.album invalid")
	}
	if r, ok := m["artists"]; ok && string(bytes.TrimSpace(r)) != "null" {
		list, err := parseStringList(r, 50, 500, false)
		if err != nil {
			return Alias{}, verr("alias.artists invalid")
		}
		a.Artists = list
	} else {
		a.Artists = []string{}
	}
	if r, ok := m["duration_ms"]; ok && string(bytes.TrimSpace(r)) != "null" {
		v, err := parseInt(r, 0, 86_400_000)
		if err != nil {
			return Alias{}, verr("alias.duration_ms invalid")
		}
		a.DurationMS = &v
	}
	if r, ok := m["top_rank"]; ok && string(bytes.TrimSpace(r)) != "null" {
		v, err := parseInt(r, 1, 1_000_000)
		if err != nil {
			return Alias{}, verr("alias.top_rank invalid")
		}
		a.TopRank = &v
	}
	if r, ok := m["contexts"]; ok && string(bytes.TrimSpace(r)) != "null" {
		list, err := parseStringList(r, 32, 64, true)
		if err != nil {
			return Alias{}, verr("alias.contexts invalid")
		}
		a.Contexts = list
	} else {
		a.Contexts = []string{}
	}
	return a, nil
}

// StringPtr returns a pointer to s.
func StringPtr(s string) *string { return &s }

// HashToken returns lowercase sha256 hex of a bearer token.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
