package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

type tgMockCall struct {
	Method string
	Body   map[string]any
}

type tgMockServer struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []tgMockCall
}

func newTgMockServer(t *testing.T) *tgMockServer {
	t.Helper()
	m := &tgMockServer{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]
		m.mu.Lock()
		m.calls = append(m.calls, tgMockCall{Method: method, Body: body})
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *tgMockServer) Calls() []tgMockCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]tgMockCall, len(m.calls))
	copy(out, m.calls)
	return out
}

func newTelegramEnv(t *testing.T, allowedIDs []int64) (*testEnv, *tgMockServer) {
	t.Helper()
	mock := newTgMockServer(t)
	opts := DefaultOptions()
	opts.AuthSecret = "super-auth-secret"
	opts.TgBotToken = "123456:TEST-BOT-TOKEN"
	opts.TgBotUsername = "ponify_test_bot"
	opts.TgWebhookSecret = "webhook-secret-xyz"
	opts.AllowedTgIDs = allowedIDs
	opts.TgAPIBaseURL = mock.srv.URL
	return newEnvWithConfigure(t, opts, nil), mock
}

func (e *testEnv) postWebhook(secret string, payload any) (*http.Response, []byte) {
	e.t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		e.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+"/v1/auth/telegram/webhook", strings.NewReader(string(b)))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out []byte
	out, err = readAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp, out
}

func readAll(r interface{ Read([]byte) (int, error) }) ([]byte, error) {
	var buf []byte
	tmp := make([]byte, 1024)
	for {
		n, err := r.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			if err.Error() == "EOF" {
				return buf, nil
			}
			return buf, err
		}
	}
}

func TestHealthzAuthFeatures(t *testing.T) {
	e, _ := newTelegramEnv(t, nil)
	resp, body := e.request(http.MethodGet, "/healthz", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	var h struct {
		Features []string `json:"features"`
	}
	if err := json.Unmarshal(body, &h); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(h.Features, "auth_telegram") || !slices.Contains(h.Features, "auth_pair") {
		t.Fatalf("expected auth_telegram and auth_pair in features: %v", h.Features)
	}

	// Without telegram configured: 503 on telegram/start and no auth_telegram feature.
	plain := newEnv(t)
	resp, _ = plain.request(http.MethodPost, "/v1/auth/telegram/start", "", []byte(`{}`))
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when telegram disabled, got %d", resp.StatusCode)
	}
}

func TestTelegramAuthFlowAndAllowlist(t *testing.T) {
	e, mock := newTelegramEnv(t, []int64{1001})

	// 1. Start telegram login challenge.
	resp, body := e.request(http.MethodPost, "/v1/auth/telegram/start", "", []byte(`{"device_name":"Pixel 9","platform":"android"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("telegram/start status=%d body=%s", resp.StatusCode, body)
	}
	var startResp struct {
		ChallengeID string `json:"challenge_id"`
		PollToken   string `json:"poll_token"`
		BotUsername string `json:"bot_username"`
		DeepLink    string `json:"deep_link"`
		ExpiresAt   string `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &startResp); err != nil {
		t.Fatal(err)
	}
	if startResp.ChallengeID == "" || startResp.PollToken == "" || startResp.BotUsername != "ponify_test_bot" {
		t.Fatalf("unexpected start response: %+v", startResp)
	}
	if !strings.Contains(startResp.DeepLink, "start=login_"+startResp.ChallengeID) {
		t.Fatalf("unexpected deep_link: %s", startResp.DeepLink)
	}

	// 2. Poll while pending.
	pollBody, _ := json.Marshal(map[string]string{
		"challenge_id": startResp.ChallengeID,
		"poll_token":   startResp.PollToken,
	})
	resp, body = e.request(http.MethodPost, "/v1/auth/poll", "", pollBody)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"pending"`) {
		t.Fatalf("expected pending poll, got %d %s", resp.StatusCode, body)
	}

	// 3. Webhook secret verification.
	resp, _ = e.postWebhook("wrong-secret", map[string]any{"update_id": 1})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong webhook secret, got %d", resp.StatusCode)
	}
	resp, _ = e.postWebhook("", map[string]any{"update_id": 1})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing webhook secret, got %d", resp.StatusCode)
	}

	// 4. Disallowed Telegram user cannot start or approve, and receives NO reply from the bot.
	resp, body = e.postWebhook("webhook-secret-xyz", map[string]any{
		"update_id": 2,
		"message": map[string]any{
			"message_id": 10,
			"from":       map[string]any{"id": 9999, "first_name": "Evil"},
			"chat":       map[string]any{"id": 9999, "type": "private"},
			"text":       "/start login_" + startResp.ChallengeID,
		},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("webhook status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = e.postWebhook("webhook-secret-xyz", map[string]any{
		"update_id": 3,
		"callback_query": map[string]any{
			"id":   "cb-unauth",
			"from": map[string]any{"id": 9999, "first_name": "Evil"},
			"data": "approve:" + startResp.ChallengeID,
		},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("webhook status=%d body=%s", resp.StatusCode, body)
	}
	if calls := mock.Calls(); len(calls) != 0 {
		t.Fatalf("expected 0 Telegram API calls for disallowed user, got %+v", calls)
	}

	// 4b. Messages from group/supergroup chats are silently ignored even for allowed users.
	for _, chatType := range []string{"group", "supergroup"} {
		resp, body = e.postWebhook("webhook-secret-xyz", map[string]any{
			"update_id": 30,
			"message": map[string]any{
				"message_id": 10,
				"from":       map[string]any{"id": 1001, "first_name": "Alex"},
				"chat":       map[string]any{"id": -100123456, "type": chatType},
				"text":       "/start login_" + startResp.ChallengeID,
			},
		})
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
			t.Fatalf("group webhook (%s) status=%d body=%s", chatType, resp.StatusCode, body)
		}
	}
	if calls := mock.Calls(); len(calls) != 0 {
		t.Fatalf("expected 0 Telegram API calls for group/supergroup messages, got %+v", calls)
	}

	// Still pending.
	resp, body = e.request(http.MethodPost, "/v1/auth/poll", "", pollBody)
	if !strings.Contains(string(body), `"pending"`) {
		t.Fatalf("expected still pending after disallowed user, got %s", body)
	}

	// 5. Allowed Telegram user sends /start login_<id>.
	resp, _ = e.postWebhook("webhook-secret-xyz", map[string]any{
		"update_id": 4,
		"message": map[string]any{
			"message_id": 11,
			"from":       map[string]any{"id": 1001, "first_name": "Alex", "username": "alex"},
			"chat":       map[string]any{"id": 1001},
			"text":       "/start login_" + startResp.ChallengeID,
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("webhook status=%d", resp.StatusCode)
	}
	calls := mock.Calls()
	lastCall := calls[len(calls)-1]
	if lastCall.Method != "sendMessage" {
		t.Fatalf("expected sendMessage, got %s", lastCall.Method)
	}
	if !strings.Contains(lastCall.Body["text"].(string), "Pixel 9") {
		t.Fatalf("expected device name in telegram prompt, got %v", lastCall.Body["text"])
	}

	// 6. Allowed Telegram user clicks "Подтвердить вход".
	resp, _ = e.postWebhook("webhook-secret-xyz", map[string]any{
		"update_id": 5,
		"callback_query": map[string]any{
			"id":   "cb-ok",
			"from": map[string]any{"id": 1001, "first_name": "Alex", "username": "alex"},
			"message": map[string]any{
				"message_id": 42,
				"chat":       map[string]any{"id": 1001},
			},
			"data": "approve:" + startResp.ChallengeID,
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("webhook status=%d", resp.StatusCode)
	}

	// 7. Wrong poll_token must fail with 401 and must NOT consume challenge.
	wrongPoll, _ := json.Marshal(map[string]string{
		"challenge_id": startResp.ChallengeID,
		"poll_token":   "wrong-poll-token",
	})
	resp, body = e.request(http.MethodPost, "/v1/auth/poll", "", wrongPoll)
	if resp.StatusCode != http.StatusUnauthorized || errorCode(t, body) != "invalid_poll_token" {
		t.Fatalf("expected 401 invalid_poll_token, got %d %s", resp.StatusCode, body)
	}

	// 8. Valid poll_token consumes challenge and issues device_token once.
	resp, body = e.request(http.MethodPost, "/v1/auth/poll", "", pollBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll status=%d body=%s", resp.StatusCode, body)
	}
	var pollResp struct {
		Status      string `json:"status"`
		DeviceToken string `json:"device_token"`
		DeviceID    string `json:"device_id"`
		UserID      string `json:"user_id"`
	}
	if err := json.Unmarshal(body, &pollResp); err != nil {
		t.Fatal(err)
	}
	if pollResp.Status != "approved" || pollResp.DeviceToken == "" || pollResp.DeviceID == "" || pollResp.UserID == "" {
		t.Fatalf("unexpected poll response: %+v", pollResp)
	}

	// 9. Second poll must fail with 409 challenge_consumed.
	resp, body = e.request(http.MethodPost, "/v1/auth/poll", "", pollBody)
	if resp.StatusCode != http.StatusConflict || errorCode(t, body) != "challenge_consumed" {
		t.Fatalf("expected 409 challenge_consumed on replay, got %d %s", resp.StatusCode, body)
	}

	// 10. Issued token works on authenticated endpoints.
	resp, _ = e.request(http.MethodGet, "/v1/ops", pollResp.DeviceToken, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with issued token, got %d", resp.StatusCode)
	}

	// 11. Secrets must never appear in logs.
	logs := e.logBuf.String()
	for _, secret := range []string{startResp.PollToken, pollResp.DeviceToken, "123456:TEST-BOT-TOKEN", "webhook-secret-xyz", "super-auth-secret"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("secret leaked in logs: %q", secret)
		}
	}
}

func TestTelegramAuthDeny(t *testing.T) {
	e, _ := newTelegramEnv(t, nil)
	resp, body := e.request(http.MethodPost, "/v1/auth/telegram/start", "", []byte(`{"device_name":"Linux","platform":"linux"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	var startResp struct {
		ChallengeID string `json:"challenge_id"`
		PollToken   string `json:"poll_token"`
	}
	_ = json.Unmarshal(body, &startResp)

	resp, _ = e.postWebhook("webhook-secret-xyz", map[string]any{
		"update_id": 1,
		"callback_query": map[string]any{
			"id":   "cb-deny",
			"from": map[string]any{"id": 555, "first_name": "Bob"},
			"data": "deny:" + startResp.ChallengeID,
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	pollBody, _ := json.Marshal(map[string]string{
		"challenge_id": startResp.ChallengeID,
		"poll_token":   startResp.PollToken,
	})
	resp, body = e.request(http.MethodPost, "/v1/auth/poll", "", pollBody)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"denied"`) || strings.Contains(string(body), "device_token") {
		t.Fatalf("expected denied without token, got %d %s", resp.StatusCode, body)
	}
}

func TestQRPairingFlow(t *testing.T) {
	e := newEnv(t)
	resp, body := e.request(http.MethodPost, "/v1/auth/pair/start", "", []byte(`{"device_name":"Deck","platform":"linux"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pair/start status=%d body=%s", resp.StatusCode, body)
	}
	var startResp struct {
		ChallengeID string `json:"challenge_id"`
		PollToken   string `json:"poll_token"`
		PairCode    string `json:"pair_code"`
		QRURI       string `json:"qr_uri"`
	}
	if err := json.Unmarshal(body, &startResp); err != nil {
		t.Fatal(err)
	}
	if startResp.ChallengeID == "" || startResp.PollToken == "" || startResp.PairCode == "" || !strings.HasPrefix(startResp.QRURI, "ponify://pair?") {
		t.Fatalf("unexpected pair/start: %+v", startResp)
	}

	// Unauthenticated approve -> 401.
	approveBody, _ := json.Marshal(map[string]string{
		"challenge_id": startResp.ChallengeID,
		"pair_code":    startResp.PairCode,
	})
	resp, _ = e.request(http.MethodPost, "/v1/auth/pair/approve", "", approveBody)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	// Empty pair_code -> 400 invalid_request (must not bypass verification).
	emptyApprove, _ := json.Marshal(map[string]string{
		"challenge_id": startResp.ChallengeID,
		"pair_code":    "",
	})
	resp, body = e.request(http.MethodPost, "/v1/auth/pair/approve", e.token, emptyApprove)
	if resp.StatusCode != http.StatusBadRequest || errorCode(t, body) != "invalid_request" {
		t.Fatalf("expected 400 invalid_request for empty pair_code, got %d %s", resp.StatusCode, body)
	}
	// Store-level guard: ApprovePairChallenge with empty pairCodeHash must fail.
	if err := e.st.ApprovePairChallenge(startResp.ChallengeID, "", "usr_default", "2026-12-29T12:01:00.000Z"); err != store.ErrInvalidPairCode {
		t.Fatalf("expected ErrInvalidPairCode in store for empty pairCodeHash, got %v", err)
	}

	// Wrong pair_code -> 403.
	badApprove, _ := json.Marshal(map[string]string{
		"challenge_id": startResp.ChallengeID,
		"pair_code":    "WRONGCODE",
	})
	resp, _ = e.request(http.MethodPost, "/v1/auth/pair/approve", e.token, badApprove)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong pair_code, got %d", resp.StatusCode)
	}

	// Valid approve -> 200.
	resp, body = e.request(http.MethodPost, "/v1/auth/pair/approve", e.token, approveBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pair/approve status=%d body=%s", resp.StatusCode, body)
	}

	// Poll -> receives token bound to usr_default.
	pollBody, _ := json.Marshal(map[string]string{
		"challenge_id": startResp.ChallengeID,
		"poll_token":   startResp.PollToken,
	})
	resp, body = e.request(http.MethodPost, "/v1/auth/poll", "", pollBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("poll status=%d body=%s", resp.StatusCode, body)
	}
	var pollResp struct {
		Status      string `json:"status"`
		DeviceToken string `json:"device_token"`
		UserID      string `json:"user_id"`
	}
	_ = json.Unmarshal(body, &pollResp)
	if pollResp.Status != "approved" || pollResp.DeviceToken == "" || pollResp.UserID != "usr_default" {
		t.Fatalf("unexpected pair poll response: %+v", pollResp)
	}
}

func TestQRPairingWithAuthSecretHMAC(t *testing.T) {
	opts := DefaultOptions()
	opts.AuthSecret = "hmac-secret-key-for-pairing"
	e := newEnvWithConfigure(t, opts, nil)

	resp, body := e.request(http.MethodPost, "/v1/auth/pair/start", "", []byte(`{"device_name":"Mac","platform":"linux"}`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pair/start status=%d body=%s", resp.StatusCode, body)
	}
	var startResp struct {
		ChallengeID string `json:"challenge_id"`
		PollToken   string `json:"poll_token"`
		PairCode    string `json:"pair_code"`
	}
	_ = json.Unmarshal(body, &startResp)

	ch, found, err := e.st.GetChallenge(startResp.ChallengeID)
	if err != nil || !found {
		t.Fatalf("challenge not found: err=%v", err)
	}
	// Stored hash must be HMAC-SHA256, not plain SHA-256.
	if ch.PairCodeSHA256 == "" || ch.PairCodeSHA256 == e.api.hashPairCode("other_chl", startResp.PairCode) {
		t.Fatal("pair_code hash must be bound to challenge_id via HMAC")
	}

	approveBody, _ := json.Marshal(map[string]string{
		"challenge_id": startResp.ChallengeID,
		"pair_code":    startResp.PairCode,
	})
	resp, _ = e.request(http.MethodPost, "/v1/auth/pair/approve", e.token, approveBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pair/approve with HMAC failed: %d", resp.StatusCode)
	}
}

func TestAuthDevicesAndIDOR(t *testing.T) {
	e, _ := newTelegramEnv(t, nil)

	// Create User B via Telegram auth.
	_, body := e.request(http.MethodPost, "/v1/auth/telegram/start", "", []byte(`{"device_id":"userb_phone","device_name":"User B Phone","platform":"android"}`))
	var stResp struct {
		ChallengeID string `json:"challenge_id"`
		PollToken   string `json:"poll_token"`
	}
	_ = json.Unmarshal(body, &stResp)
	_, _ = e.postWebhook("webhook-secret-xyz", map[string]any{
		"update_id": 1,
		"callback_query": map[string]any{
			"id":   "cb-b",
			"from": map[string]any{"id": 2002, "first_name": "UserB"},
			"data": "approve:" + stResp.ChallengeID,
		},
	})
	pollBody, _ := json.Marshal(map[string]string{"challenge_id": stResp.ChallengeID, "poll_token": stResp.PollToken})
	_, body = e.request(http.MethodPost, "/v1/auth/poll", "", pollBody)
	var userB struct {
		DeviceToken string `json:"device_token"`
		DeviceID    string `json:"device_id"`
		UserID      string `json:"user_id"`
	}
	_ = json.Unmarshal(body, &userB)

	// User A (usr_default) lists devices: sees laptop & phone, NOT userb_phone.
	resp, body := e.request(http.MethodGet, "/v1/auth/devices", e.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list devices status=%d body=%s", resp.StatusCode, body)
	}
	var listA struct {
		Devices []struct {
			DeviceID string `json:"device_id"`
			Current  bool   `json:"current"`
		} `json:"devices"`
	}
	_ = json.Unmarshal(body, &listA)
	if len(listA.Devices) != 2 {
		t.Fatalf("expected 2 devices for usr_default, got %+v", listA.Devices)
	}
	for _, d := range listA.Devices {
		if d.DeviceID == "userb_phone" {
			t.Fatal("usr_default must not see user B device")
		}
		if d.DeviceID == "laptop" && !d.Current {
			t.Fatal("laptop should be marked current=true")
		}
	}

	// IDOR check: User B tries to revoke User A's "laptop" -> 404 device_not_found.
	resp, body = e.request(http.MethodPost, "/v1/auth/devices/laptop/revoke", userB.DeviceToken, nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, body) != "device_not_found" {
		t.Fatalf("expected 404 device_not_found on IDOR revoke, got %d %s", resp.StatusCode, body)
	}
	// Verify User A's laptop token still works!
	resp, _ = e.request(http.MethodGet, "/v1/ops", e.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("laptop token should not be revoked by User B, got %d", resp.StatusCode)
	}

	// User A revokes User A's "phone" -> 200, and phone's token is revoked.
	resp, _ = e.request(http.MethodPost, "/v1/auth/devices/phone/revoke", e.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 revoking own device, got %d", resp.StatusCode)
	}
	resp, body = e.request(http.MethodGet, "/v1/ops", "test-token-phone-0123456789", nil)
	if resp.StatusCode != http.StatusForbidden || errorCode(t, body) != "token_revoked" {
		t.Fatalf("expected 403 token_revoked for phone, got %d %s", resp.StatusCode, body)
	}
	_ = store.ChallengeStatusApproved
}
