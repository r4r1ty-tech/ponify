// Package connect implements the in-memory SSE hub for Ponify Connect.
package connect

import (
	"fmt"
	"sync"
)

const subscriberBufSize = 32

// PlaybackState is the latest playback state reported by a device.
type PlaybackState struct {
	TrackID       string   `json:"track_id,omitempty"`
	Title         string   `json:"title,omitempty"`
	Artists       []string `json:"artists,omitempty"`
	Album         string   `json:"album,omitempty"`
	ArtworkURL    string   `json:"artwork_url,omitempty"`
	PositionMS    int64    `json:"position_ms"`
	DurationMS    int64    `json:"duration_ms,omitempty"`
	IsPlaying     bool     `json:"is_playing"`
	Volume        *float64 `json:"volume,omitempty"`
	Shuffle       *bool    `json:"shuffle,omitempty"`
	RepeatMode    string   `json:"repeat_mode,omitempty"`
	QueueTrackIDs []string `json:"queue_track_ids,omitempty"`
	QueueIndex    *int     `json:"queue_index,omitempty"`
	UpdatedAt     string   `json:"updated_at,omitempty"`
}

// Event is a single SSE message.
type Event struct {
	Type string
	Data []byte
}

// FormatSSE formats an Event according to the Server-Sent Events wire format.
func FormatSSE(evt Event) []byte {
	return []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", evt.Type, evt.Data))
}

// DeviceStatus is a snapshot of a device's live Connect state.
type DeviceStatus struct {
	Online   bool
	IsActive bool
	State    *PlaybackState
}

// Subscriber represents an active SSE stream for a (userID, deviceID) pair.
type Subscriber struct {
	ID       uint64
	UserID   string
	DeviceID string
	Ch       chan Event
	done     chan struct{}
	once     sync.Once
}

// Done returns a channel closed when the subscriber is disconnected by the hub.
func (s *Subscriber) Done() <-chan struct{} { return s.done }

func (s *Subscriber) closeDone() {
	s.once.Do(func() {
		close(s.done)
	})
}

type userRoom struct {
	subs         map[string][]*Subscriber
	states       map[string]*PlaybackState
	activeDevice string
}

// Hub tracks online SSE connections and latest playback states isolated per userID.
type Hub struct {
	mu     sync.RWMutex
	nextID uint64
	rooms  map[string]*userRoom
}

// NewHub returns a new empty Connect hub.
func NewHub() *Hub {
	return &Hub{
		rooms: map[string]*userRoom{},
	}
}

func (h *Hub) roomLocked(userID string) *userRoom {
	rm, ok := h.rooms[userID]
	if !ok {
		rm = &userRoom{
			subs:   map[string][]*Subscriber{},
			states: map[string]*PlaybackState{},
		}
		h.rooms[userID] = rm
	}
	return rm
}

// Subscribe registers a new SSE subscriber for (userID, deviceID).
// It returns the subscriber and true if this was the device's first online stream.
func (h *Hub) Subscribe(userID, deviceID string) (*Subscriber, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	sub := &Subscriber{
		ID:       h.nextID,
		UserID:   userID,
		DeviceID: deviceID,
		Ch:       make(chan Event, subscriberBufSize),
		done:     make(chan struct{}),
	}
	rm := h.roomLocked(userID)
	wasOnline := len(rm.subs[deviceID]) > 0
	rm.subs[deviceID] = append(rm.subs[deviceID], sub)
	return sub, !wasOnline
}

// Unsubscribe removes sub from the hub.
// It returns true if the device now has no remaining online streams.
func (h *Hub) Unsubscribe(sub *Subscriber) bool {
	if sub == nil {
		return false
	}
	sub.closeDone()
	h.mu.Lock()
	defer h.mu.Unlock()
	rm, ok := h.rooms[sub.UserID]
	if !ok {
		return false
	}
	list := rm.subs[sub.DeviceID]
	for i, s := range list {
		if s.ID == sub.ID {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(rm.subs, sub.DeviceID)
		return true
	}
	rm.subs[sub.DeviceID] = list
	return false
}

// DisconnectDevice forces all active SSE streams for (userID, deviceID) to close.
func (h *Hub) DisconnectDevice(userID, deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	rm, ok := h.rooms[userID]
	if !ok {
		return
	}
	list := rm.subs[deviceID]
	delete(rm.subs, deviceID)
	for _, s := range list {
		s.closeDone()
	}
}

// IsOnline reports whether (userID, deviceID) has at least one active SSE stream.
func (h *Hub) IsOnline(userID, deviceID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	rm, ok := h.rooms[userID]
	if !ok {
		return false
	}
	return len(rm.subs[deviceID]) > 0
}

// SetActiveDevice marks deviceID as the active playback device for userID.
func (h *Hub) SetActiveDevice(userID, deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	rm := h.roomLocked(userID)
	rm.activeDevice = deviceID
}

// ActiveDevice returns the active device ID for userID, or "".
func (h *Hub) ActiveDevice(userID string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	rm, ok := h.rooms[userID]
	if !ok {
		return ""
	}
	return rm.activeDevice
}

func cloneState(st *PlaybackState) *PlaybackState {
	if st == nil {
		return nil
	}
	cp := *st
	if st.Artists != nil {
		cp.Artists = append([]string(nil), st.Artists...)
	}
	if st.QueueTrackIDs != nil {
		cp.QueueTrackIDs = append([]string(nil), st.QueueTrackIDs...)
	}
	if st.Volume != nil {
		v := *st.Volume
		cp.Volume = &v
	}
	if st.Shuffle != nil {
		v := *st.Shuffle
		cp.Shuffle = &v
	}
	if st.QueueIndex != nil {
		v := *st.QueueIndex
		cp.QueueIndex = &v
	}
	return &cp
}

// SetState updates the latest playback state for (userID, deviceID) and returns
// whether deviceID is the active playback device for userID.
func (h *Hub) SetState(userID, deviceID string, state PlaybackState) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	rm := h.roomLocked(userID)
	rm.states[deviceID] = cloneState(&state)
	if state.IsPlaying || rm.activeDevice == "" {
		rm.activeDevice = deviceID
	}
	return rm.activeDevice == deviceID
}

// Snapshot returns a copy of live online/active/state info for all known devices of userID.
func (h *Hub) Snapshot(userID string) map[string]DeviceStatus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := map[string]DeviceStatus{}
	rm, ok := h.rooms[userID]
	if !ok {
		return out
	}
	for devID, list := range rm.subs {
		if len(list) > 0 {
			ds := out[devID]
			ds.Online = true
			ds.IsActive = rm.activeDevice == devID
			out[devID] = ds
		}
	}
	for devID, st := range rm.states {
		ds := out[devID]
		ds.State = cloneState(st)
		ds.IsActive = rm.activeDevice == devID
		out[devID] = ds
	}
	if rm.activeDevice != "" {
		ds := out[rm.activeDevice]
		ds.IsActive = true
		out[rm.activeDevice] = ds
	}
	return out
}

func sendNonBlocking(sub *Subscriber, evt Event) bool {
	select {
	case sub.Ch <- evt:
		return true
	default:
		return false
	}
}

// SendToDevice delivers evt to active SSE streams of (userID, targetDeviceID).
// Returns true if at least one active stream accepted the event.
func (h *Hub) SendToDevice(userID, targetDeviceID string, evt Event) bool {
	h.mu.RLock()
	rm, ok := h.rooms[userID]
	if !ok {
		h.mu.RUnlock()
		return false
	}
	targets := append([]*Subscriber(nil), rm.subs[targetDeviceID]...)
	h.mu.RUnlock()

	delivered := false
	for _, sub := range targets {
		if sendNonBlocking(sub, evt) {
			delivered = true
		}
	}
	return delivered
}

// BroadcastExcept delivers evt to all active SSE streams of userID except excludeDeviceID.
func (h *Hub) BroadcastExcept(userID, excludeDeviceID string, evt Event) {
	h.mu.RLock()
	rm, ok := h.rooms[userID]
	if !ok {
		h.mu.RUnlock()
		return
	}
	var targets []*Subscriber
	for devID, list := range rm.subs {
		if devID == excludeDeviceID {
			continue
		}
		targets = append(targets, list...)
	}
	h.mu.RUnlock()

	for _, sub := range targets {
		sendNonBlocking(sub, evt)
	}
}

// BroadcastAll delivers evt to all active SSE streams of userID.
func (h *Hub) BroadcastAll(userID string, evt Event) {
	h.BroadcastExcept(userID, "", evt)
}
