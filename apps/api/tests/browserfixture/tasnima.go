package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agent"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/catalog"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/conversations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/orders"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/db"
)

func tasnimaSchedule(total, down int64, months int) ([]int64, error) {
	if down < 0 || total <= down || months < 2 || months > 12 || total-down < int64(months) {
		return nil, errors.New("invalid synthetic installment parameters")
	}
	balance := total - down
	payments := make([]int64, months)
	for i := range payments {
		payments[i] = balance / int64(months)
	}
	payments[months-1] += balance % int64(months)
	return payments, nil
}

func seedTasnima(ctx context.Context, admin *pgx.Conn, run, downRaw, monthsRaw, confirmedRaw string) error {
	down, downErr := strconv.ParseInt(downRaw, 10, 64)
	months, monthsErr := strconv.Atoi(monthsRaw)
	confirmed, confirmErr := strconv.ParseInt(confirmedRaw, 10, 64)
	if !organizations.ValidID(run) || downErr != nil || monthsErr != nil || confirmErr != nil || confirmed < 0 {
		return errors.New("invalid synthetic Tasnima run")
	}
	var marker string
	if err := admin.QueryRow(ctx, "SELECT marker FROM platform.test_safety WHERE singleton").Scan(&marker); err != nil || marker != "aba-synthetic-isolated" {
		return errors.New("isolated safety marker required")
	}
	dsn, err := url.Parse(os.Getenv("DATABASE_URL"))
	if err != nil || dsn.Hostname() != "postgres" || dsn.Path != "/aba_test" || dsn.User == nil || dsn.User.Username() != "aba_app" {
		return errors.New("isolated application DSN required")
	}
	org, owner, conv := demoID(run, "tasnima-org"), demoID(run, "tasnima-owner"), demoID(run, "tasnima-conversation")
	product, variant := demoID(run, "tasnima-product"), demoID(run, "tasnima-variant")
	token := auth.Hash(auth.Token())
	tx, err := admin.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,10104))", "tasnima:"+run); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO platform.organizations(id,name,is_test) VALUES($1,'Таснима · SYNTHETIC',true) ON CONFLICT DO NOTHING", org); err != nil {
		return err
	}
	var isolated bool
	if err := tx.QueryRow(ctx, "SELECT is_test AND name='Таснима · SYNTHETIC' FROM platform.organizations WHERE id=$1", org).Scan(&isolated); err != nil || !isolated {
		return errors.New("synthetic organization scope mismatch")
	}
	batch := &pgx.Batch{}
	batch.Queue("INSERT INTO platform.users(id,email,password_hash,display_name,email_verified_at) VALUES($1,$2,$3,'SYNTHETIC Tasnima',now()) ON CONFLICT DO NOTHING",
		owner, "tasnima-"+run+"@example.test", auth.PasswordHash("Synthetic-Tasnima-Only-123!"))
	batch.Queue("INSERT INTO platform.organization_members(organization_id,user_id,role,can_manage_orders) VALUES($1,$2,'owner',true) ON CONFLICT DO NOTHING", org, owner)
	batch.Queue("INSERT INTO platform.products(id,organization_id,name,status) VALUES($1,$2,'SYNTHETIC · Тестовая цена продажи','active') ON CONFLICT DO NOTHING", product, org)
	batch.Queue("INSERT INTO platform.product_variants(id,organization_id,product_id,sku,variant_name,price_amount) VALUES($1,$2,$3,'TASNIMA-DEMO','Демонстрационный',6000001) ON CONFLICT DO NOTHING", variant, org, product)
	batch.Queue("INSERT INTO platform.inventory(organization_id,variant_id,quantity_on_hand,manual_updated_at) VALUES($1,$2,1,now()) ON CONFLICT DO NOTHING", org, variant)
	batch.Queue("INSERT INTO platform.conversations(id,organization_id,customer_id,created_by) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", conv, org, demoID(run, "tasnima-customer"), owner)
	batch.Queue("INSERT INTO platform.sessions(id,user_id,token_hash,csrf_hash,expires_at,idle_expires_at) VALUES($1,$2,$3,$4,now()+interval '10 minutes',now()+interval '10 minutes')", auth.UUID(), owner, token, auth.Hash(auth.Token()))
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	database, err := db.Open(ctx, dsn.String(), 2, 2*time.Second)
	if err != nil {
		return err
	}
	defer database.Close()
	tenant := catalog.Tenant{OrganizationID: org, Session: auth.Session{Hash: token, User: auth.User{ID: owner}}}
	quote, err := (orders.Service{Pool: database.Pool}).PrepareQuote(ctx, tenant, conv, []orders.CartItem{{VariantID: variant, Quantity: 1}})
	if err != nil {
		return err
	}
	payments, err := tasnimaSchedule(quote.Total, down, months)
	if err != nil {
		return err
	}
	handedOff := false
	if confirmed != 0 {
		if confirmed != quote.Total {
			return errors.New("catalog total changed; confirm the new amount")
		}
		service := conversations.Service{Pool: database.Pool, Provider: agent.Mock{}}
		if _, err := service.Control(ctx, tenant, conv, "human", 0); err != nil {
			return err
		}
		handedOff = true
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{
		"organization": org, "conversation": conv, "synthetic": true, "currency": quote.Currency,
		"total_kopecks": quote.Total, "down_payment_kopecks": down, "months": months, "payments_kopecks": payments,
		"handed_to_staff": handedOff, "status": "Демонстрационный расчёт. Решение принимает сотрудник.",
	})
}
