package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
)

// A notification is never treated as proof of payment. Only a successful
// authenticated provider lookup can settle an already bound invoice.
func paymentWebhook(mux *http.ServeMux, identity *auth.Service, service organizations.Service) {
	mux.HandleFunc("POST /api/v1/webhooks/yookassa", func(w http.ResponseWriter, r *http.Request) {
		if err := identity.Limit(r.Context(), "yookassa-webhook-global", 120, time.Minute); err != nil {
			writeError(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "Повторите запрос позже")
			return
		}
		var notice struct {
			Type   string `json:"type"`
			Event  string `json:"event"`
			Object struct {
				ID      string `json:"id"`
				Payment string `json:"payment_id"`
			} `json:"object"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
		if decoder.Decode(&notice) != nil || decoder.Decode(new(any)) != io.EOF || notice.Type != "notification" || notice.Object.ID == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		payment, refund := notice.Object.ID, ""
		switch notice.Event {
		case "payment.succeeded", "payment.canceled", "payment.waiting_for_capture":
		case "refund.succeeded":
			payment, refund = notice.Object.Payment, notice.Object.ID
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if service.ReconcilePayment(r.Context(), payment, refund) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
}
