package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

const (
	authMaxBodyBytes = 64 << 10 // 64 KiB
	authChallengeTTL = 10 * time.Minute
)

func (s *Server) telegramEnabled() bool {
	return s.tgBotToken != "" && s.tgBotUsername != "" && s.tgWebhookSecret != ""
}

func (s *Server) isAllowedTgUser(tgUserID int64) bool {
	if len(s.allowedTgIDs) == 0 {
		return true
	}
	return s.allowedTgIDs[tgUserID]
}

func randomHex(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func randomToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *Server) hashPairCode(challengeID, pairCode string) string {
	code := strings.ToUpper(strings.TrimSpace(pairCode))
	if s.authSecret != "" {
		mac := hmac.New(sha256.New, []byte(s.authSecret))
		mac.Write([]byte(challengeID + ":" + code))
		return hex.EncodeToString(mac.Sum(nil))
	}
	return protocol.HashToken(code)
}

func randomPairCode() (string, error) {
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, 8)
	for i, v := range b {
		out[i] = alphabet[int(v)%len(alphabet)]
	}
	return string(out), nil
}

func readAuthBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength > authMaxBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body too large")
		return nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, authMaxBodyBytes))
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

func normalizeDeviceMeta(deviceID, deviceName, platform string) (string, string, string, error) {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID != "" && !protocol.ValidDeviceID(deviceID) {
		return "", "", "", errors.New("invalid device_id")
	}
	if deviceID == "" {
		hx, err := randomHex(8)
		if err != nil {
			return "", "", "", err
		}
		deviceID = "dev_" + hx
	}
	deviceName = strings.TrimSpace(deviceName)
	if len(deviceName) > 128 {
		deviceName = deviceName[:128]
	}
	if deviceName == "" {
		deviceName = deviceID
	}
	platform = strings.TrimSpace(platform)
	if len(platform) > 32 {
		platform = platform[:32]
	}
	if platform == "" {
		platform = "unknown"
	}
	return deviceID, deviceName, platform, nil
}

type authStartReq struct {
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Platform   string `json:"platform"`
}

func (s *Server) handleTelegramStart(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if !s.telegramEnabled() {
		writeError(w, http.StatusServiceUnavailable, "telegram_auth_disabled", "telegram authentication is not configured")
		return
	}
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	var req authStartReq
	if err := protocol.DecodeStrict(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	deviceID, deviceName, platform, err := normalizeDeviceMeta(req.DeviceID, req.DeviceName, req.Platform)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	chlHex, err := randomHex(12)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to generate challenge")
		return
	}
	challengeID := "chl_" + chlHex
	pollToken, err := randomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to generate poll token")
		return
	}

	now := s.currentTime().UTC()
	nowStr := protocol.FormatTS(now)
	expStr := protocol.FormatTS(now.Add(authChallengeTTL))

	err = s.store.CreateChallenge(store.AuthChallenge{
		ChallengeID:     challengeID,
		Kind:            store.ChallengeKindTelegram,
		PollTokenSHA256: protocol.HashToken(pollToken),
		DeviceID:        deviceID,
		DeviceName:      deviceName,
		Platform:        platform,
		CreatedIP:       info.clientIP,
		CreatedAt:       nowStr,
		ExpiresAt:       expStr,
	})
	if err != nil {
		s.logger.Error("tg_start_store_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to create challenge")
		return
	}

	deepLink := fmt.Sprintf("https://t.me/%s?start=login_%s", url.PathEscape(s.tgBotUsername), url.QueryEscape(challengeID))
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": challengeID,
		"poll_token":   pollToken,
		"bot_username": s.tgBotUsername,
		"deep_link":    deepLink,
		"expires_at":   expStr,
	})
}

type tgUpdate struct {
	UpdateID      int64            `json:"update_id"`
	Message       *tgMessage       `json:"message,omitempty"`
	CallbackQuery *tgCallbackQuery `json:"callback_query,omitempty"`
}

type tgUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type tgChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type tgMessage struct {
	MessageID int64   `json:"message_id"`
	From      *tgUser `json:"from,omitempty"`
	Chat      tgChat  `json:"chat"`
	Text      string  `json:"text"`
}

type tgCallbackQuery struct {
	ID      string     `json:"id"`
	From    tgUser     `json:"from"`
	Message *tgMessage `json:"message,omitempty"`
	Data    string     `json:"data"`
}

func (s *Server) handleTelegramWebhook(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if !s.telegramEnabled() {
		writeError(w, http.StatusServiceUnavailable, "telegram_auth_disabled", "telegram authentication is not configured")
		return
	}
	gotSecret := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
	if gotSecret == "" || subtle.ConstantTimeCompare([]byte(gotSecret), []byte(s.tgWebhookSecret)) != 1 {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid webhook secret")
		return
	}

	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	var upd tgUpdate
	if err := json.Unmarshal(body, &upd); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid telegram update")
		return
	}

	ctx := r.Context()
	if upd.Message != nil && upd.Message.From != nil && !upd.Message.From.IsBot {
		s.handleTelegramMessage(ctx, upd.Message)
	}
	if upd.CallbackQuery != nil && !upd.CallbackQuery.From.IsBot {
		s.handleTelegramCallback(ctx, upd.CallbackQuery)
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTelegramMessage(ctx context.Context, msg *tgMessage) {
	if msg.Chat.Type != "" && msg.Chat.Type != "private" {
		return
	}
	if !s.isAllowedTgUser(msg.From.ID) {
		return
	}
	fields := strings.Fields(strings.TrimSpace(msg.Text))
	if len(fields) < 2 {
		return
	}
	cmd := fields[0]
	if cmd != "/start" && !strings.HasPrefix(cmd, "/start@") {
		return
	}
	arg := fields[1]
	if !strings.HasPrefix(arg, "login_") {
		return
	}
	challengeID := strings.TrimPrefix(arg, "login_")
	ch, found, err := s.store.GetChallenge(challengeID)
	if err != nil {
		s.logger.Error("tg_webhook_get_challenge_error", "error", err)
		return
	}
	nowStr := protocol.FormatTS(s.currentTime().UTC())
	if !found || ch.Kind != store.ChallengeKindTelegram || ch.Status != store.ChallengeStatusPending || ch.ExpiresAt <= nowStr {
		_ = s.tgSendMessage(ctx, msg.Chat.ID, "Ссылка для входа недействительна или истекла. Запросите новую в приложении.", nil)
		return
	}

	text := fmt.Sprintf(
		"Запрос на вход в Ponify\n\nУстройство: %s\nПлатформа: %s\nIP: %s\n\nПодтвердить вход?",
		ch.DeviceName, ch.Platform, ch.CreatedIP,
	)
	markup := map[string]any{
		"inline_keyboard": [][]map[string]string{
			{
				{"text": "Подтвердить вход", "callback_data": "approve:" + challengeID},
				{"text": "Отклонить", "callback_data": "deny:" + challengeID},
			},
		},
	}
	if err := s.tgSendMessage(ctx, msg.Chat.ID, text, markup); err != nil {
		s.logger.Error("tg_send_message_error", "error", err)
	}
}

func (s *Server) handleTelegramCallback(ctx context.Context, cq *tgCallbackQuery) {
	if cq.Message != nil && cq.Message.Chat.Type != "" && cq.Message.Chat.Type != "private" {
		return
	}
	if !s.isAllowedTgUser(cq.From.ID) {
		return
	}
	action, challengeID, ok := strings.Cut(cq.Data, ":")
	if !ok || challengeID == "" {
		_ = s.tgAnswerCallback(ctx, cq.ID, "Неизвестное действие", false)
		return
	}
	nowStr := protocol.FormatTS(s.currentTime().UTC())
	switch action {
	case "approve":
		displayName := strings.TrimSpace(strings.TrimSpace(cq.From.FirstName) + " " + strings.TrimSpace(cq.From.LastName))
		ch, err := s.store.ApproveTelegramChallenge(
			challengeID,
			strconv.FormatInt(cq.From.ID, 10),
			displayName,
			cq.From.Username,
			nowStr,
		)
		if err != nil {
			switch {
			case errors.Is(err, store.ErrChallengeNotFound), errors.Is(err, store.ErrChallengeUnavailable):
				_ = s.tgAnswerCallback(ctx, cq.ID, "Запрос уже обработан или истёк", false)
			case errors.Is(err, store.ErrUserDisabled):
				_ = s.tgAnswerCallback(ctx, cq.ID, "Аккаунт отключён", true)
			default:
				s.logger.Error("tg_approve_error", "error", err)
				_ = s.tgAnswerCallback(ctx, cq.ID, "Ошибка сервера", true)
			}
			return
		}
		_ = s.tgAnswerCallback(ctx, cq.ID, "Вход подтверждён", false)
		if cq.Message != nil {
			_ = s.tgEditMessageText(ctx, cq.Message.Chat.ID, cq.Message.MessageID, fmt.Sprintf("Вход подтверждён для устройства %s (%s).", ch.DeviceName, ch.Platform))
		}
	case "deny":
		denied, err := s.store.DenyChallenge(challengeID, store.ChallengeKindTelegram, nowStr)
		if err != nil {
			s.logger.Error("tg_deny_error", "error", err)
			_ = s.tgAnswerCallback(ctx, cq.ID, "Ошибка сервера", true)
			return
		}
		if !denied {
			_ = s.tgAnswerCallback(ctx, cq.ID, "Запрос уже обработан или истёк", false)
			return
		}
		_ = s.tgAnswerCallback(ctx, cq.ID, "Вход отклонён", false)
		if cq.Message != nil {
			_ = s.tgEditMessageText(ctx, cq.Message.Chat.ID, cq.Message.MessageID, "Вход отклонён.")
		}
	default:
		_ = s.tgAnswerCallback(ctx, cq.ID, "Неизвестное действие", false)
	}
}

func (s *Server) callTelegramAPI(ctx context.Context, method string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/bot%s/%s", s.tgAPIBaseURL, s.tgBotToken, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("telegram %s request failed", method)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram %s returned status %d", method, resp.StatusCode)
	}
	return nil
}

func (s *Server) tgSendMessage(ctx context.Context, chatID int64, text string, replyMarkup any) error {
	payload := map[string]any{
		"chat_id": chatID,
		"text":    text,
	}
	if replyMarkup != nil {
		payload["reply_markup"] = replyMarkup
	}
	return s.callTelegramAPI(ctx, "sendMessage", payload)
}

func (s *Server) tgAnswerCallback(ctx context.Context, callbackQueryID, text string, showAlert bool) error {
	return s.callTelegramAPI(ctx, "answerCallbackQuery", map[string]any{
		"callback_query_id": callbackQueryID,
		"text":              text,
		"show_alert":        showAlert,
	})
}

func (s *Server) tgEditMessageText(ctx context.Context, chatID, messageID int64, text string) error {
	return s.callTelegramAPI(ctx, "editMessageText", map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
		"text":       text,
	})
}

func (s *Server) handlePairStart(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	var req authStartReq
	if err := protocol.DecodeStrict(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	deviceID, deviceName, platform, err := normalizeDeviceMeta(req.DeviceID, req.DeviceName, req.Platform)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	chlHex, err := randomHex(12)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to generate challenge")
		return
	}
	challengeID := "chl_" + chlHex
	pollToken, err := randomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to generate poll token")
		return
	}
	pairCode, err := randomPairCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to generate pair code")
		return
	}

	now := s.currentTime().UTC()
	nowStr := protocol.FormatTS(now)
	expStr := protocol.FormatTS(now.Add(authChallengeTTL))

	err = s.store.CreateChallenge(store.AuthChallenge{
		ChallengeID:     challengeID,
		Kind:            store.ChallengeKindPair,
		PollTokenSHA256: protocol.HashToken(pollToken),
		PairCodeSHA256:  s.hashPairCode(challengeID, pairCode),
		DeviceID:        deviceID,
		DeviceName:      deviceName,
		Platform:        platform,
		CreatedIP:       info.clientIP,
		CreatedAt:       nowStr,
		ExpiresAt:       expStr,
	})
	if err != nil {
		s.logger.Error("pair_start_store_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to create challenge")
		return
	}

	qrURI := fmt.Sprintf("ponify://pair?c=%s&code=%s", url.QueryEscape(challengeID), url.QueryEscape(pairCode))
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": challengeID,
		"poll_token":   pollToken,
		"pair_code":    pairCode,
		"qr_uri":       qrURI,
		"expires_at":   expStr,
	})
}

type pairApproveReq struct {
	ChallengeID string `json:"challenge_id"`
	PairCode    string `json:"pair_code"`
}

func (s *Server) handlePairApprove(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if _, ok := s.authenticate(w, r, info); !ok {
		return
	}
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	var req pairApproveReq
	if err := protocol.DecodeStrict(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req.ChallengeID = strings.TrimSpace(req.ChallengeID)
	req.PairCode = strings.TrimSpace(req.PairCode)
	if req.ChallengeID == "" || req.PairCode == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "challenge_id and pair_code are required")
		return
	}
	pairCodeHash := s.hashPairCode(req.ChallengeID, req.PairCode)

	nowStr := protocol.FormatTS(s.currentTime().UTC())
	if err := s.store.ApprovePairChallenge(req.ChallengeID, pairCodeHash, info.userID, nowStr); err != nil {
		switch {
		case errors.Is(err, store.ErrChallengeNotFound):
			writeError(w, http.StatusNotFound, "challenge_not_found", "challenge not found")
		case errors.Is(err, store.ErrInvalidPairCode):
			writeError(w, http.StatusForbidden, "invalid_pair_code", "invalid pair code")
		case errors.Is(err, store.ErrChallengeUnavailable):
			writeError(w, http.StatusConflict, "challenge_unavailable", "challenge already processed or expired")
		default:
			s.logger.Error("pair_approve_error", "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to approve pairing")
		}
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "approved",
		"challenge_id": req.ChallengeID,
	})
}

type authPollReq struct {
	ChallengeID string `json:"challenge_id"`
	PollToken   string `json:"poll_token"`
}

func (s *Server) handleAuthPoll(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	var req authPollReq
	if err := protocol.DecodeStrict(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req.ChallengeID = strings.TrimSpace(req.ChallengeID)
	req.PollToken = strings.TrimSpace(req.PollToken)
	if req.ChallengeID == "" || req.PollToken == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "challenge_id and poll_token are required")
		return
	}

	newDeviceToken, err := randomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to generate device token")
		return
	}
	nowStr := protocol.FormatTS(s.currentTime().UTC())
	res, err := s.store.ConsumeChallenge(
		req.ChallengeID,
		protocol.HashToken(req.PollToken),
		protocol.HashToken(newDeviceToken),
		nowStr,
	)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrChallengeNotFound):
			writeError(w, http.StatusNotFound, "challenge_not_found", "challenge not found")
		case errors.Is(err, store.ErrInvalidPollToken):
			writeError(w, http.StatusUnauthorized, "invalid_poll_token", "invalid poll token")
		case errors.Is(err, store.ErrChallengeConsumed):
			writeError(w, http.StatusConflict, "challenge_consumed", "challenge already consumed")
		case errors.Is(err, store.ErrChallengeUnavailable):
			writeError(w, http.StatusConflict, "challenge_unavailable", "challenge unavailable")
		default:
			s.logger.Error("auth_poll_error", "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "poll failed")
		}
		return
	}

	if res.Status == store.ChallengeStatusApproved {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":       "approved",
			"device_token": newDeviceToken,
			"device_id":    res.DeviceID,
			"user_id":      res.UserID,
		})
		return
	}
	resp := map[string]any{"status": res.Status}
	if res.ExpiresAt != "" {
		resp["expires_at"] = res.ExpiresAt
	}
	writeJSON(w, http.StatusOK, resp)
}

type authDeviceView struct {
	DeviceID   string  `json:"device_id"`
	DeviceName string  `json:"device_name"`
	Platform   string  `json:"platform"`
	CreatedBy  string  `json:"created_by"`
	CreatedAt  string  `json:"created_at"`
	LastSeenAt *string `json:"last_seen_at"`
	Revoked    bool    `json:"revoked"`
	Current    bool    `json:"current"`
}

func (s *Server) handleListAuthDevices(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if _, ok := s.authenticate(w, r, info); !ok {
		return
	}
	devs, err := s.store.ListDevicesForUser(info.userID)
	if err != nil {
		s.logger.Error("list_auth_devices_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to list devices")
		return
	}
	out := make([]authDeviceView, 0, len(devs))
	for _, d := range devs {
		out = append(out, authDeviceView{
			DeviceID:   d.DeviceID,
			DeviceName: d.DeviceName,
			Platform:   d.Platform,
			CreatedBy:  d.CreatedBy,
			CreatedAt:  d.CreatedAt,
			LastSeenAt: d.LastSeenAt,
			Revoked:    d.Revoked,
			Current:    d.DeviceID == info.deviceID,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"devices": out,
	})
}

func (s *Server) handleRevokeAuthDevice(w http.ResponseWriter, r *http.Request, info *reqInfo, targetDeviceID string) {
	if _, ok := s.authenticate(w, r, info); !ok {
		return
	}
	if !protocol.ValidDeviceID(targetDeviceID) {
		writeError(w, http.StatusNotFound, "device_not_found", "device not found")
		return
	}
	found, err := s.store.RevokeDeviceForUser(targetDeviceID, info.userID)
	if err != nil {
		s.logger.Error("revoke_auth_device_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to revoke device")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "device_not_found", "device not found")
		return
	}
	s.hub.DisconnectDevice(info.userID, targetDeviceID)
	_ = s.store.DeleteDevicePushEndpoint(targetDeviceID)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "revoked",
		"device_id": targetDeviceID,
	})
}
