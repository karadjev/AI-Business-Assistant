package organizations

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
)

type BillingCommand struct {
	OfferVersion string     `json:"offer_version,omitempty"`
	Action       string     `json:"action"`
	RequestKey   string     `json:"request_key,omitempty"`
	ProductCodes []string   `json:"product_codes,omitempty"`
	AutoRenew    *bool      `json:"auto_renew,omitempty"`
	AgentID      string     `json:"agent_id,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}

type PaymentEvent struct {
	EventID        string `json:"event_id"`
	OrganizationID string `json:"organization_id"`
	InvoiceID      string `json:"invoice_id"`
	Kind           string `json:"kind"`
	Currency       string `json:"currency"`
	Amount         int64  `json:"amount_kopecks"`
}

func (s Service) Billing(ctx context.Context, session auth.Session, org string, change *BillingCommand) (json.RawMessage, error) {
	if !ValidID(org) {
		return nil, auth.Failure(404, "NOT_FOUND", "Организация не найдена")
	}
	tx, err := s.transaction(ctx, session, org)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var invoice *string
	var available bool
	if s.Checkout != nil {
		if err = tx.QueryRow(ctx, "SELECT platform.yoo_available($1,$2)", s.Checkout.proof, org).Scan(&available); err != nil {
			return nil, auth.Unavailable()
		}
		if available && change != nil && change.Action == "invoice" {
			if err = tx.Rollback(ctx); err != nil {
				return nil, auth.Unavailable()
			}
			return s.checkout(ctx, session, org, change)
		}
	}
	if change != nil {
		switch change.Action {
		case "invoice":
			if !ValidID(change.RequestKey) || len(change.ProductCodes) < 1 || len(change.ProductCodes) > 7 || change.AutoRenew != nil || change.AgentID != "" || change.ExpiresAt != nil {
				return nil, billingInvalid()
			}
			edition, readErr := auth.CurrentEdition(ctx, tx)
			if readErr != nil {
				return nil, readErr
			}
			if edition.Version == "" || edition.Version != change.OfferVersion {
				return nil, auth.Failure(422, "OFFER_REQUIRED", "Примите действующую оферту")
			}
			err = tx.QueryRow(ctx, "SELECT platform.agent_invoice_create($1,$2,$3)", org, change.RequestKey, change.ProductCodes).Scan(&invoice)
			if err == nil {
				_, err = tx.Exec(ctx, `INSERT INTO platform.legal_events(user_id,version,kind,scope,accepted)
 SELECT $1,$2,'offer',$3,true WHERE NOT EXISTS(SELECT FROM platform.legal_events WHERE user_id=$1 AND version=$2 AND kind='offer' AND scope=$3)`, session.User.ID, edition.Version, org+"/"+change.RequestKey)
			}
		case "renewal":
			if change.AutoRenew == nil || change.RequestKey != "" || change.ProductCodes != nil || change.AgentID != "" || change.ExpiresAt != nil {
				return nil, billingInvalid()
			}
			_, err = tx.Exec(ctx, "SELECT platform.agent_billing_renewal($1,$2)", org, *change.AutoRenew)
		case "pilot_grant", "pilot_revoke":
			if change.AgentID == "" || change.RequestKey != "" || change.ProductCodes != nil || change.AutoRenew != nil ||
				(change.Action == "pilot_grant") != (change.ExpiresAt != nil) {
				return nil, billingInvalid()
			}
			_, err = tx.Exec(ctx, "SELECT platform.agent_pilot_set($1,$2,$3)", org, change.AgentID, change.ExpiresAt)
		default:
			return nil, billingInvalid()
		}
		if err != nil {
			return nil, billingError(err)
		}
	}
	var result json.RawMessage
	if err = tx.QueryRow(ctx, "SELECT platform.agent_billing_state($1,$2)", org, invoice).Scan(&result); err != nil {
		return nil, billingError(err)
	}
	if available {
		var data map[string]json.RawMessage
		if json.Unmarshal(result, &data) != nil {
			return nil, auth.Unavailable()
		}
		data["commercial_checkout"] = json.RawMessage("true")
		data["test_checkout"] = json.RawMessage("false")
		result, err = json.Marshal(data)
		if err != nil {
			return nil, auth.Unavailable()
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, billingError(err)
	}
	return result, nil
}

func (e PaymentEvent) Apply(ctx context.Context, pool *pgxpool.Pool, proof []byte) (bool, error) {
	if !ValidID(e.EventID) || !ValidID(e.OrganizationID) || !ValidID(e.InvoiceID) ||
		(e.Kind != "capture" && e.Kind != "refund") || e.Currency != "RUB" || e.Amount <= 0 {
		return false, billingInvalid()
	}
	var applied bool
	err := pool.QueryRow(ctx, "SELECT platform.agent_payment_apply($1,$2,$3,$4,$5,$6,$7)",
		proof, e.EventID, e.OrganizationID, e.InvoiceID, e.Kind, e.Currency, e.Amount).Scan(&applied)
	if err != nil {
		return false, billingError(err)
	}
	return applied, nil
}

func billingInvalid() error {
	return auth.Failure(422, "INVALID_BILLING_REQUEST", "Проверьте параметры счёта или платежа")
}

func billingError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "22023":
			return billingInvalid()
		case "P4L02":
			return auth.Failure(409, "ACTIVE_BILLING_TERM", "Сменить тариф можно после окончания оплаченного периода")
		case "23505":
			return auth.Failure(409, "BILLING_CONFLICT", "Есть неоплаченный счёт или ключ уже использован для другой операции")
		}
	}
	return teamError(err)
}

func PollTestPayment(ctx context.Context, pool *pgxpool.Pool, proof []byte) (bool, error) {
	var worked bool
	err := pool.QueryRow(ctx, "SELECT platform.agent_payment_poll($1)", proof).Scan(&worked)
	return worked, err
}
