// Package yookassa verifies a provider payment against an immutable server-side invoice.
// Notifications are hints only. A successful response from the authenticated API is required.
package yookassa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const endpoint = "https://api.yookassa.ru/v3/"

var ErrVerification = errors.New("payment provider verification failed")
var identifier = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var uuid = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

type Client struct {
	shop, key, returnURL string
	test                 bool
	http                 *http.Client
}

type Invoice struct {
	Organization, ID string
	Kopecks          int64
}

type Amount struct {
	Value    string `json:"value"`
	Currency string `json:"currency"`
}

type payment struct {
	ID        string            `json:"id"`
	Amount    Amount            `json:"amount"`
	Status    string            `json:"status"`
	Paid      bool              `json:"paid"`
	Test      *bool             `json:"test"`
	Metadata  map[string]string `json:"metadata"`
	Recipient struct {
		AccountID string `json:"account_id"`
	} `json:"recipient"`
	Confirmation struct {
		URL string `json:"confirmation_url"`
	} `json:"confirmation"`
}

type Result struct {
	ID, Status, ConfirmationURL string
}

func New(shop, key, origin string, test bool) (*Client, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || origin != "https://"+u.Host ||
		!identifier.MatchString(shop) || len(key) < 16 || len(key) > 256 || strings.ContainsAny(key, " \t\r\n\x00") {
		return nil, ErrVerification
	}
	return &Client{shop: shop, key: key, returnURL: origin + "/dashboard", test: test, http: &http.Client{
		Timeout:       8 * time.Second,
		Transport:     &http.Transport{TLSHandshakeTimeout: 3 * time.Second, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (i Invoice) amount() Amount {
	return Amount{Value: fmt.Sprintf("%d.%02d", i.Kopecks/100, i.Kopecks%100), Currency: "RUB"}
}
func (i Invoice) valid() bool {
	return uuid.MatchString(i.Organization) && uuid.MatchString(i.ID) && i.Kopecks > 0 && i.Kopecks <= 1000000000
}

func (c *Client) request(ctx context.Context, method, path, key string, data, result any) error {
	var body io.Reader
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			return ErrVerification
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint+path, body)
	if err != nil {
		return ErrVerification
	}
	req.SetBasicAuth(c.shop, c.key)
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPost {
		req.Header.Set("Idempotence-Key", key)
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return ErrVerification
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return ErrVerification
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(raw) > 65536 || json.Unmarshal(raw, result) != nil {
		return ErrVerification
	}
	return nil
}

func (c *Client) verify(i Invoice, p payment, id string) (Result, error) {
	if !identifier.MatchString(p.ID) || (id != "" && p.ID != id) || p.Test == nil || *p.Test != c.test ||
		p.Amount != i.amount() || p.Recipient.AccountID != c.shop || p.Metadata["invoice_id"] != i.ID ||
		p.Metadata["organization_id"] != i.Organization {
		return Result{}, ErrVerification
	}
	result := Result{ID: p.ID, Status: p.Status}
	switch p.Status {
	case "succeeded", "waiting_for_capture":
		if !p.Paid {
			return Result{}, ErrVerification
		}
	case "canceled":
		if p.Paid {
			return Result{}, ErrVerification
		}
	case "pending":
		if p.Paid {
			return Result{}, ErrVerification
		}
		u, err := url.Parse(p.Confirmation.URL)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" ||
			(u.Hostname() != "yookassa.ru" && !strings.HasSuffix(u.Hostname(), ".yookassa.ru")) {
			return Result{}, ErrVerification
		}
		result.ConfirmationURL = u.String()
	default:
		return Result{}, ErrVerification
	}
	return result, nil
}

func (c *Client) Create(ctx context.Context, i Invoice) (Result, error) {
	if !i.valid() {
		return Result{}, ErrVerification
	}
	data := map[string]any{"amount": i.amount(), "capture": true,
		"confirmation": map[string]string{"type": "redirect", "return_url": c.returnURL},
		"description":  "AI Business Assistant · " + i.ID,
		"metadata":     map[string]string{"invoice_id": i.ID, "organization_id": i.Organization}}
	var p payment
	if err := c.request(ctx, http.MethodPost, "payments", i.ID, data, &p); err != nil {
		return Result{}, err
	}
	return c.verify(i, p, "")
}

func (c *Client) Confirm(ctx context.Context, i Invoice, id string) (Result, error) {
	if !i.valid() || !identifier.MatchString(id) {
		return Result{}, ErrVerification
	}
	var p payment
	if err := c.request(ctx, http.MethodGet, "payments/"+id, "", nil, &p); err != nil {
		return Result{}, err
	}
	return c.verify(i, p, id)
}

func (c *Client) Cancel(ctx context.Context, i Invoice, id string) (Result, error) {
	current, err := c.Confirm(ctx, i, id)
	if err != nil || current.Status == "canceled" {
		return current, err
	}
	if current.Status != "waiting_for_capture" {
		return Result{}, ErrVerification
	}
	var p payment
	if err = c.request(ctx, http.MethodPost, "payments/"+id+"/cancel", "cancel-"+i.ID, struct{}{}, &p); err != nil {
		return Result{}, err
	}
	if p.Status != "canceled" {
		return Result{}, ErrVerification
	}
	return c.verify(i, p, id)
}

type refund struct {
	ID        string `json:"id"`
	PaymentID string `json:"payment_id"`
	Status    string `json:"status"`
	Amount    Amount `json:"amount"`
	Test      *bool  `json:"test"`
}

func (c *Client) Refund(ctx context.Context, i Invoice, id string) (Result, error) {
	current, err := c.Confirm(ctx, i, id)
	if err != nil || current.Status != "succeeded" {
		return Result{}, ErrVerification
	}
	var r refund
	data := map[string]any{"payment_id": id, "amount": i.amount()}
	if err = c.request(ctx, http.MethodPost, "refunds", "refund-"+i.ID, data, &r); err != nil {
		return Result{}, err
	}
	return c.verifyRefund(i, id, r)
}

func (c *Client) ConfirmRefund(ctx context.Context, i Invoice, id, refundID string) (Result, error) {
	if !i.valid() || !identifier.MatchString(id) || !identifier.MatchString(refundID) {
		return Result{}, ErrVerification
	}
	var r refund
	if err := c.request(ctx, http.MethodGet, "refunds/"+refundID, "", nil, &r); err != nil {
		return Result{}, err
	}
	if r.ID != refundID {
		return Result{}, ErrVerification
	}
	return c.verifyRefund(i, id, r)
}

func (c *Client) verifyRefund(i Invoice, id string, r refund) (Result, error) {
	if !identifier.MatchString(r.ID) || r.PaymentID != id || r.Amount != i.amount() ||
		r.Test == nil || *r.Test != c.test || (r.Status != "succeeded" && r.Status != "pending" && r.Status != "canceled") {
		return Result{}, ErrVerification
	}
	return Result{ID: r.ID, Status: r.Status}, nil
}
