package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/r4r1ty-tech/ponify/server/internal/connect"
	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
)

const (
	connectMaxBodyBytes    = 64 << 10 // 64 KiB
	connectCommandTTL      = 90 * time.Second
	defaultSSEHeartbeat    = 25 * time.Second
	connectPushTimeout     = 5 * time.Second
	connectMaxQueueTracks  = 2000
	connectMaxEndpointLen  = 1024
	connectMaxEventTypeLen = 64
)

var allowedCommandTypes = map[string]bool{
	"play":           true,
	"pause":          true,
	"toggle":         true,
	"seek":           true,
	"next":           true,
	"prev":           true,
	"volume":         true,
	"shuffle":        true,
	"repeat":         true,
	"download_track": true,
	"play_track":     true,
}

var (
	cgnatPrefix     = netip.MustParsePrefix("100.64.0.0/10")
	thisNetPrefix   = netip.MustParsePrefix("0.0.0.0/8")
	broadcastPrefix = netip.MustParsePrefix("255.255.255.255/32")
	upTopicRe       = regexp.MustCompile(`^up[A-Za-z0-9_-]+$`)
)

func validUnifiedPushTopic(suffix string) bool {
	return upTopicRe.MatchString(suffix)
}

func readConnectBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength > connectMaxBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body too large")
		return nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, connectMaxBodyBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body too large")
			return nil, false
		}
		writeError(w, http.StatusBadRequest, "bad_request", "failed to read request body")
		return nil, false
	}
	return body, true
}

func (s *Server) isAllowedPushIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if s.pushIPAllowed != nil {
		return s.pushIPAllowed(ip)
	}
	if !ip.IsValid() ||
		ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() ||
		cgnatPrefix.Contains(ip) ||
		thisNetPrefix.Contains(ip) ||
		broadcastPrefix.Contains(ip) {
		return false
	}
	return true
}

func (s *Server) lookupPushIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{addr.Unmap()}, nil
	}
	var ips []net.IP
	var err error
	if s.pushLookupIP != nil {
		ips, err = s.pushLookupIP(ctx, host)
	} else {
		ips, err = net.DefaultResolver.LookupIP(ctx, "ip", host)
	}
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if addr, ok := netip.AddrFromSlice(ip); ok {
			out = append(out, addr.Unmap())
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no IP addresses resolved")
	}
	return out, nil
}

func parsePushURL(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > connectMaxEndpointLen {
		return nil, errors.New("endpoint length must be 1..1024")
	}
	if !utf8.ValidString(raw) || strings.TrimSpace(raw) != raw {
		return nil, errors.New("invalid endpoint string")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.IsSpace(r) {
			return nil, errors.New("invalid character in endpoint")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("endpoint must be an absolute URL")
	}
	if u.User != nil {
		return nil, errors.New("userinfo is not allowed in endpoint")
	}
	if u.Fragment != "" {
		return nil, errors.New("fragment is not allowed in endpoint")
	}
	return u, nil
}

func (s *Server) validatePushEndpoint(ctx context.Context, raw string) (netip.Addr, error) {
	u, err := parsePushURL(raw)
	if err != nil {
		return netip.Addr{}, err
	}
	if u.Scheme != "https" {
		return netip.Addr{}, errors.New("endpoint scheme must be https")
	}
	if s.ntfyPublicURL != "" {
		if strings.HasPrefix(raw, s.ntfyPublicURL+"/") {
			suffix := strings.TrimPrefix(raw, s.ntfyPublicURL+"/")
			if !validUnifiedPushTopic(suffix) {
				return netip.Addr{}, errors.New("invalid UnifiedPush topic path")
			}
		} else if raw == s.ntfyPublicURL {
			return netip.Addr{}, errors.New("missing UnifiedPush topic path")
		}
	}
	ips, err := s.lookupPushIPs(ctx, u.Hostname())
	if err != nil {
		return netip.Addr{}, fmt.Errorf("resolve endpoint host: %w", err)
	}
	var chosen netip.Addr
	for _, ip := range ips {
		if !s.isAllowedPushIP(ip) {
			return netip.Addr{}, errors.New("endpoint resolves to disallowed IP address")
		}
		if !chosen.IsValid() {
			chosen = ip
		}
	}
	return chosen, nil
}

func (s *Server) rewriteInternalNtfyURL(endpoint string) (rewritten string, isInternal bool, blocked bool) {
	if s.ntfyPublicURL == "" {
		return endpoint, false, false
	}
	prefix := s.ntfyPublicURL + "/"
	if !strings.HasPrefix(endpoint, prefix) {
		if endpoint == s.ntfyPublicURL {
			return "", false, true
		}
		return endpoint, false, false
	}
	suffix := strings.TrimPrefix(endpoint, prefix)
	if !validUnifiedPushTopic(suffix) {
		return "", false, true
	}
	if s.ntfyInternalURL == "" {
		return endpoint, false, false
	}
	return s.ntfyInternalURL + "/" + suffix, true, false
}

type wakePushPayload struct {
	Type         string `json:"type"`
	CmdID        string `json:"cmd_id"`
	FromDeviceID string `json:"from_device_id"`
	CommandType  string `json:"command_type"`
}

func (s *Server) sendWakePush(ctx context.Context, endpoint, cmdID, fromDeviceID, commandType string) bool {
	targetURL, isInternal, blocked := s.rewriteInternalNtfyURL(endpoint)
	if blocked {
		s.logger.Warn("connect_push_invalid_ntfy_topic", "cmd_id", cmdID)
		return false
	}

	var client *http.Client
	var cleanup func()
	if isInternal {
		u, err := parsePushURL(targetURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			s.logger.Warn("connect_push_invalid_internal_url", "cmd_id", cmdID)
			return false
		}
		tr := &http.Transport{Proxy: nil}
		cleanup = tr.CloseIdleConnections
		client = &http.Client{
			Timeout:   connectPushTimeout,
			Transport: tr,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	} else {
		resolveCtx, cancel := context.WithTimeout(ctx, connectPushTimeout)
		pinnedIP, err := s.validatePushEndpoint(resolveCtx, targetURL)
		cancel()
		if err != nil {
			s.logger.Warn("connect_push_ssrf_blocked", "cmd_id", cmdID, "reason", err.Error())
			return false
		}
		dialer := &net.Dialer{Timeout: connectPushTimeout}
		tr := &http.Transport{
			Proxy: nil,
			DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
				_, port, splitErr := net.SplitHostPort(addr)
				if splitErr != nil {
					return nil, splitErr
				}
				return dialer.DialContext(dctx, network, net.JoinHostPort(pinnedIP.String(), port))
			},
		}
		cleanup = tr.CloseIdleConnections
		client = &http.Client{
			Timeout:   connectPushTimeout,
			Transport: tr,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	if cleanup != nil {
		defer cleanup()
	}

	payload, err := json.Marshal(wakePushPayload{
		Type:         "ponify_connect_wake",
		CmdID:        cmdID,
		FromDeviceID: fromDeviceID,
		CommandType:  commandType,
	})
	if err != nil {
		return false
	}

	pushCtx, cancel := context.WithTimeout(ctx, connectPushTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(pushCtx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		s.logger.Warn("connect_push_request_error", "cmd_id", cmdID, "error", err)
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Priority", "5")
	// Only send our internal ntfy token to the rewritten internal ntfy server.
	if isInternal && s.ntfyToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.ntfyToken)
	}

	resp, err := client.Do(req)
	if err != nil {
		s.logger.Warn("connect_push_send_error", "cmd_id", cmdID, "error", err)
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		s.logger.Warn("connect_push_bad_status", "cmd_id", cmdID, "status", resp.StatusCode)
		return false
	}
	return true
}

type connectDeviceView struct {
	DeviceID      string                 `json:"device_id"`
	DeviceName    string                 `json:"device_name"`
	Platform      string                 `json:"platform"`
	Status        string                 `json:"status"`
	IsActive      bool                   `json:"is_active"`
	Current       bool                   `json:"current"`
	LastSeenAt    *string                `json:"last_seen_at"`
	PlaybackState *connect.PlaybackState `json:"playback_state"`
}

func (s *Server) buildConnectDevices(userID, currentDeviceID string) ([]connectDeviceView, error) {
	devs, err := s.store.ListDevicesForUser(userID)
	if err != nil {
		return nil, err
	}
	pushMap, err := s.store.ListDevicePushEndpointsForUser(userID)
	if err != nil {
		return nil, err
	}
	snap := s.hub.Snapshot(userID)
	out := make([]connectDeviceView, 0, len(devs))
	for _, d := range devs {
		if d.Revoked {
			continue
		}
		live := snap[d.DeviceID]
		status := "offline"
		if live.Online {
			status = "online"
		} else if pushMap[d.DeviceID] != "" {
			status = "sleeping"
		}
		out = append(out, connectDeviceView{
			DeviceID:      d.DeviceID,
			DeviceName:    d.DeviceName,
			Platform:      d.Platform,
			Status:        status,
			IsActive:      live.IsActive,
			Current:       d.DeviceID == currentDeviceID,
			LastSeenAt:    d.LastSeenAt,
			PlaybackState: live.State,
		})
	}
	return out, nil
}

func (s *Server) broadcastDevicesUpdated(userID, excludeDeviceID string) {
	devs, err := s.buildConnectDevices(userID, "")
	if err != nil {
		s.logger.Warn("connect_devices_broadcast_error", "error", err)
		return
	}
	data, err := json.Marshal(map[string]any{"devices": devs})
	if err != nil {
		return
	}
	evt := connect.Event{Type: "devices_updated", Data: data}
	if excludeDeviceID == "" {
		s.hub.BroadcastAll(userID, evt)
	} else {
		s.hub.BroadcastExcept(userID, excludeDeviceID, evt)
	}
}

func (s *Server) handleConnectStream(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticate(w, r, info)
	if !ok {
		return
	}
	// Clear net/http WriteTimeout so long-lived SSE streams stay open.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil && errors.Is(err, http.ErrNotSupported) {
		s.logger.Warn("connect_stream_flush_unsupported", "device_id", deviceID)
	}

	sub, becameOnline := s.hub.Subscribe(info.userID, deviceID)
	defer func() {
		becameOffline := s.hub.Unsubscribe(sub)
		if becameOffline {
			s.broadcastDevicesUpdated(info.userID, deviceID)
		}
	}()

	writeEvent := func(evt connect.Event) bool {
		if _, err := w.Write(connect.FormatSSE(evt)); err != nil {
			return false
		}
		_ = rc.Flush()
		return true
	}

	// Send initial devices snapshot to this stream.
	if devs, err := s.buildConnectDevices(info.userID, deviceID); err == nil {
		if data, err := json.Marshal(map[string]any{"devices": devs}); err == nil {
			if !writeEvent(connect.Event{Type: "devices_updated", Data: data}) {
				return
			}
		}
	} else {
		s.logger.Warn("connect_stream_devices_error", "error", err)
	}

	// Flush pending unexpired commands immediately and mark delivered_at.
	nowStr := protocol.FormatTS(s.currentTime().UTC())
	if pending, err := s.store.ClaimPendingCommands(info.userID, deviceID, nowStr); err == nil {
		for _, p := range pending {
			var envelope struct {
				Type string `json:"type"`
			}
			evtType := "command"
			if json.Unmarshal([]byte(p.CommandJSON), &envelope) == nil && envelope.Type == "transfer" {
				evtType = "transfer"
			}
			if !writeEvent(connect.Event{Type: evtType, Data: []byte(p.CommandJSON)}) {
				return
			}
		}
	} else {
		s.logger.Warn("connect_stream_pending_error", "error", err)
	}

	_ = rc.Flush()

	if becameOnline {
		s.broadcastDevicesUpdated(info.userID, deviceID)
	}

	ticker := time.NewTicker(s.sseHeartbeat)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.Done():
			return
		case evt := <-sub.Ch:
			if !writeEvent(evt) {
				return
			}
		case <-ticker.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func (s *Server) handleConnectDevices(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticate(w, r, info)
	if !ok {
		return
	}
	devs, err := s.buildConnectDevices(info.userID, deviceID)
	if err != nil {
		s.logger.Error("connect_devices_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to list devices")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devs})
}

func (s *Server) handleConnectState(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticate(w, r, info)
	if !ok {
		return
	}
	body, ok := readConnectBody(w, r)
	if !ok {
		return
	}
	var st connect.PlaybackState
	if err := protocol.DecodeStrict(body, &st); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if st.PositionMS < 0 || st.PositionMS > 86_400_000 {
		writeError(w, http.StatusBadRequest, "invalid_request", "position_ms out of range")
		return
	}
	if st.DurationMS < 0 || st.DurationMS > 86_400_000 {
		writeError(w, http.StatusBadRequest, "invalid_request", "duration_ms out of range")
		return
	}
	if st.Volume != nil && (*st.Volume < 0 || *st.Volume > 1) {
		writeError(w, http.StatusBadRequest, "invalid_request", "volume must be between 0 and 1")
		return
	}
	if len(st.QueueTrackIDs) > connectMaxQueueTracks {
		writeError(w, http.StatusBadRequest, "invalid_request", "queue_track_ids too large")
		return
	}
	st.UpdatedAt = protocol.FormatTS(s.currentTime().UTC())
	isActive := s.hub.SetState(info.userID, deviceID, st)

	data, err := json.Marshal(map[string]any{
		"device_id": deviceID,
		"is_active": isActive,
		"state":     st,
	})
	if err == nil {
		s.hub.BroadcastExcept(info.userID, deviceID, connect.Event{Type: "state_updated", Data: data})
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "is_active": isActive})
}

type connectCommandReq struct {
	TargetDeviceID string          `json:"target_device_id"`
	Type           string          `json:"type"`
	Payload        json.RawMessage `json:"payload,omitempty"`
}

func (s *Server) dispatchToTarget(w http.ResponseWriter, ctx context.Context, info *reqInfo, targetDeviceID, evtType, cmdType string, envelope any) {
	now := s.currentTime().UTC()
	cmdIDHex, err := randomHex(12)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to generate cmd_id")
		return
	}
	cmdID := "cmd_" + cmdIDHex
	createdAt := protocol.FormatTS(now)
	expiresAt := protocol.FormatTS(now.Add(connectCommandTTL))

	m := envelope.(map[string]any)
	m["cmd_id"] = cmdID
	m["from_device_id"] = info.deviceID
	m["target_device_id"] = targetDeviceID
	m["created_at"] = createdAt
	m["expires_at"] = expiresAt

	cmdJSON, err := json.Marshal(m)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to encode command")
		return
	}

	if s.hub.SendToDevice(info.userID, targetDeviceID, connect.Event{Type: evtType, Data: cmdJSON}) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":        "delivered",
			"cmd_id":        cmdID,
			"woke_via_push": false,
		})
		return
	}

	if err := s.store.InsertPendingCommand(storePendingCommand(cmdID, info.userID, targetDeviceID, info.deviceID, string(cmdJSON), createdAt, expiresAt)); err != nil {
		s.logger.Error("connect_insert_pending_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to queue command")
		return
	}

	woke := false
	if ep, found, err := s.store.GetDevicePushEndpoint(targetDeviceID); err != nil {
		s.logger.Warn("connect_get_push_endpoint_error", "error", err)
	} else if found && ep != "" {
		woke = s.sendWakePush(ctx, ep, cmdID, info.deviceID, cmdType)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "queued_wake",
		"cmd_id":        cmdID,
		"woke_via_push": woke,
	})
}

func (s *Server) checkTargetDevice(w http.ResponseWriter, userID, targetDeviceID string) bool {
	targetDeviceID = strings.TrimSpace(targetDeviceID)
	if !protocol.ValidDeviceID(targetDeviceID) {
		writeError(w, http.StatusNotFound, "device_not_found", "target device not found")
		return false
	}
	dev, found, err := s.store.GetDeviceForUser(targetDeviceID, userID)
	if err != nil {
		s.logger.Error("connect_target_lookup_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to lookup target device")
		return false
	}
	if !found || dev.Revoked {
		writeError(w, http.StatusNotFound, "device_not_found", "target device not found")
		return false
	}
	return true
}

func (s *Server) handleConnectCommand(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if _, ok := s.authenticate(w, r, info); !ok {
		return
	}
	body, ok := readConnectBody(w, r)
	if !ok {
		return
	}
	var req connectCommandReq
	if err := protocol.DecodeStrict(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req.TargetDeviceID = strings.TrimSpace(req.TargetDeviceID)
	req.Type = strings.TrimSpace(req.Type)
	if !allowedCommandTypes[req.Type] {
		writeError(w, http.StatusBadRequest, "invalid_command", "unsupported command type")
		return
	}
	if !s.checkTargetDevice(w, info.userID, req.TargetDeviceID) {
		return
	}
	env := map[string]any{
		"type": req.Type,
	}
	if len(bytes.TrimSpace(req.Payload)) > 0 {
		env["payload"] = req.Payload
	}
	s.dispatchToTarget(w, r.Context(), info, req.TargetDeviceID, "command", req.Type, env)
}

type connectTransferReq struct {
	TargetDeviceID string   `json:"target_device_id"`
	TrackID        string   `json:"track_id"`
	PositionMS     int64    `json:"position_ms"`
	IsPlaying      bool     `json:"is_playing"`
	QueueTrackIDs  []string `json:"queue_track_ids,omitempty"`
	QueueIndex     int      `json:"queue_index"`
	Shuffle        bool     `json:"shuffle"`
	RepeatMode     string   `json:"repeat_mode,omitempty"`
}

func (s *Server) handleConnectTransfer(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if _, ok := s.authenticate(w, r, info); !ok {
		return
	}
	body, ok := readConnectBody(w, r)
	if !ok {
		return
	}
	var req connectTransferReq
	if err := protocol.DecodeStrict(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req.TargetDeviceID = strings.TrimSpace(req.TargetDeviceID)
	if !s.checkTargetDevice(w, info.userID, req.TargetDeviceID) {
		return
	}
	if req.PositionMS < 0 || req.PositionMS > 86_400_000 {
		writeError(w, http.StatusBadRequest, "invalid_request", "position_ms out of range")
		return
	}
	if len(req.QueueTrackIDs) > connectMaxQueueTracks {
		writeError(w, http.StatusBadRequest, "invalid_request", "queue_track_ids too large")
		return
	}
	if req.QueueIndex < 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "queue_index must be >= 0")
		return
	}
	s.hub.SetActiveDevice(info.userID, req.TargetDeviceID)
	env := map[string]any{
		"type":            "transfer",
		"track_id":        req.TrackID,
		"position_ms":     req.PositionMS,
		"is_playing":      req.IsPlaying,
		"queue_track_ids": req.QueueTrackIDs,
		"queue_index":     req.QueueIndex,
		"shuffle":         req.Shuffle,
		"repeat_mode":     req.RepeatMode,
	}
	s.dispatchToTarget(w, r.Context(), info, req.TargetDeviceID, "transfer", "transfer", env)
}

type connectClientEventReq struct {
	Type             string          `json:"type"`
	TrackID          string          `json:"track_id,omitempty"`
	Title            string          `json:"title,omitempty"`
	SkippedToTrackID string          `json:"skipped_to_track_id,omitempty"`
	Payload          json.RawMessage `json:"payload,omitempty"`
}

func (s *Server) handleConnectEvent(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticate(w, r, info)
	if !ok {
		return
	}
	body, ok := readConnectBody(w, r)
	if !ok {
		return
	}
	var req connectClientEventReq
	if err := protocol.DecodeStrict(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req.Type = strings.TrimSpace(req.Type)
	if req.Type == "" || len(req.Type) > connectMaxEventTypeLen {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid event type")
		return
	}
	for _, ch := range req.Type {
		if !(ch == '_' || ch == '-' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')) {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid event type characters")
			return
		}
	}
	out := map[string]any{
		"type":           req.Type,
		"from_device_id": deviceID,
		"ts":             protocol.FormatTS(s.currentTime().UTC()),
	}
	if req.TrackID != "" {
		out["track_id"] = req.TrackID
	}
	if req.Title != "" {
		out["title"] = req.Title
	}
	if req.SkippedToTrackID != "" {
		out["skipped_to_track_id"] = req.SkippedToTrackID
	}
	if len(bytes.TrimSpace(req.Payload)) > 0 {
		out["payload"] = req.Payload
	}
	data, err := json.Marshal(out)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to encode event")
		return
	}
	s.hub.BroadcastExcept(info.userID, deviceID, connect.Event{Type: req.Type, Data: data})
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleConnectPending(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticate(w, r, info)
	if !ok {
		return
	}
	nowStr := protocol.FormatTS(s.currentTime().UTC())
	cmds, err := s.store.ClaimPendingCommands(info.userID, deviceID, nowStr)
	if err != nil {
		s.logger.Error("connect_pending_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to claim pending commands")
		return
	}
	out := make([]json.RawMessage, 0, len(cmds))
	for _, c := range cmds {
		out = append(out, json.RawMessage(c.CommandJSON))
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": out})
}

type connectPushReq struct {
	Endpoint string `json:"endpoint"`
}

func (s *Server) handleConnectPushPut(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticate(w, r, info)
	if !ok {
		return
	}
	body, ok := readConnectBody(w, r)
	if !ok {
		return
	}
	var req connectPushReq
	if err := protocol.DecodeStrict(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req.Endpoint = strings.TrimSpace(req.Endpoint)
	if _, err := s.validatePushEndpoint(r.Context(), req.Endpoint); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_endpoint", err.Error())
		return
	}
	nowStr := protocol.FormatTS(s.currentTime().UTC())
	if err := s.store.UpsertDevicePushEndpoint(deviceID, req.Endpoint, nowStr); err != nil {
		s.logger.Error("connect_push_save_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to save push endpoint")
		return
	}
	s.broadcastDevicesUpdated(info.userID, deviceID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleConnectPushDelete(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticate(w, r, info)
	if !ok {
		return
	}
	if err := s.store.DeleteDevicePushEndpoint(deviceID); err != nil {
		s.logger.Error("connect_push_delete_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to delete push endpoint")
		return
	}
	s.broadcastDevicesUpdated(info.userID, deviceID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}
