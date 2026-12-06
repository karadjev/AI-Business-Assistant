package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
)

// WithTestPayments enables the signed callback only when the executable opts in.
// The database independently verifies the simulator capability and test tenant.
func WithTestPayments(handler http.Handler, identity *auth.Service, key []byte) http.Handler {
	if len(key) != 32 || identity == nil {
		return handler
	}
	capability := config.TestPaymentProof(key)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/webhooks/test-agent-payments" {
			handler.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, r, 405, "METHOD_NOT_ALLOWED", "Method not allowed")
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil {
			writeError(w, r, 413, "BODY_TOO_LARGE", "Слишком большой запрос")
			return
		}
		signature, err := hex.DecodeString(r.Header.Get("X-ABA-Payment-Signature"))
		mac := hmac.New(sha256.New, key)
		mac.Write(raw)
		if err != nil || !hmac.Equal(signature, mac.Sum(nil)) {
			writeError(w, r, 401, "INVALID_SIGNATURE", "Подпись события не прошла проверку")
			return
		}
		var event organizations.PaymentEvent
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err = decoder.Decode(&event); err != nil || decoder.Decode(new(any)) != io.EOF {
			writeError(w, r, 400, "INVALID_JSON", "Некорректное событие")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		applied, err := event.Apply(ctx, identity.Pool, capability)
		if err != nil {
			var issue *auth.Error
			if errors.As(err, &issue) {
				writeError(w, r, issue.Status, issue.Code, issue.Message)
			} else {
				writeError(w, r, 503, "UNAVAILABLE", "Платёж временно недоступен")
			}
			return
		}
		writeJSON(w, 200, map[string]bool{"applied": applied})
	})
}
