package organizations

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/yookassa"
)

type Checkout struct {
	client *yookassa.Client
	proof  []byte
}

func NewCheckout(identity *auth.Service) (*Checkout, error) {
	c := identity.Config
	if c.PaymentShop == "" {
		return nil, nil
	}
	client, err := yookassa.New(c.PaymentShop, c.PaymentKey, c.Origin, c.PaymentTest)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, c.RetentionKey())
	fmt.Fprintf(mac, "aba:yookassa:v1:%s:%t", c.PaymentShop, c.PaymentTest)
	return &Checkout{client: client, proof: mac.Sum(nil)}, nil
}

func (s Service) checkout(ctx context.Context, session auth.Session, org string, change *BillingCommand) (json.RawMessage, error) {
	if s.Checkout == nil || !ValidID(org) || session.User.MFASetupRequired {
		return nil, billingInvalid()
	}
	tx, err := s.transaction(ctx, session, org)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var approved bool
	if err = tx.QueryRow(ctx, "SELECT platform.yoo_available($1,$2)", s.Checkout.proof, org).Scan(&approved); err != nil || !approved {
		return nil, auth.Failure(403, "CHECKOUT_UNAVAILABLE", "Оплата недоступна")
	}
	if change == nil || change.Action != "invoice" || !ValidID(change.RequestKey) || len(change.ProductCodes) < 1 || len(change.ProductCodes) > 7 || change.AutoRenew != nil || change.AgentID != "" || change.ExpiresAt != nil {
		return nil, billingInvalid()
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(510028,1)"); err != nil {
		return nil, auth.Unavailable()
	}
	edition, err := auth.CurrentEdition(ctx, tx)
	if err != nil || edition.Version == "" || edition.Version != change.OfferVersion {
		return nil, auth.Failure(422, "OFFER_REQUIRED", "Примите действующую оферту")
	}
	invoice := yookassa.Invoice{Organization: org}
	if err = tx.QueryRow(ctx, "SELECT platform.yoo_issue($1,$2,$3,$4,$5)", s.Checkout.proof, org, change.RequestKey, change.ProductCodes, edition.Version).Scan(&invoice.ID); err != nil {
		return nil, billingError(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO platform.legal_events(user_id,version,kind,scope,accepted)
 SELECT $1,$2,'offer',$3,true WHERE NOT EXISTS(SELECT FROM platform.legal_events WHERE user_id=$1 AND version=$2 AND kind='offer' AND scope=$3)`, session.User.ID, edition.Version, org+"/"+change.RequestKey); err != nil {
		return nil, billingError(err)
	}
	var state json.RawMessage
	if err = tx.QueryRow(ctx, "SELECT platform.agent_billing_state($1,$2)", org, invoice.ID).Scan(&state); err != nil {
		return nil, billingError(err)
	}
	var data struct {
		Invoices []struct {
			ID        string    `json:"id"`
			Amount    int64     `json:"amount"`
			CreatedAt time.Time `json:"created_at"`
			Status    string    `json:"status"`
		} `json:"invoices"`
	}
	if json.Unmarshal(state, &data) != nil || len(data.Invoices) != 1 || data.Invoices[0].ID != invoice.ID ||
		data.Invoices[0].Status != "pending" || time.Since(data.Invoices[0].CreatedAt) >= 23*time.Hour {
		return nil, auth.Failure(409, "BILLING_CONFLICT", "Нужна сверка состояния счёта")
	}
	invoice.Kopecks = data.Invoices[0].Amount
	if err = tx.Commit(ctx); err != nil {
		return nil, auth.Unavailable()
	}
	// The invoice and offer acceptance are durable before the external call.
	// The provider idempotency key is the server-generated invoice ID.
	result, err := s.Checkout.client.Create(ctx, invoice)
	if err != nil {
		return nil, auth.Unavailable()
	}
	tx, err = s.transaction(ctx, session, org)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var bound bool
	if err = tx.QueryRow(ctx, "SELECT platform.yoo_bind($1,$2,$3,$4)", s.Checkout.proof, org, invoice.ID, result.ID).Scan(&bound); err != nil || !bound {
		return nil, auth.Unavailable()
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, auth.Unavailable()
	}
	if result.Status == "succeeded" || result.Status == "canceled" {
		if err = s.ReconcilePayment(ctx, result.ID, ""); err != nil {
			return nil, auth.Unavailable()
		}
	}
	return json.Marshal(map[string]any{"invoice_id": invoice.ID, "status": result.Status, "confirmation_url": result.ConfirmationURL})
}

// ReconcilePayment accepts only a reference. Amount, tenant and merchant cannot
// be supplied by a webhook or browser. No provider request for unknown IDs.
func (s Service) ReconcilePayment(ctx context.Context, paymentID, refundID string) error {
	if s.Checkout == nil {
		return errors.New("payments disabled")
	}
	var i yookassa.Invoice
	if err := s.Pool.QueryRow(ctx, "SELECT org,invoice,amount FROM platform.yoo_lookup($1,$2)", s.Checkout.proof, paymentID).Scan(&i.Organization, &i.ID, &i.Kopecks); err != nil {
		return err
	}
	result, err := s.Checkout.client.Confirm(ctx, i, paymentID)
	if err != nil {
		return err
	}
	var refund *string
	if refundID != "" {
		if result.Status != "succeeded" {
			return yookassa.ErrVerification
		}
		r, err := s.Checkout.client.ConfirmRefund(ctx, i, paymentID, refundID)
		if err != nil || r.Status != "succeeded" {
			return yookassa.ErrVerification
		}
		if err = s.settle(ctx, i, paymentID, "succeeded", nil); err != nil {
			return err
		}
		refund = &refundID
		result.Status = "refund"
	}
	if result.Status != "succeeded" && result.Status != "canceled" && result.Status != "refund" {
		return nil
	}
	return s.settle(ctx, i, paymentID, result.Status, refund)
}

func (s Service) settle(ctx context.Context, i yookassa.Invoice, id, status string, refund *string) error {
	var applied bool
	return s.Pool.QueryRow(ctx, "SELECT platform.yoo_settle($1,$2,$3,$4,$5)", s.Checkout.proof, id, status, refund, i.Kopecks).Scan(&applied)
}
