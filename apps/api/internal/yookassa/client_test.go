package yookassa

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type stub func(*http.Request) (*http.Response, error)

func (f stub) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestVerifiedProviderLifecycle(t *testing.T) {
	i := Invoice{ID: "00000000-0000-4000-8000-000000000001", Organization: "00000000-0000-4000-8000-000000000002", Kopecks: 299001}
	c, err := New("12345", "synthetic-key-for-tests", "https://app.example.test", true)
	if err != nil {
		t.Fatal(err)
	}
	status := "pending"
	var bad string
	c.http.Transport = stub(func(req *http.Request) (*http.Response, error) {
		shop, key, ok := req.BasicAuth()
		if !ok || shop != "12345" || key != "synthetic-key-for-tests" || req.URL.Host != "api.yookassa.ru" || req.URL.Scheme != "https" {
			t.Fatal("unexpected target or authentication")
		}
		path := req.URL.Path
		result := map[string]any{"id": "pay_01", "test": true, "amount": i.amount(), "status": status, "paid": status == "succeeded" || status == "waiting_for_capture",
			"metadata": map[string]string{"invoice_id": i.ID, "organization_id": i.Organization}, "recipient": map[string]string{"account_id": shop},
			"confirmation": map[string]string{"confirmation_url": "https://yookassa.ru/checkout/123"}}
		if req.Method == "POST" {
			expected := i.ID
			switch path {
			case "/v3/payments":
			case "/v3/payments/pay_01/cancel":
				expected = "cancel-" + i.ID
				result["status"], result["paid"] = "canceled", false
			case "/v3/refunds":
				expected = "refund-" + i.ID
			default:
				t.Fatal("unexpected route")
			}
			if req.Header.Get("Idempotence-Key") != expected {
				t.Fatal("unstable key")
			}
		}
		if strings.HasPrefix(path, "/v3/refunds") {
			result = map[string]any{"id": "refund_01", "payment_id": "pay_01", "amount": i.amount(), "test": true, "status": "succeeded"}
		}
		switch bad {
		case "tenant":
			result["metadata"] = map[string]string{"invoice_id": i.ID, "organization_id": i.ID}
		case "amount":
			result["amount"] = Amount{Value: "2990.00", Currency: "RUB"}
		case "currency":
			result["amount"] = Amount{Value: "2990.01", Currency: "USD"}
		case "shop":
			result["recipient"] = map[string]string{"account_id": "other"}
		case "mode":
			result["test"] = false
		case "redirect":
			result["confirmation"] = map[string]string{"confirmation_url": "https://yookassa.ru.example.test/pay"}
		case "refund":
			result["payment_id"] = "pay_other"
		}
		raw, _ := json.Marshal(result)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})
	ctx := context.Background()
	for _, bad = range []string{"tenant", "amount", "currency", "shop", "mode", "redirect"} {
		if _, err := c.Create(ctx, i); err == nil {
			t.Fatal("accepted mismatch", bad)
		}
	}
	bad = ""
	for n := 0; n < 2; n++ {
		if r, err := c.Create(ctx, i); err != nil || r.Status != "pending" || r.ConfirmationURL == "" {
			t.Fatal("create", err)
		}
	}
	if _, err := c.Confirm(ctx, i, "other"); err == nil {
		t.Fatal("provider ID mismatch")
	}
	if _, err := c.Cancel(ctx, i, "pay_01"); err == nil {
		t.Fatal("cancelled pending payment")
	}
	status = "waiting_for_capture"
	if r, err := c.Cancel(ctx, i, "pay_01"); err != nil || r.Status != "canceled" {
		t.Fatal("cancel", err)
	}
	status = "succeeded"
	if r, err := c.Confirm(ctx, i, "pay_01"); err != nil || r.Status != "succeeded" {
		t.Fatal("confirm", err)
	}
	if r, err := c.Refund(ctx, i, "pay_01"); err != nil || r.Status != "succeeded" {
		t.Fatal("refund", err)
	}
	if _, err := c.ConfirmRefund(ctx, i, "pay_01", "refund_01"); err != nil {
		t.Fatal(err)
	}
	bad = "refund"
	if _, err := c.ConfirmRefund(ctx, i, "pay_01", "refund_01"); err == nil {
		t.Fatal("foreign refund")
	}
}
