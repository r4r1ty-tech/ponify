package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

type sseReader struct {
	resp *http.Response
	sc   *bufio.Scanner
	mu   sync.Mutex
}

type sseMessage struct {
	Event string
	Data  string
	Raw   string
}

func openSSE(t *testing.T, url, token string) (*sseReader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/v1/connect/stream", nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("SSE status=%d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("SSE content-type=%q", ct)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 256<<10)
	sr := &sseReader{resp: resp, sc: sc}
	t.Cleanup(func() {
		cancel()
		_ = resp.Body.Close()
	})
	return sr, cancel
}

func (r *sseReader) next(t *testing.T, timeout time.Duration) sseMessage {
	t.Helper()
	ch := make(chan sseMessage, 1)
	go func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		var msg sseMessage
		for r.sc.Scan() {
			line := r.sc.Text()
			if line == "" {
				if msg.Event != "" || msg.Data != "" || msg.Raw != "" {
					ch <- msg
					return
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				msg.Raw = line
				// Comments end on blank line in SSE, wait for empty line.
				continue
			}
			if strings.HasPrefix(line, "event: ") {
				msg.Event = strings.TrimPrefix(line, "event: ")
			} else if strings.HasPrefix(line, "data: ") {
				msg.Data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for SSE event after %s", timeout)
		return sseMessage{}
	}
}

func createUserBDevice(t *testing.T, e *testEnv) (deviceID, token string) {
	t.Helper()
	deviceID = "userb_phone"
	token = "test-token-userb-0123456789"
	// Create via Telegram auth helper directly on store.
	if err := e.st.CreateChallenge(store.AuthChallenge{
		ChallengeID:     "chl_userb_test",
		Kind:            store.ChallengeKindTelegram,
		PollTokenSHA256: protocol.HashToken("poll-b"),
		DeviceID:        deviceID,
		DeviceName:      "UserB Phone",
		Platform:        "android",
		CreatedAt:       "2026-12-29T12:00:00.000Z",
		ExpiresAt:       "2026-12-29T12:10:00.000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ApproveTelegramChallenge("chl_userb_test", "77777", "User B", "userb", "2026-12-29T12:00:05.000Z"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ConsumeChallenge("chl_userb_test", protocol.HashToken("poll-b"), protocol.HashToken(token), "2026-12-29T12:00:10.000Z"); err != nil {
		t.Fatal(err)
	}
	return deviceID, token
}

func TestConnectSSEStateCommandTransferAndTrackMissing(t *testing.T) {
	opts := DefaultOptions()
	opts.SSEHeartbeat = 40 * time.Millisecond
	e := newEnvWithConfigure(t, opts, nil)
	phoneToken := "test-token-phone-0123456789"

	// Queue a pending command for phone BEFORE phone connects SSE.
	resp, body := e.request(http.MethodPost, "/v1/connect/command", e.token, []byte(`{"target_device_id":"phone","type":"play_track","payload":{"track_id":"trk_1"}}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("command status=%d body=%s", resp.StatusCode, body)
	}
	var cmdResp struct {
		Status      string `json:"status"`
		CmdID       string `json:"cmd_id"`
		WokeViaPush bool   `json:"woke_via_push"`
	}
	if err := json.Unmarshal(body, &cmdResp); err != nil {
		t.Fatal(err)
	}
	if cmdResp.Status != "queued_wake" || cmdResp.CmdID == "" || cmdResp.WokeViaPush {
		t.Fatalf("unexpected offline command resp: %+v", cmdResp)
	}

	// Open SSE for phone: must receive devices_updated, then the queued command immediately.
	phoneSSE, cancelPhone := openSSE(t, e.srv.URL, phoneToken)
	defer cancelPhone()
	first := phoneSSE.next(t, 2*time.Second)
	if first.Event != "devices_updated" {
		t.Fatalf("first SSE event=%q, want devices_updated", first.Event)
	}
	second := phoneSSE.next(t, 2*time.Second)
	if second.Event != "command" || !strings.Contains(second.Data, cmdResp.CmdID) || !strings.Contains(second.Data, `"play_track"`) {
		t.Fatalf("second SSE event=%+v, want queued command %s", second, cmdResp.CmdID)
	}

	// REST pending must now be empty because SSE already claimed it.
	resp, body = e.request(http.MethodGet, "/v1/connect/pending", phoneToken, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"commands":[]`) {
		t.Fatalf("expected empty pending after SSE claim, got %d %s", resp.StatusCode, body)
	}

	// Heartbeat ping arrives without error.
	ping := phoneSSE.next(t, 2*time.Second)
	if ping.Raw != ": ping" {
		t.Fatalf("expected SSE heartbeat ': ping', got %+v", ping)
	}

	// Open SSE for laptop too.
	laptopSSE, cancelLaptop := openSSE(t, e.srv.URL, e.token)
	defer cancelLaptop()
	_ = laptopSSE.next(t, 2*time.Second) // devices_updated

	// Online command from laptop to phone -> status: delivered.
	resp, body = e.request(http.MethodPost, "/v1/connect/command", e.token, []byte(`{"target_device_id":"phone","type":"pause"}`))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"delivered"`) {
		t.Fatalf("expected delivered command, got %d %s", resp.StatusCode, body)
	}
	waitForEvent := func(sr *sseReader, want string) sseMessage {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			msg := sr.next(t, 2*time.Second)
			if msg.Event == want {
				return msg
			}
		}
		t.Fatalf("did not receive event %q", want)
		return sseMessage{}
	}
	cmdEvt := waitForEvent(phoneSSE, "command")
	if !strings.Contains(cmdEvt.Data, `"pause"`) {
		t.Fatalf("unexpected pause event: %s", cmdEvt.Data)
	}

	// Phone publishes playback state -> laptop receives state_updated.
	resp, body = e.request(http.MethodPost, "/v1/connect/state", phoneToken, []byte(`{"track_id":"trk_99","title":"Song","position_ms":15000,"is_playing":true,"volume":0.5}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("state status=%d body=%s", resp.StatusCode, body)
	}
	stEvt := waitForEvent(laptopSSE, "state_updated")
	if !strings.Contains(stEvt.Data, `"trk_99"`) {
		t.Fatalf("unexpected state_updated: %s", stEvt.Data)
	}

	// Transfer playback from laptop to phone.
	resp, body = e.request(http.MethodPost, "/v1/connect/transfer", e.token, []byte(`{"target_device_id":"phone","track_id":"trk_42","position_ms":5000,"is_playing":true,"queue_track_ids":["trk_42","trk_43"],"queue_index":0,"shuffle":true,"repeat_mode":"all"}`))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"delivered"`) {
		t.Fatalf("transfer status=%d body=%s", resp.StatusCode, body)
	}
	trEvt := waitForEvent(phoneSSE, "transfer")
	if !strings.Contains(trEvt.Data, `"trk_42"`) || !strings.Contains(trEvt.Data, `"repeat_mode":"all"`) {
		t.Fatalf("unexpected transfer event: %s", trEvt.Data)
	}

	// Phone sends track_missing event -> laptop receives it over SSE.
	resp, body = e.request(http.MethodPost, "/v1/connect/event", phoneToken, []byte(`{"type":"track_missing","track_id":"trk_missing","title":"Ghost","skipped_to_track_id":"trk_43"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("event status=%d body=%s", resp.StatusCode, body)
	}
	tmEvt := waitForEvent(laptopSSE, "track_missing")
	if !strings.Contains(tmEvt.Data, `"trk_missing"`) || !strings.Contains(tmEvt.Data, `"trk_43"`) {
		t.Fatalf("unexpected track_missing event: %s", tmEvt.Data)
	}

	// Verify devices list reports online status and playback state.
	resp, body = e.request(http.MethodGet, "/v1/connect/devices", e.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("devices status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"status":"online"`) || !strings.Contains(string(body), `"trk_99"`) {
		t.Fatalf("unexpected devices response: %s", body)
	}
}

func TestConnectOfflineWakePushRewriteAndNoSecrets(t *testing.T) {
	var mu sync.Mutex
	var gotPath, gotPriority, gotAuth, gotCT, gotBody string
	ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		mu.Lock()
		gotPath = r.URL.Path
		gotPriority = r.Header.Get("X-Priority")
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		gotBody = buf.String()
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer ntfy.Close()

	opts := DefaultOptions()
	opts.NtfyPublicURL = "https://ntfy.r4r1ty.fun"
	opts.NtfyInternalURL = ntfy.URL
	opts.NtfyToken = "internal-ntfy-secret-token"
	opts.PushLookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}
	e := newEnvWithConfigure(t, opts, nil)
	phoneToken := "test-token-phone-0123456789"

	// Register UnifiedPush endpoint on phone.
	resp, body := e.request(http.MethodPut, "/v1/connect/push", phoneToken, []byte(`{"endpoint":"https://ntfy.r4r1ty.fun/upPhone123"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put push status=%d body=%s", resp.StatusCode, body)
	}

	// Phone has no SSE -> status should be sleeping.
	resp, body = e.request(http.MethodGet, "/v1/connect/devices", e.token, nil)
	if !strings.Contains(string(body), `"status":"sleeping"`) {
		t.Fatalf("expected phone sleeping, got %s", body)
	}

	// Laptop sends command to offline phone -> queued_wake + push via rewritten internal ntfy URL.
	resp, body = e.request(http.MethodPost, "/v1/connect/command", e.token, []byte(`{"target_device_id":"phone","type":"play"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("command status=%d body=%s", resp.StatusCode, body)
	}
	var cmdResp struct {
		Status      string `json:"status"`
		CmdID       string `json:"cmd_id"`
		WokeViaPush bool   `json:"woke_via_push"`
	}
	_ = json.Unmarshal(body, &cmdResp)
	if cmdResp.Status != "queued_wake" || !cmdResp.WokeViaPush {
		t.Fatalf("expected queued_wake with woke_via_push=true, got %+v", cmdResp)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/upPhone123" {
		t.Fatalf("ntfy path=%q, want /upPhone123", gotPath)
	}
	if gotPriority != "5" || !strings.HasPrefix(gotCT, "application/json") {
		t.Fatalf("bad push headers: priority=%q ct=%q", gotPriority, gotCT)
	}
	if gotAuth != "Bearer internal-ntfy-secret-token" {
		t.Fatalf("expected ntfy bearer auth on internal rewrite, got %q", gotAuth)
	}
	if !strings.Contains(gotBody, `"type":"ponify_connect_wake"`) || !strings.Contains(gotBody, cmdResp.CmdID) || !strings.Contains(gotBody, `"from_device_id":"laptop"`) || !strings.Contains(gotBody, `"command_type":"play"`) {
		t.Fatalf("unexpected wake push body: %s", gotBody)
	}
	// Ensure NO device bearer tokens or ntfy token leak in push body!
	for _, secret := range []string{e.token, phoneToken, "internal-ntfy-secret-token", "Bearer"} {
		if strings.Contains(gotBody, secret) {
			t.Fatalf("secret %q leaked into wake push body: %s", secret, gotBody)
		}
	}

	// Delete push endpoint -> device becomes offline again.
	resp, _ = e.request(http.MethodDelete, "/v1/connect/push", phoneToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete push status=%d", resp.StatusCode)
	}
	resp, body = e.request(http.MethodGet, "/v1/connect/devices", e.token, nil)
	if strings.Contains(string(body), `"status":"sleeping"`) {
		t.Fatalf("expected phone offline after deleting push, got %s", body)
	}
}

func TestConnectSSRFBlocked(t *testing.T) {
	opts := DefaultOptions()
	opts.NtfyPublicURL = "https://ntfy.r4r1ty.fun"
	opts.NtfyInternalURL = "http://ntfy:80"
	opts.NtfyToken = "secret-ntfy-tok"
	opts.PushLookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		if host == "evil-internal.example" {
			return []net.IP{net.ParseIP("10.0.0.15")}, nil
		}
		if host == "evil-meta.example" {
			return []net.IP{net.ParseIP("169.254.169.254")}, nil
		}
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}
	e := newEnvWithConfigure(t, opts, nil)

	badEndpoints := []string{
		"http://ntfy.example/up123",
		"https://127.0.0.1/up123",
		"https://[::1]/up123",
		"https://10.0.0.1/up123",
		"https://192.168.1.10/up123",
		"https://172.16.5.4/up123",
		"https://169.254.169.254/latest/meta-data",
		"https://100.64.0.1/up123",
		"https://0.0.0.1/up123",
		"https://255.255.255.255/up123",
		"https://evil-internal.example/up123",
		"https://evil-meta.example/up123",
		"https://user:pass@ntfy.example/up123",
		// Internal ntfy path traversal / non-up* topic rejections.
		"https://ntfy.r4r1ty.fun",
		"https://ntfy.r4r1ty.fun/admin",
		"https://ntfy.r4r1ty.fun/up",
		"https://ntfy.r4r1ty.fun/up1/../admin",
		"https://ntfy.r4r1ty.fun/up1/sub",
		"https://ntfy.r4r1ty.fun/up1%2fadmin",
		"https://ntfy.r4r1ty.fun/up1%5cadmin",
		"https://ntfy.r4r1ty.fun/up1?poll=1",
		"https://ntfy.r4r1ty.fun/up1#frag",
	}
	for _, ep := range badEndpoints {
		b, _ := json.Marshal(map[string]string{"endpoint": ep})
		resp, body := e.request(http.MethodPut, "/v1/connect/push", e.token, b)
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, body) != "invalid_endpoint" {
			t.Errorf("endpoint %q: expected 400 invalid_endpoint, got %d %s", ep, resp.StatusCode, body)
		}
		if strings.HasPrefix(ep, opts.NtfyPublicURL) {
			if _, isInt, blocked := e.api.rewriteInternalNtfyURL(ep); isInt || !blocked {
				t.Errorf("rewriteInternalNtfyURL(%q): want isInternal=false blocked=true, got isInternal=%v blocked=%v", ep, isInt, blocked)
			}
		}
	}

	if got, isInt, blocked := e.api.rewriteInternalNtfyURL("https://ntfy.r4r1ty.fun/upValid_1-2"); blocked || !isInt || got != "http://ntfy:80/upValid_1-2" {
		t.Fatalf("valid internal ntfy rewrite failed: got=%q isInt=%v blocked=%v", got, isInt, blocked)
	}

	// Custom PushIPAllowed hook allows test override.
	_ = netip.Addr{}
}

func TestConnectUserIsolation(t *testing.T) {
	opts := DefaultOptions()
	opts.SSEHeartbeat = 200 * time.Millisecond
	e := newEnvWithConfigure(t, opts, nil)
	_, userBToken := createUserBDevice(t, e)

	// User B tries to command User A's laptop -> 404.
	resp, body := e.request(http.MethodPost, "/v1/connect/command", userBToken, []byte(`{"target_device_id":"laptop","type":"play"}`))
	if resp.StatusCode != http.StatusNotFound || errorCode(t, body) != "device_not_found" {
		t.Fatalf("expected 404 on cross-user command, got %d %s", resp.StatusCode, body)
	}
	// User B tries to transfer to User A's laptop -> 404.
	resp, body = e.request(http.MethodPost, "/v1/connect/transfer", userBToken, []byte(`{"target_device_id":"laptop","track_id":"trk_1","position_ms":0,"is_playing":true}`))
	if resp.StatusCode != http.StatusNotFound || errorCode(t, body) != "device_not_found" {
		t.Fatalf("expected 404 on cross-user transfer, got %d %s", resp.StatusCode, body)
	}
	// User B's devices list must not contain laptop/phone.
	resp, body = e.request(http.MethodGet, "/v1/connect/devices", userBToken, nil)
	if strings.Contains(string(body), `"laptop"`) || strings.Contains(string(body), `"phone"`) {
		t.Fatalf("cross-user device leak: %s", body)
	}
}

func TestConnectSSERateLimitDoesNotBurnBucketOnHeartbeat(t *testing.T) {
	opts := DefaultOptions()
	opts.DevicePerMin = 60
	opts.DeviceBurst = 1
	opts.SSEHeartbeat = 20 * time.Millisecond
	e := newEnvWithConfigure(t, opts, nil)

	sr, cancel := openSSE(t, e.srv.URL, e.token)
	defer cancel()
	_ = sr.next(t, 2*time.Second) // devices_updated
	// Receive several heartbeats; none should fail or close the stream.
	for i := 0; i < 4; i++ {
		msg := sr.next(t, 2*time.Second)
		if msg.Raw != ": ping" {
			t.Fatalf("expected ping %d, got %+v", i, msg)
		}
	}
}

func TestStatsBatchSummaryDeleteAndValidation(t *testing.T) {
	e := newEnv(t)
	_, userBToken := createUserBDevice(t, e)

	// Invalid payloads.
	bad := []string{
		`{"events":[]}`,
		`{"events":[{"event_id":"e1","track_id":"trk_1","started_at":"not-a-date","listened_ms":1000}]}`,
		`{"events":[{"event_id":"e1","track_id":"trk_1","started_at":"2026-12-29T10:00:00Z","listened_ms":-1}]}`,
		`{"events":[{"event_id":"e1","track_id":"trk_1","started_at":"2026-12-29T10:00:00Z","listened_ms":86400001}]}`,
		`{"events":[{"event_id":"e\u00001","track_id":"trk_1","started_at":"2026-12-29T10:00:00Z","listened_ms":1000}]}`,
		`{"events":[{"event_id":"e1","track_id":"trk\n1","started_at":"2026-12-29T10:00:00Z","listened_ms":1000}]}`,
		`{"events":[{"event_id":"e1","track_id":"trk_1","title":"bad\u0007title","started_at":"2026-12-29T10:00:00Z","listened_ms":1000}]}`,
		`{"events":[{"event_id":"e1","track_id":"trk_1","album":"bad\u0000album","started_at":"2026-12-29T10:00:00Z","listened_ms":1000}]}`,
		`{"events":[{"event_id":"e1","track_id":"trk_1","source_context":"bad\tctx","started_at":"2026-12-29T10:00:00Z","listened_ms":1000}]}`,
	}
	for _, b := range bad {
		resp, body := e.request(http.MethodPost, "/v1/stats/events", e.token, []byte(b))
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("bad stats payload %s: got %d %s", b, resp.StatusCode, body)
		}
	}

	// Oversize (>512 KiB) -> 413.
	big := `{"events":[{"event_id":"big","track_id":"trk_1","started_at":"2026-12-29T10:00:00Z","listened_ms":1000,"title":"` + strings.Repeat("a", 513<<10) + `"}]}`
	resp, _ := e.request(http.MethodPost, "/v1/stats/events", e.token, []byte(big))
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversize stats batch, got %d", resp.StatusCode)
	}

	// Valid batch + idempotency.
	batch := []byte(`{"events":[
		{"event_id":"e1","track_id":"trk_1","title":"One","artists":["Artist A"],"album":"Alb 1","genres":["rock"],"started_at":"2026-12-29T10:00:00Z","listened_ms":120000,"duration_ms":180000,"completed":true},
		{"event_id":"e2","track_id":"trk_2","title":"Two","artists":["Artist B"],"album":"Alb 2","genres":["jazz"],"started_at":"2026-12-01T10:00:00Z","listened_ms":60000,"duration_ms":180000}
	]}`)
	resp, body := e.request(http.MethodPost, "/v1/stats/events", e.token, batch)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"accepted":2`) || !strings.Contains(string(body), `"duplicates":0`) {
		t.Fatalf("first stats post=%d %s", resp.StatusCode, body)
	}
	resp, body = e.request(http.MethodPost, "/v1/stats/events", e.token, batch)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"accepted":0`) || !strings.Contains(string(body), `"duplicates":2`) {
		t.Fatalf("duplicate stats post=%d %s", resp.StatusCode, body)
	}

	// 7d summary includes only e1 (2026-12-29 vs fixed now 2026-12-29T12:00:30Z).
	resp, body = e.request(http.MethodGet, "/v1/stats/summary?period=7d", e.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("summary 7d=%d %s", resp.StatusCode, body)
	}
	var sum7 struct {
		TotalPlays      int64 `json:"total_plays"`
		TotalListenedMS int64 `json:"total_listened_ms"`
	}
	_ = json.Unmarshal(body, &sum7)
	if sum7.TotalPlays != 1 || sum7.TotalListenedMS != 120000 {
		t.Fatalf("unexpected 7d summary: %+v", sum7)
	}

	// 30d summary includes both e1 and e2.
	resp, body = e.request(http.MethodGet, "/v1/stats/summary?period=30d", e.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("summary 30d=%d %s", resp.StatusCode, body)
	}
	var sum30 struct {
		TotalPlays      int64 `json:"total_plays"`
		TotalListenedMS int64 `json:"total_listened_ms"`
	}
	_ = json.Unmarshal(body, &sum30)
	if sum30.TotalPlays != 2 || sum30.TotalListenedMS != 180000 {
		t.Fatalf("unexpected 30d summary: %+v", sum30)
	}

	// Invalid period -> 400.
	resp, _ = e.request(http.MethodGet, "/v1/stats/summary?period=99d", e.token, nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad period, got %d", resp.StatusCode)
	}

	// User B can submit the exact same event_id without conflicting with User A.
	resp, body = e.request(http.MethodPost, "/v1/stats/events", userBToken, []byte(`{"events":[
		{"event_id":"e1","track_id":"trk_b","title":"B One","started_at":"2026-12-29T10:00:00Z","listened_ms":30000}
	]}`))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"accepted":1`) || !strings.Contains(string(body), `"duplicates":0`) {
		t.Fatalf("user B same event_id post=%d %s", resp.StatusCode, body)
	}

	// Isolation: User B sees only own event, deletes only own event.
	resp, body = e.request(http.MethodGet, "/v1/stats/summary?period=all", userBToken, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"total_plays":1`) || !strings.Contains(string(body), `"total_listened_ms":30000`) {
		t.Fatalf("user B saw wrong stats: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request(http.MethodDelete, "/v1/stats/events", userBToken, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"deleted":1`) {
		t.Fatalf("user B delete=%d %s", resp.StatusCode, body)
	}

	// User A still has both events and deletes only own stats.
	resp, body = e.request(http.MethodDelete, "/v1/stats/events", e.token, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"deleted":2`) {
		t.Fatalf("user A delete=%d %s", resp.StatusCode, body)
	}
}
