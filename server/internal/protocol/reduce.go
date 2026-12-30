package protocol

import (
	"encoding/json"
	"errors"
	"sort"
)

type tuple struct {
	ts     string
	device string
	opID   string
}

func (a tuple) greater(b tuple) bool {
	if a.ts != b.ts {
		return a.ts > b.ts
	}
	if a.device != b.device {
		return a.device > b.device
	}
	return a.opID > b.opID
}

type reg struct {
	val any
	t   tuple
	set bool
}

func (r *reg) put(v any, t tuple) {
	if !r.set || t.greater(r.t) {
		r.val = v
		r.t = t
		r.set = true
	}
}

func putReg(m map[string]reg, name string, v any, t tuple) {
	r := m[name]
	r.put(v, t)
	m[name] = r
}

type aliasState struct {
	scalars  map[string]reg
	contexts map[string]struct{}
}

type trackState struct {
	id         string
	fields     map[string]reg
	aliases    map[string]*aliasState
	altSources map[string]map[string]any
	last       tuple
	hasLast    bool
}

type reducer struct {
	tracks map[string]*trackState
	seq    int64
}

// Reduce deterministically materializes all operations into a snapshot.
// Order of ops does not matter; conflicts use max(ts, device_id, op_id) per field.
func Reduce(ops []StoredOp) (Snapshot, error) {
	r := reducer{tracks: map[string]*trackState{}}
	for _, op := range ops {
		if err := r.apply(op); err != nil {
			return Snapshot{}, err
		}
		if op.Seq > r.seq {
			r.seq = op.Seq
		}
	}
	return Snapshot{Seq: r.seq, Tracks: r.build()}, nil
}

func (r *reducer) track(id string) *trackState {
	ts, ok := r.tracks[id]
	if !ok {
		ts = &trackState{
			id:         id,
			fields:     map[string]reg{},
			aliases:    map[string]*aliasState{},
			altSources: map[string]map[string]any{},
		}
		r.tracks[id] = ts
	}
	return ts
}

func (r *reducer) apply(op StoredOp) error {
	if !ValidTS(op.TS) || !ValidTrackID(op.TrackID) || op.OpID == "" || op.DeviceID == "" {
		return errors.New("invalid stored op")
	}
	ps, err := ParseSet(op.Set)
	if err != nil {
		return err
	}
	t := tuple{ts: op.TS, device: op.DeviceID, opID: op.OpID}
	ts := r.track(op.TrackID)
	if !ts.hasLast || t.greater(ts.last) {
		ts.last = t
		ts.hasLast = true
	}
	switch ps.Action {
	case SetAdd:
		for name, v := range ps.Fields {
			r.applyField(ts, name, v, t)
		}
		putReg(ts.fields, "deleted", false, t)
		putReg(ts.fields, "deleted_at", nil, t)
	case SetUpdate:
		for name, v := range ps.Fields {
			r.applyField(ts, name, v, t)
		}
	case SetDelete:
		putReg(ts.fields, "deleted", true, t)
		at := op.TS
		if ps.DeletedAt != nil {
			at = *ps.DeletedAt
		}
		putReg(ts.fields, "deleted_at", at, t)
	case SetRestore:
		putReg(ts.fields, "deleted", false, t)
		putReg(ts.fields, "deleted_at", nil, t)
	}
	return nil
}

func (r *reducer) applyField(ts *trackState, name string, v any, t tuple) {
	switch name {
	case "aliases":
		aliases, ok := v.([]Alias)
		if !ok {
			return
		}
		for _, a := range aliases {
			st, ok := ts.aliases[a.SpotifyURI]
			if !ok {
				st = &aliasState{scalars: map[string]reg{}, contexts: map[string]struct{}{}}
				ts.aliases[a.SpotifyURI] = st
			}
			if a.SpotifyTrackID != nil {
				putReg(st.scalars, "spotify_track_id", *a.SpotifyTrackID, t)
			}
			if a.Title != nil {
				putReg(st.scalars, "title", *a.Title, t)
			}
			if len(a.Artists) > 0 {
				putReg(st.scalars, "artists", a.Artists, t)
			}
			if a.Album != nil {
				putReg(st.scalars, "album", *a.Album, t)
			}
			if a.DurationMS != nil {
				putReg(st.scalars, "duration_ms", *a.DurationMS, t)
			}
			if a.TopRank != nil {
				putReg(st.scalars, "top_rank", *a.TopRank, t)
			}
			for _, c := range a.Contexts {
				st.contexts[c] = struct{}{}
			}
		}
	case "alt_sources":
		sources, ok := v.([]map[string]any)
		if !ok {
			return
		}
		for _, obj := range sources {
			b, err := json.Marshal(obj)
			if err == nil {
				ts.altSources[string(b)] = obj
			}
		}
	default:
		putReg(ts.fields, name, v, t)
	}
}

func (r *reducer) build() []Track {
	ids := make([]string, 0, len(r.tracks))
	for id := range r.tracks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Track, 0, len(ids))
	for _, id := range ids {
		out = append(out, buildTrack(r.tracks[id]))
	}
	return out
}

func buildTrack(ts *trackState) Track {
	tr := Track{
		ID:           ts.id,
		Artists:      strSlice(ts.fields, "artists"),
		AltSources:   make([]map[string]any, 0, len(ts.altSources)),
		IDs:          map[string]*string{},
		Contexts:     strSlice(ts.fields, "contexts"),
		Aliases:      make([]Alias, 0, len(ts.aliases)),
		ISRC:         strPtrField(ts.fields, "isrc"),
		Title:        strPtrField(ts.fields, "title"),
		Album:        strPtrField(ts.fields, "album"),
		AlbumArtist:  strPtrField(ts.fields, "album_artist"),
		ReleaseDate:  strPtrField(ts.fields, "release_date"),
		DurationMS:   intPtrField(ts.fields, "duration_ms"),
		TrackNo:      intPtrField(ts.fields, "track_no"),
		DiscNo:       intPtrField(ts.fields, "disc_no"),
		Label:        strPtrField(ts.fields, "label"),
		Path:         strPtrField(ts.fields, "path"),
		Format:       strPtrField(ts.fields, "format"),
		SizeBytes:    intPtrField(ts.fields, "size_bytes"),
		SHA256:       strPtrField(ts.fields, "sha256"),
		TopRank:      intPtrField(ts.fields, "top_rank"),
		AddedAt:      strPtrField(ts.fields, "added_at"),
		ArtworkURL:   strPtrField(ts.fields, "artwork_url"),
		Lyrics:       strPtrField(ts.fields, "lyrics"),
		SyncedLyrics: strPtrField(ts.fields, "synced_lyrics"),
	}
	if r, ok := ts.fields["genres"]; ok && r.set && r.val != nil {
		if g, ok := r.val.([]string); ok && len(g) > 0 {
			tr.Genres = g
		}
	}
	if r, ok := ts.fields["deleted"]; ok && r.set {
		tr.Deleted, _ = r.val.(bool)
	}
	tr.DeletedAt = strPtrField(ts.fields, "deleted_at")
	if r, ok := ts.fields["source"]; ok && r.set {
		tr.Source, _ = r.val.(map[string]any)
	}
	if r, ok := ts.fields["ids"]; ok && r.set {
		if m, ok := r.val.(map[string]*string); ok {
			tr.IDs = m
		}
	}
	if r, ok := ts.fields["album_completion"]; ok && r.set && r.val != nil {
		if ac, ok := r.val.(*AlbumCompletion); ok {
			tr.AlbumCompletion = ac
		}
	}
	keys := make([]string, 0, len(ts.altSources))
	for k := range ts.altSources {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		tr.AltSources = append(tr.AltSources, ts.altSources[k])
	}
	akeys := make([]string, 0, len(ts.aliases))
	for k := range ts.aliases {
		akeys = append(akeys, k)
	}
	sort.Strings(akeys)
	for _, k := range akeys {
		st := ts.aliases[k]
		a := Alias{
			SpotifyURI: k,
			Artists:    []string{},
			Contexts:   make([]string, 0, len(st.contexts)),
		}
		if r, ok := st.scalars["spotify_track_id"]; ok && r.set {
			v, _ := r.val.(string)
			a.SpotifyTrackID = &v
		}
		if r, ok := st.scalars["title"]; ok && r.set {
			v, _ := r.val.(string)
			a.Title = &v
		}
		if r, ok := st.scalars["artists"]; ok && r.set {
			if v, ok := r.val.([]string); ok {
				a.Artists = v
			}
		}
		if r, ok := st.scalars["album"]; ok && r.set {
			v, _ := r.val.(string)
			a.Album = &v
		}
		if r, ok := st.scalars["duration_ms"]; ok && r.set {
			v, _ := r.val.(int64)
			a.DurationMS = &v
		}
		if r, ok := st.scalars["top_rank"]; ok && r.set {
			v, _ := r.val.(int64)
			a.TopRank = &v
		}
		for c := range st.contexts {
			a.Contexts = append(a.Contexts, c)
		}
		sort.Strings(a.Contexts)
		tr.Aliases = append(tr.Aliases, a)
	}
	if ts.hasLast {
		tr.UpdatedAt = ts.last.ts
		tr.UpdatedBy = ts.last.device
	}
	return tr
}

func strPtrField(fields map[string]reg, name string) *string {
	r, ok := fields[name]
	if !ok || !r.set || r.val == nil {
		return nil
	}
	if v, ok := r.val.(string); ok {
		return &v
	}
	return nil
}

func intPtrField(fields map[string]reg, name string) *int64 {
	r, ok := fields[name]
	if !ok || !r.set || r.val == nil {
		return nil
	}
	if v, ok := r.val.(int64); ok {
		return &v
	}
	return nil
}

func strSlice(fields map[string]reg, name string) []string {
	r, ok := fields[name]
	if !ok || !r.set {
		return []string{}
	}
	if v, ok := r.val.([]string); ok {
		return v
	}
	return []string{}
}
