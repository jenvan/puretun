package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// 统一错误码：前端据此区分处理，不依赖文案。
const (
	codeInvalidRequest  = "invalid_request"
	codeUnauthorized    = "unauthorized"
	codeForbidden       = "forbidden"
	codeReauthRequired  = "reauth_required"
	codeTOTPRequired    = "totp_required"
	codeInvalidTOTP     = "invalid_totp"
	codeInvalidCreds    = "invalid_credentials"
	codeConflict        = "conflict"
	codeRateLimited     = "rate_limited"
	codeNotFound        = "not_found"
	codeInternal        = "internal"
	codeSetupClosed     = "setup_closed"
	codeInvalidSetupTok = "invalid_setup_token"
)

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": errorBody{Code: code, Message: message}})
}

// decodeJSON 只接受单个 JSON 对象，限制请求体大小并拒绝未知字段。
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil || !errors.Is(dec.Decode(new(json.RawMessage)), io.EOF) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "请求必须是单个有效 JSON 对象")
		return false
	}
	return true
}
