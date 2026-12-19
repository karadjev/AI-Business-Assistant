//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agent"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/catalog"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/conversations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/knowledge"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/db"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/telegram"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/tenancy"
)

func checkABA026Pilot(t *testing.T, ctx context.Context, database *db.Database, admin *pgx.Conn, identity *auth.Service, owner, foreign stage23Owner) {
	t.Helper()
	pool := database.Pool
	newOrg := func(name string) string {
		org, err := (organizations.Service{Pool: pool}).Create(ctx, owner.tenant.Session, name, "Europe/Moscow")
		if err != nil {
			t.Fatal(err)
		}
		return org.ID
	}
	org, other := newOrg("Synthetic production-flag pilot"), newOrg("Synthetic foreign pilot")
	actor := owner.tenant.Session.User.ID
	tg := telegram.Service{Pool: pool, Config: config.Telegram{Enabled: true, Mode: "live", Retention: 24 * time.Hour, AllowedUsers: map[int64]bool{700: true}}, Chat: &conversations.Service{Pool: pool, Provider: agent.Denied{}}}
	secret := auth.Token()
	workerHash := sha256.Sum256(tg.WorkerProof())
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	register := func(tenant string, id string, bot int) {
		exec(`INSERT INTO platform.commercial_subscriptions(organization_id,plan_code,status,agent_billing) VALUES($1,'pilot','active',true)`, tenant)
		exec(`UPDATE platform.organizations SET business_model='trade',industry_profile='apparel' WHERE id=$1`, tenant)
		exec(`INSERT INTO platform.telegram_integrations(id,organization_id,bot_id,name,username,token_cipher,webhook_hash,worker_hash,mode,webhook_state) VALUES($1,$2,$3,'Synthetic','synthetic',decode('01','hex'),$4,$5,'live','configured')`, id, tenant, bot, auth.Hash(secret), workerHash[:])
	}
	integrationID, otherIntegration := auth.UUID(), auth.UUID()
	register(org, integrationID, 82002601)
	register(other, otherIntegration, 82002602)
	exec(`INSERT INTO platform.customer_pilot_admission(organization_id,agent_id,channel,expires_at) VALUES($1,'customer','telegram',clock_timestamp()+interval '1 hour')`, org)
	update := telegram.Update{ID: 82002601, Message: &telegram.Message{ID: 1, From: telegram.User{ID: 700}, Chat: telegram.Chat{ID: 700, Type: "private"}, Text: "Передайте диалог сотруднику."}}
	declined := func(id string) {
		t.Helper()
		if ok, err := tg.Ingress(ctx, id, secret, update); ok || err == nil {
			t.Fatal("webhook must be unavailable outside admission")
		}
	}
	declined(integrationID)
	exec(`UPDATE platform.customer_pilot_admission SET enabled=true`)
	declined(integrationID)
	invoice, faq := auth.UUID(), auth.UUID()
	exec(`INSERT INTO platform.agent_invoices(id,organization_id,request_key,actor_id,amount,captured_at) VALUES($1,$2,$3,$4,299000,clock_timestamp())`, invoice, org, auth.UUID(), actor)
	exec(`INSERT INTO platform.agent_invoice_lines VALUES($1,$2,'CUSTOMER_SUPPORT',1,'customer',299000,clock_timestamp()-interval '1 day',clock_timestamp()+interval '1 day')`, org, invoice)
	declined(integrationID)
	exec(`INSERT INTO platform.knowledge_entries(organization_id,id,question,question_key,answer,category,status,approved_by) VALUES($1,$2,'Где офис?','где офис','Синтетический адрес','support','approved',$3)`, org, faq, actor)
	declined(otherIntegration)
	if ok, err := tg.Ingress(ctx, integrationID, "wrong", update); ok || err == nil {
		t.Fatal("incorrect webhook proof admitted")
	}
	for _, want := range []bool{true, false} {
		ok, err := tg.Ingress(ctx, integrationID, secret, update)
		if err != nil || ok != want {
			t.Fatalf("duplicate webhook: %t %v", ok, err)
		}
	}
	cap, proposed := auth.UUID(), auth.UUID()
	var claim []byte
	err := pool.QueryRow(ctx, `SELECT platform.telegram_claim($1,$2,$3,$4,1,$5,ARRAY[700]::bigint[],'live')`, cap, proposed, auth.UUID(), auth.UUID(), tg.WorkerProof()).Scan(&claim)
	if err != nil || len(claim) == 0 {
		t.Fatalf("pilot claim: %v", err)
	}
	channelTenant := catalog.Tenant{OrganizationID: org, ChannelCapability: cap}
	if scoped, err := tenancy.Begin(ctx, pool, channelTenant, true, true); err == nil {
		_ = scoped.Rollback(ctx)
		t.Fatal("pilot capability leaked to generic business operations")
	}
	tx, err := tenancy.BeginConversation(ctx, pool, channelTenant)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := knowledge.Lookup(ctx, tx, org, proposed, "Где офис?")
	if err != nil || answer.Answer == nil || *answer.Answer != "Синтетический адрес" {
		t.Fatalf("approved FAQ not visible: %v", err)
	}
	var syntheticScope bool
	if err = tx.QueryRow(ctx, `SELECT platform.telegram_scope($1,$2)`, org, proposed).Scan(&syntheticScope); err != nil || syntheticScope {
		t.Fatalf("legacy orders capability must stay closed: %t %v", syntheticScope, err)
	}
	_ = tx.Rollback(ctx)
	if tx, err = tenancy.BeginConversation(ctx, pool, catalog.Tenant{OrganizationID: other, ChannelCapability: cap}); err == nil {
		_ = tx.Rollback(ctx)
		t.Fatal("capability crossed tenant boundary")
	}
	var job telegram.Job
	if err = json.Unmarshal(claim, &job); err != nil || job.ConversationID != proposed {
		t.Fatalf("unexpected job: %v", err)
	}
	if _, err = tg.Chat.Send(ctx, channelTenant, proposed, conversations.SendInput{Text: update.Message.Text, IdempotencyKey: job.ID, RouteInbound: true}); err != nil {
		t.Fatal(err)
	}
	staff := catalog.Tenant{OrganizationID: org, Session: owner.tenant.Session}
	inbox, err := tg.Chat.InboxDetail(ctx, staff, proposed)
	var detail struct {
		Task *struct{ Status string } `json:"staff_task"`
	}
	if err != nil || json.Unmarshal(inbox, &detail) != nil || detail.Task == nil || detail.Task.Status != "pending" {
		t.Fatalf("handoff task: %s %v", inbox, err)
	}
	if _, err = tg.Chat.Get(ctx, catalog.Tenant{OrganizationID: org, Session: foreign.tenant.Session}, proposed); err == nil {
		t.Fatal("foreign staff read pilot")
	}

	// Admit the existing outbox through the real DB gate, never a network send.
	exec(`INSERT INTO platform.ai_settings(organization_id,telegram_sending_enabled) VALUES($1,true)`, org)
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	sendCap := auth.UUID()
	var outbound []byte
	if err = conn.QueryRow(ctx, `SELECT platform.telegram_claim_send($1,$2,ARRAY[700]::bigint[],'live')`, sendCap, tg.WorkerProof()).Scan(&outbound); err != nil || len(outbound) == 0 {
		t.Fatalf("pilot outbox lease: %v", err)
	}
	var sendLock *int64
	prepare := func() error {
		return conn.QueryRow(ctx, `SELECT platform.telegram_prepare_send($1,$2,'live',ARRAY[700]::bigint[])`, sendCap, tg.WorkerProof()).Scan(&sendLock)
	}
	if err = prepare(); err != nil || sendLock == nil {
		t.Fatalf("handoff notice not admitted: %v", err)
	}
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", *sendLock); err != nil {
		t.Fatal(err)
	}

	exec(`UPDATE platform.customer_pilot_admission SET enabled=false`)
	if err = prepare(); err != nil || sendLock != nil {
		t.Fatalf("withdrawn outbox lease admitted: %v", err)
	}
	declined(integrationID)
	if tx, err = tenancy.BeginConversation(ctx, pool, channelTenant); err == nil {
		_ = tx.Rollback(ctx)
		t.Fatal("withdrawn capability still usable")
	}
	if _, err = tg.Chat.Get(ctx, staff, proposed); err != nil {
		t.Fatalf("withdrawal erased staff access to history: %v", err)
	}
}
