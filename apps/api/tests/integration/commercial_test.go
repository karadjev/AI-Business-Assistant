//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agent"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agentruntime"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/catalog"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
	httpapi "github.com/karadjev/AI-Business-Assistant/apps/api/internal/http"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/db"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/migrate"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/specialists"
)

func TestCommercialAdmissionIsolated(t *testing.T) {
	if os.Getenv("ABA_TEST_COMMERCIAL38") != "1" {
		t.Skip("requires isolated commercial runner")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	dsn := testDSN(t, "ABA_TEST_MIGRATION_DATABASE_URL", "aba_migrator")
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(context.Background())
	var safe bool
	err = admin.QueryRow(ctx, `SELECT marker='aba-synthetic-isolated' AND NOT EXISTS(
		SELECT 1 FROM information_schema.tables WHERE table_schema='platform' AND table_name<>'test_safety')
		FROM platform.test_safety WHERE singleton`).Scan(&safe)
	if err != nil || !safe {
		t.Fatal("fresh isolated database required")
	}
	for _, op := range []string{"up", "down", "down", "up"} {
		if err = migrate.Run(ctx, dsn, op); err != nil {
			t.Fatal(op, err)
		}
	}
	database, err := db.Open(ctx, testDSN(t, "ABA_TEST_DATABASE_URL", "aba_app"), 8, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err = database.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	activateSyntheticLegal(t, ctx, admin)
	identity := auth.New(database.Pool, config.Auth{Origin: "http://127.0.0.1:3000", EmailKey: bytes.Repeat([]byte{78}, 32), SessionTTL: time.Hour, IdleTTL: time.Hour})
	ac, err := config.LoadAgent(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	channelConfig := config.Telegram{Enabled: true, Mode: "mock", Key: bytes.Repeat([]byte{79}, 32), Retention: 24 * time.Hour}
	wa := config.WhatsApp{Key: bytes.Repeat([]byte{80}, 32)}
	handler := httpapi.NewHandlerWithChannels(database, slog.New(slog.NewTextHandler(io.Discard, nil)), 5*time.Second, 65536, identity, ac, agent.Mock{}, channelConfig, wa)
	server := httptest.NewServer(handler)
	defer server.Close()
	owner := seedStage23Owner(t, database, admin, ctx, identity, 839)
	foreign := seedStage23Owner(t, database, admin, ctx, identity, 840)
	org := owner.tenant.OrganizationID
	type body = map[string]any
	type result struct {
		code int
		text string
	}
	requestFor := func(actor stage23Owner, organization, method, path string, payload body) result {
		raw, _ := json.Marshal(payload)
		r := httptest.NewRequest(method, "/api/v1/organizations/"+organization+path, bytes.NewReader(raw)).WithContext(ctx)
		r.Header.Set("Origin", "http://127.0.0.1:3000")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", actor.csrf)
		r.AddCookie(&http.Cookie{Name: "aba_session", Value: actor.token})
		rec := httpOverLoopback(t, server, r)
		return result{rec.Code, rec.Body.String()}
	}
	request := func(actor stage23Owner, method, path string, payload body) result {
		return requestFor(actor, org, method, path, payload)
	}
	expect := func(got result, code int, text string) {
		t.Helper()
		if got.code != code || !strings.Contains(got.text, text) {
			t.Fatalf("status=%d expected=%d body=%s", got.code, code, got.text)
		}
	}
	t.Run("unsubscribed-organizations-and-existing-plan", func(t *testing.T) {
		real, err := (organizations.Service{Pool: database.Pool}).Create(ctx, owner.tenant.Session, "Synthetic commercial org", "Europe/Moscow")
		if err != nil {
			t.Fatal(err)
		}
		state := func() result { return requestFor(owner, real.ID, "GET", "/agent-billing", nil) }
		expect(state(), 200, `"test_checkout":false`)
		expect(state(), 200, `"access_model":"unavailable"`)
		expect(requestFor(foreign, real.ID, "GET", "/agent-billing", nil), 403, "FORBIDDEN")
		expect(requestFor(owner, real.ID, "POST", "/agent-billing", body{
			"action": "invoice", "offer_version": "synthetic-v1", "request_key": auth.UUID(), "product_codes": []string{"SALES"},
		}), 403, "FORBIDDEN")
		var allowed bool
		check := func(want bool) {
			t.Helper()
			if err := admin.QueryRow(ctx, `SELECT platform.agent_billing_allowed($1,'sales',NULL,clock_timestamp())`, real.ID).Scan(&allowed); err != nil || allowed != want {
				t.Fatalf("sales admitted=%t want=%t err=%v", allowed, want, err)
			}
		}
		check(false)
		if _, err := admin.Exec(ctx, `INSERT INTO platform.commercial_subscriptions(organization_id,plan_code,status) VALUES($1,'standard','active')`, real.ID); err != nil {
			t.Fatal(err)
		}
		expect(state(), 200, `"access_model":"legacy"`)
		check(true)
		if _, err := admin.Exec(ctx, `UPDATE platform.commercial_subscriptions SET status='paused' WHERE organization_id=$1`, real.ID); err != nil {
			t.Fatal(err)
		}
		check(false)
	})
	t.Run("approved-knowledge-and-tenant-boundary", func(t *testing.T) {
		const question = "Как работает тестовый офис?"
		const response = "SYNTHETIC — тестовый офис открыт по будням."
		saved := request(owner, "POST", "/knowledge", body{"action": "save", "question": question, "answer": response, "category": "support"})
		expect(saved, 200, `"draft"`)
		var entries []struct {
			ID      string
			Version int64
		}
		if err := json.Unmarshal([]byte(saved.text), &entries); err != nil || len(entries) != 1 {
			t.Fatal("knowledge entry missing", err)
		}
		expect(request(foreign, "GET", "/knowledge", nil), 404, "NOT_FOUND")
		expect(request(foreign, "POST", "/knowledge", body{"action": "approve", "id": entries[0].ID, "version": entries[0].Version}), 404, "NOT_FOUND")
		send := func() result {
			return request(owner, "POST", "/conversations/"+owner.conversation+"/messages", body{
				"text": "КАК работает тестовый офис?!", "idempotency_key": auth.UUID(),
			})
		}
		draft := send()
		expect(draft, 200, "messages")
		if strings.Contains(draft.text, response) {
			t.Fatal("draft answer was published")
		}
		expect(request(owner, "POST", "/knowledge", body{"action": "approve", "id": entries[0].ID, "version": entries[0].Version}), 200, `"approved"`)
		expect(send(), 200, response)
		expect(request(owner, "POST", "/knowledge", body{"action": "archive", "id": entries[0].ID, "version": entries[0].Version}), 409, "VERSION_CONFLICT")
		expect(request(owner, "POST", "/knowledge", body{"action": "archive", "id": entries[0].ID, "version": entries[0].Version + 1}), 200, `"archived"`)
		var approved int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM platform.knowledge_entries WHERE organization_id=$1 AND status='approved'`, org).Scan(&approved); err != nil || approved != 0 {
			t.Fatal("archived entry still approved", err)
		}
	})
	t.Run("synthetic-installment-explicit-consent", func(t *testing.T) {
		const question = "Как передать тестовое обращение?"
		entry := request(owner, "POST", "/knowledge", body{"action": "save", "question": question, "answer": "SYNTHETIC — обращение сотруднику.", "category": "installment_demo"})
		expect(entry, 200, `"draft"`)
		var entries []struct {
			ID       string
			Category string
			Version  int64
		}
		if err := json.Unmarshal([]byte(entry.text), &entries); err != nil || len(entries) < 1 {
			t.Fatal("missing inquiry FAQ", err)
		}
		var selected string
		for _, k := range entries {
			if k.Category == "installment_demo" {
				selected = k.ID
				expect(request(owner, "POST", "/knowledge", body{"action": "approve", "id": k.ID, "version": k.Version}), 200, `"approved"`)
			}
		}
		id := auth.UUID()
		preview := request(owner, "POST", "/installment-demo", body{"action": "preview", "entry": selected, "conversation": id})
		expect(preview, 200, "SYNTHETIC — обращение сотруднику.")
		expect(request(owner, "GET", "/installment-demo", nil), 200, `"inquiries":[]`)
		expect(request(foreign, "GET", "/installment-demo", nil), 404, "NOT_FOUND")
		var result struct{ Offer string }
		if err := json.Unmarshal([]byte(preview.text), &result); err != nil || result.Offer == "" {
			t.Fatal("missing consent offer", err)
		}
		expect(request(owner, "POST", "/installment-demo", body{"action": "consent", "conversation": id, "offer": result.Offer, "accepted": false}), 422, "CONSENT_REQUIRED")
		expect(request(owner, "POST", "/installment-demo", body{"action": "consent", "conversation": id, "offer": auth.UUID(), "accepted": true}), 404, "NOT_FOUND")
		payload := body{"action": "consent", "conversation": id, "offer": result.Offer, "accepted": true}
		expect(request(owner, "POST", "/installment-demo", payload), 200, id)
		expect(request(owner, "POST", "/installment-demo", payload), 200, id)
		expect(request(owner, "GET", "/installment-demo", nil), 200, id)
		var inquiries, orders int
		if err := admin.QueryRow(ctx, `SELECT
		 (SELECT count(*) FROM platform.installment_demo_inquiries WHERE organization_id=$1 AND conversation_id=$2),
		 (SELECT count(*) FROM platform.orders WHERE organization_id=$1 AND conversation_id=$2)`, org, id).Scan(&inquiries, &orders); err != nil || inquiries != 1 || orders != 0 {
			t.Fatalf("expected one separate inquiry and no order, got %d and %d (%v)", inquiries, orders, err)
		}
		expect(request(owner, "GET", "/conversations/"+id, nil), 200, `"control_mode":"human"`)
		expect(request(owner, "POST", "/installment-demo", body{"action": "delete", "conversation": id}), 200, id)
		expect(request(owner, "GET", "/installment-demo", nil), 200, `"inquiries":[]`)
		expect(request(owner, "POST", "/installment-demo", payload), 404, "NOT_FOUND")
	})
	configure := body{"plan_code": "custom", "status": "active", "expected_version": 0, "staff_limit": 0, "agent_limit": 1, "channel_limit": 1, "task_limit": 1, "ai_monthly_cap": 10}
	expect(request(owner, "GET", "/commercial", nil), 200, `"can_edit":false`)
	expect(request(owner, "PUT", "/commercial", configure), 403, "FORBIDDEN")
	expect(request(foreign, "GET", "/commercial", nil), 403, "FORBIDDEN")
	if _, err = admin.Exec(ctx, "INSERT INTO platform.commercial_admin_grants(organization_id,user_id) VALUES($1,$2)", org, owner.tenant.Session.User.ID); err != nil {
		t.Fatal(err)
	}
	noCSRF := owner
	noCSRF.csrf = ""
	expect(request(noCSRF, "PUT", "/commercial", configure), 403, "CSRF")
	financeOnly := body{"product_codes": []string{"FINANCE"}}
	expect(request(owner, "GET", "/agent-marketplace", nil), 200, `"code":"BUSINESS_MANAGER"`)
	expect(request(owner, "POST", "/agent-marketplace", financeOnly), 200, `"monthly_total_kopecks":299000`)
	expect(request(foreign, "GET", "/agent-marketplace", nil), 403, "FORBIDDEN")
	expect(request(foreign, "POST", "/agent-marketplace", financeOnly), 403, "FORBIDDEN")
	expect(request(noCSRF, "POST", "/agent-marketplace", financeOnly), 403, "CSRF")
	expect(request(owner, "POST", "/agent-marketplace", body{"product_codes": []string{"FINANCE", "FINANCE"}}), 422, "VALIDATION_ERROR")
	expect(request(owner, "PUT", "/commercial", configure), 200, `"plan_code":"custom"`)
	expect(request(owner, "PUT", "/commercial", configure), 409, "VERSION_CONFLICT")

	invite := request(owner, "POST", "/team", body{"action": "invite", "email": foreign.tenant.Session.User.Email, "operator": true})
	expect(invite, 200, "token")
	var issued map[string]string
	if err = json.Unmarshal([]byte(invite.text), &issued); err != nil {
		t.Fatal(err)
	}
	expect(request(foreign, "POST", "/team", body{"action": "accept", "token": issued["token"]}), 429, "COMMERCIAL_LIMIT")

	task := func(agentID, action, key string) result {
		return request(owner, "POST", "/agent-tasks", body{"agent_id": agentID, "action": action, "idempotency_key": key})
	}
	type response struct {
		key string
		got result
	}
	calls := make(chan response, 2)
	for i := 0; i < 2; i++ {
		go func() { key := auth.UUID(); calls <- response{key, task("business_manager", "plan", key)} }()
	}
	first, second := <-calls, <-calls
	if first.got.code != 202 {
		first, second = second, first
	}
	expect(first.got, 202, "id")
	expect(second.got, 429, "COMMERCIAL_LIMIT")
	expect(task("business_manager", "plan", first.key), 202, first.got.text)
	configure["expected_version"] = 1
	configure["task_limit"] = 4
	expect(request(owner, "PUT", "/commercial", configure), 200, `"task_limit":4`)
	expect(task("analytics", "read", auth.UUID()), 429, "агентов")
	expect(task("business_manager", "plan", auth.UUID()), 202, "id")

	// Use the real connection APIs with synthetic credentials; no provider sends or calls.
	yes := true
	if err := identity.PrivacyAction(ctx, owner.tenant.Session, auth.PrivacyAction{Kind: "dpa", Version: "synthetic-v1", Scope: org, Accepted: &yes}); err != nil {
		t.Fatal(err)
	}
	expect(request(owner, "POST", "/integrations/telegram/connect", body{"token": "mock:839001"}), 200, "mock")
	expect(request(owner, "POST", "/integrations/whatsapp/connect", body{
		"app_id": "1893", "business_account_id": "1894", "phone_number_id": "1895", "graph_api_version": "v0.0",
		"credentials": body{"access_token": "mock:commercial-access", "app_secret": "mock:commercial-secret",
			"verify_token": "mock:commercial-verify", "allowed_users": []string{"8390"}},
	}), 429, "каналов")

	reserve := func(amount int) error {
		_, err := admin.Exec(ctx, `INSERT INTO platform.llm_reservations(id,organization_id,conversation_id,amount,input_cap,output_cap,
			attempts,rate_input,rate_output,model,day_key,month_key) VALUES(gen_random_uuid(),$1,$2,$3,1,1,1,1,1,'synthetic',
			'day:'||to_char(now() AT TIME ZONE 'UTC','YYYY-MM-DD'),'month:'||to_char(now() AT TIME ZONE 'UTC','YYYY-MM'))`, org, owner.conversation, amount)
		return err
	}
	if err = reserve(6); err != nil {
		t.Fatal(err)
	}
	if err = reserve(5); err == nil {
		t.Fatal("AI cap accepted excess reservation")
	} else if p, ok := err.(*pgconn.PgError); !ok || p.Code != "P4L01" || p.Detail != "ai" {
		t.Fatal(err)
	}
	expect(request(owner, "GET", "/commercial", nil), 200, `"ai_exposure":6`)
	// Model a specialist enqueue failing during completion, after the task has been claimed.
	// This trigger is installed only in the isolated test database.
	_, err = admin.Exec(ctx, `CREATE FUNCTION platform.test_reject_commercial_finish() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN RAISE EXCEPTION 'synthetic commercial admission' USING ERRCODE='P4L01',DETAIL='tasks'; END $$;
	CREATE TRIGGER test_reject_commercial_finish AFTER UPDATE OF status ON platform.agent_executions
	FOR EACH ROW WHEN(NEW.status='completed') EXECUTE FUNCTION platform.test_reject_commercial_finish();`)
	if err != nil {
		t.Fatal(err)
	}
	worker := agentruntime.Service{Pool: database.Pool, Key: identity.Config.RetentionKey()}
	if worked, err := worker.ProcessOne(ctx); !worked || err != nil {
		t.Fatalf("quota reached after claim: worked=%t %v", worked, err)
	}
	var terminal int
	if err = admin.QueryRow(ctx, `SELECT count(*) FROM platform.agent_tasks
	WHERE organization_id=$1 AND status='failed' AND error_code='denied'`, org).Scan(&terminal); err != nil || terminal != 1 {
		t.Fatalf("expected terminal worker denial without a retry: %d %v", terminal, err)
	}
	configure["expected_version"] = 2
	configure["status"] = "paused"
	expect(request(owner, "PUT", "/commercial", configure), 200, `"status":"paused"`)
	expect(task("business_manager", "plan", auth.UUID()), 403, "AGENT_ENTITLEMENT_REQUIRED")
	var events int
	if err = admin.QueryRow(ctx, "SELECT count(*) FROM platform.commercial_audit WHERE organization_id=$1", org).Scan(&events); err != nil || events != 3 {
		t.Fatalf("audit=%d err=%v", events, err)
	}

	if _, err := admin.Exec(ctx, `DROP TRIGGER test_reject_commercial_finish ON platform.agent_executions`); err != nil {
		t.Fatal(err)
	}
	// Use a fresh tenant so prior administrative limits cannot hide billing decisions.
	owner = seedStage23Owner(t, database, admin, ctx, identity, 841)
	org = owner.tenant.OrganizationID
	key := bytes.Repeat([]byte{92}, 32)
	capability := config.TestPaymentProof(key)
	proof := sha256.Sum256(capability)
	if _, err = admin.Exec(ctx, "INSERT INTO platform.agent_payment_simulator(proof_hash) VALUES($1)", proof[:]); err != nil {
		t.Fatal(err)
	}
	server.Close()
	server = httptest.NewServer(httpapi.WithTestPayments(handler, identity, key))
	defer server.Close()
	command := body{"action": "invoice", "offer_version": "synthetic-v1", "request_key": auth.UUID(), "product_codes": []string{"FINANCE"}}
	bill := request(owner, "POST", "/agent-billing", command)
	expect(bill, 200, `"amount":299000`)
	expect(request(owner, "POST", "/agent-billing", command), 200, bill.text)
	expect(request(foreign, "GET", "/agent-billing", nil), 403, "FORBIDDEN")
	expect(task("finance", "read", auth.UUID()), 403, "AGENT_ENTITLEMENT_REQUIRED")
	var history struct{ Invoices []struct{ ID string } }
	if err := json.Unmarshal([]byte(bill.text), &history); err != nil || len(history.Invoices) != 1 {
		t.Fatalf("invoice response invalid: %v", err)
	}
	invoice := history.Invoices[0].ID
	callback := func(event body, sign bool) result {
		raw, _ := json.Marshal(event)
		r := httptest.NewRequest("POST", "/api/v1/webhooks/test-agent-payments", bytes.NewReader(raw)).WithContext(ctx)
		if sign {
			mac := hmac.New(sha256.New, key)
			mac.Write(raw)
			r.Header.Set("X-ABA-Payment-Signature", hex.EncodeToString(mac.Sum(nil)))
		}
		rec := httpOverLoopback(t, server, r)
		return result{rec.Code, rec.Body.String()}
	}
	event := func(kind string, amount int) body {
		return body{"event_id": auth.UUID(), "kind": kind, "organization_id": org, "invoice_id": invoice, "currency": "RUB", "amount_kopecks": amount}
	}
	capture := event("capture", 299000)
	expect(callback(capture, false), 401, "INVALID_SIGNATURE")
	expect(callback(event("capture", 1), true), 422, "INVALID_BILLING_REQUEST")
	wrongOrg := event("capture", 299000)
	wrongOrg["organization_id"] = foreign.tenant.OrganizationID
	expect(callback(wrongOrg, true), 422, "INVALID_BILLING_REQUEST")
	expect(callback(event("refund", 1000), true), 200, `"applied":true`)
	expect(task("finance", "read", auth.UUID()), 403, "AGENT_ENTITLEMENT_REQUIRED")
	expect(callback(capture, true), 200, `"applied":true`)
	expect(callback(capture, true), 200, `"applied":false`)
	expect(callback(event("capture", 299000), true), 422, "INVALID_BILLING_REQUEST")
	expect(request(owner, "GET", "/agent-billing", nil), 200, "partially_refunded")
	expect(task("analytics", "read", auth.UUID()), 403, "AGENT_ENTITLEMENT_REQUIRED")
	expect(request(owner, "POST", "/agent-billing", body{"action": "renewal", "auto_renew": true}), 200, `"auto_renew":true`)
	expect(request(owner, "POST", "/agent-billing", body{"action": "renewal", "auto_renew": false}), 200, `"auto_renew":false`)
	queued := task("finance", "read", auth.UUID())
	expect(queued, 202, "id")
	expect(callback(event("refund", 298000), true), 200, `"applied":true`)
	expect(task("finance", "read", auth.UUID()), 403, "AGENT_ENTITLEMENT_REQUIRED")

	t.Log("TCP HTTP simulator: signed capture, duplicate, refund and access revocation passed")
	var cancelled int
	for attempt := 0; attempt < 4 && cancelled == 0; attempt++ {
		if _, err := worker.ProcessOne(ctx); err != nil {
			t.Fatal(err)
		}
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM platform.agent_tasks WHERE organization_id=$1 AND status='cancelled' AND error_code='denied'`, org).Scan(&cancelled); err != nil {
			t.Fatal(err)
		}
	}
	if cancelled != 1 {
		t.Fatalf("worker must cancel a queued task after refund: count=%d", cancelled)
	}
	if os.Getenv("ABA032_HTTP_BILLING_ONLY") == "1" {
		return
	}
	renewal := request(owner, "POST", "/agent-billing", body{"action": "invoice", "offer_version": "synthetic-v1", "request_key": auth.UUID(), "product_codes": []string{"FINANCE"}})
	expect(renewal, 200, "pending")
	if err := json.Unmarshal([]byte(renewal.text), &history); err != nil || len(history.Invoices) != 1 {
		t.Fatalf("renewal invoice invalid: %v", err)
	}
	if _, err := admin.Exec(ctx, `INSERT INTO platform.agent_simulator_feed(event_id,organization_id,invoice_id,kind,currency,amount)
	VALUES($1,$2,$3,'capture','RUB',299000)`, auth.UUID(), org, history.Invoices[0].ID); err != nil {
		t.Fatal(err)
	}
	if worked, err := organizations.PollTestPayment(ctx, database.Pool, capability); err != nil || !worked {
		t.Fatalf("polling did not recover payment: worked=%t err=%v", worked, err)
	}
	if worked, err := organizations.PollTestPayment(ctx, database.Pool, capability); err != nil || worked {
		t.Fatalf("polling repeated a recovered payment: worked=%t err=%v", worked, err)
	}
	expect(task("finance", "read", auth.UUID()), 202, "id")
	pilot := body{"action": "pilot_grant", "agent_id": "analytics", "expires_at": time.Now().UTC().Add(time.Hour)}
	expect(request(owner, "POST", "/agent-billing", pilot), 403, "FORBIDDEN")
	if _, err := admin.Exec(ctx, `INSERT INTO platform.commercial_admin_grants(organization_id,user_id) VALUES($1,$2)`, org, owner.tenant.Session.User.ID); err != nil {
		t.Fatal(err)
	}
	expect(request(owner, "POST", "/agent-billing", pilot), 200, `"ANALYTICS"`)
	expect(task("analytics", "read", auth.UUID()), 202, "id")
	expect(request(owner, "POST", "/agent-billing", body{"action": "pilot_revoke", "agent_id": "analytics"}), 200, `"active_products":["FINANCE"]`)
	expect(task("analytics", "read", auth.UUID()), 403, "AGENT_ENTITLEMENT_REQUIRED")
	var protected int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	WHERE n.nspname='platform' AND c.relrowsecurity AND c.relforcerowsecurity AND c.relname IN
	('agent_billing_prices','agent_invoices','agent_invoice_lines','agent_payment_events','agent_payment_simulator','agent_simulator_feed','agent_pilot_access')`).Scan(&protected); err != nil || protected != 7 {
		t.Fatalf("expected FORCE RLS on billing tables: count=%d err=%v", protected, err)
	}
	if _, err := database.Pool.Exec(ctx, `SELECT * FROM platform.agent_payment_events`); err == nil {
		t.Fatal("application role can read raw payment records")
	}
	importer := catalog.Service{Pool: database.Pool}
	raw, err := importer.UploadCSV(ctx, owner.tenant, auth.UUID(), []byte(`sku,name,price,currency,quantity
ABA-CSV,Синтетический товар,2990,RUB,2
`), "synthetic.csv")
	var csvJob struct {
		ID      string
		Version int64
		Preview catalog.ImportPreview
	}
	if err != nil || json.Unmarshal(raw, &csvJob) != nil {
		t.Fatalf("CSV upload failed: %v", err)
	}
	raw, err = importer.MapImport(ctx, owner.tenant, csvJob.ID, csvJob.Version, map[string]int{"sku": 0, "name": 1, "price": 2, "currency": 3, "quantity": 4})
	if err != nil || json.Unmarshal(raw, &csvJob) != nil || csvJob.Preview.New != 1 {
		t.Fatalf("CSV preview failed: %v", err)
	}
	if _, err := importer.ConfirmImport(ctx, foreign.tenant, csvJob.ID, csvJob.Version, true); err == nil {
		t.Fatal("foreign tenant confirmed an import")
	}
	if _, err := importer.ConfirmImport(ctx, owner.tenant, csvJob.ID, csvJob.Version, true); err != nil {
		t.Fatal(err)
	}
	var price int64
	if err := admin.QueryRow(ctx, `SELECT price_amount FROM platform.product_variants WHERE organization_id=$1 AND sku='ABA-CSV'`, org).Scan(&price); err != nil || price != 299000 {
		t.Fatalf("CSV result price=%d err=%v", price, err)
	}

	// Measure every subset against the real entitlement predicate. The paid
	// fixtures vary period expiry rather than manually granting app permissions.
	owner = seedStage23Owner(t, database, admin, ctx, identity, 842)
	org = owner.tenant.OrganizationID
	language := request(owner, "POST", "/conversations/"+owner.conversation+"/messages", body{
		"text": "КӀант 2990 ₽", "idempotency_key": auth.UUID(),
	})
	expect(language, 200, "Уточните смысл запроса на русском")
	var assistantReplies int
	if err := admin.QueryRow(ctx, "SELECT count(*) FROM platform.messages WHERE organization_id=$1 AND role='assistant'", org).Scan(&assistantReplies); err != nil || assistantReplies != 0 {
		t.Fatalf("ambiguous request reached auto-reply: %d %v", assistantReplies, err)
	}
	products := specialists.AgentMarketplace().Products
	codes := make([]string, len(products))
	for index, product := range products {
		codes[index] = product.Code
	}
	matrixInvoice := request(owner, "POST", "/agent-billing", body{"action": "invoice", "offer_version": "synthetic-v1", "request_key": auth.UUID(), "product_codes": codes})
	expect(matrixInvoice, 200, `"amount":2093000`)
	if err := json.Unmarshal([]byte(matrixInvoice.text), &history); err != nil || len(history.Invoices) != 1 {
		t.Fatalf("matrix invoice invalid: %v", err)
	}
	invoice = history.Invoices[0].ID
	expect(callback(event("capture", 2093000), true), 200, `"applied":true`)
	for mask := 0; mask < 1<<len(products); mask++ {
		active := make([]string, 0, len(products))
		for index, product := range products {
			if mask&(1<<index) != 0 {
				active = append(active, product.Code)
			}
		}
		if _, err := admin.Exec(ctx, `UPDATE platform.agent_invoice_lines SET starts_at=statement_timestamp()-interval '2 days',
		ends_at=statement_timestamp()+CASE WHEN product_code=ANY($2) THEN interval '1 day' ELSE interval '-1 day' END
		WHERE invoice_id=$1`, invoice, active); err != nil {
			t.Fatal(err)
		}
		// Read through the owner API for sample boundary masks. Bulk masks use the
		// same PostgreSQL predicate without exercising the request rate limiter.
		if mask == 0 || mask == 127 {
			expect(request(owner, "GET", "/agent-billing", nil), 200, "active_products")
		}
		var actual []string
		if err := admin.QueryRow(ctx, `SELECT coalesce(array_agg(p.product_code ORDER BY p.product_code),'{}')
		 FROM platform.agent_billing_prices p WHERE version=1
		  AND platform.agent_billing_allowed($1,p.agent_id,NULL,statement_timestamp())`, org).Scan(&actual); err != nil {
			t.Fatal(err)
		}
		slices.Sort(active)
		if !slices.Equal(actual, active) {
			t.Fatalf("product mask=%d got=%v want=%v", mask, actual, active)
		}
	}

	if _, err := admin.Exec(ctx, `UPDATE platform.agent_invoice_lines SET ends_at=statement_timestamp()-interval '1 day'
	 WHERE invoice_id=$1 AND product_code='INVENTORY'`, invoice); err != nil {
		t.Fatal(err)
	}
	if worked, err := organizations.PollTestPayment(ctx, database.Pool, capability); err != nil || worked {
		t.Fatalf("auto-renew disabled but polling did work: %t %v", worked, err)
	}
	expect(request(owner, "POST", "/agent-billing", body{"action": "renewal", "auto_renew": true}), 200, `"auto_renew":true`)
	if worked, err := organizations.PollTestPayment(ctx, database.Pool, capability); err != nil || !worked {
		t.Fatalf("auto-renew invoice missing: %t %v", worked, err)
	}
	var renewed string
	if err := admin.QueryRow(ctx, `SELECT l.product_code FROM platform.agent_invoice_lines l JOIN platform.agent_invoices i ON i.id=l.invoice_id
	 WHERE i.organization_id=$1 AND i.origin='renewal' AND i.captured_at IS NULL AND i.amount=299000`, org).Scan(&renewed); err != nil || renewed != "INVENTORY" {
		t.Fatalf("expected only expired product to renew: %s %v", renewed, err)
	}
	if worked, err := organizations.PollTestPayment(ctx, database.Pool, capability); err != nil || worked {
		t.Fatalf("auto-renew duplicated pending invoice: %t %v", worked, err)
	}
	t.Run("full-business-plan-transition", func(t *testing.T) {
		tenant := seedStage23Owner(t, database, admin, ctx, identity, 841)
		fullOrg := tenant.tenant.OrganizationID
		do := func(method, path string, payload body) result {
			return requestFor(tenant, fullOrg, method, path, payload)
		}
		expect(do("POST", "/agent-marketplace", body{"product_codes": []string{"FULL_BUSINESS"}}), 200, `"monthly_total_kopecks":1800000`)
		expect(do("POST", "/agent-marketplace", body{"product_codes": []string{"FULL_BUSINESS", "FINANCE"}}), 422, "VALIDATION_ERROR")
		expect(do("POST", "/agent-billing", body{"action": "invoice", "offer_version": "synthetic-v1", "request_key": auth.UUID(), "product_codes": []string{"FULL_BUSINESS", "FINANCE"}}), 422, "INVALID_BILLING_REQUEST")
		makeInvoice := func(code string, amount int) (string, body) {
			t.Helper()
			cmd := body{"action": "invoice", "offer_version": "synthetic-v1", "request_key": auth.UUID(), "product_codes": []string{code}}
			bill := do("POST", "/agent-billing", cmd)
			expect(bill, 200, "pending")
			var value struct {
				Invoices []struct {
					ID     string
					Amount int
				}
			}
			if err := json.Unmarshal([]byte(bill.text), &value); err != nil || len(value.Invoices) != 1 || value.Invoices[0].Amount != amount {
				t.Fatalf("invalid invoice: %s (%v)", bill.text, err)
			}
			return value.Invoices[0].ID, cmd
		}
		capture := func(id string, amount int) body {
			t.Helper()
			payment := body{"event_id": auth.UUID(), "kind": "capture", "organization_id": fullOrg, "invoice_id": id, "currency": "RUB", "amount_kopecks": amount}
			expect(callback(payment, true), 200, `"applied":true`)
			return payment
		}
		checkAgents := func(count int) {
			t.Helper()
			var allowed int
			err := admin.QueryRow(ctx, `SELECT count(*) FROM platform.agent_billing_prices p WHERE p.product_code<>'FULL_BUSINESS' AND platform.agent_billing_allowed($1,p.agent_id,NULL,clock_timestamp())`, fullOrg).Scan(&allowed)
			if err != nil || allowed != count {
				t.Fatalf("allowed agents=%d want %d: %v", allowed, count, err)
			}
		}
		expire := func(id string) {
			t.Helper()
			if _, err := admin.Exec(ctx, `UPDATE platform.agent_invoice_lines SET starts_at=statement_timestamp()-interval '2 days',ends_at=statement_timestamp()-interval '1 day' WHERE invoice_id=$1`, id); err != nil {
				t.Fatal(err)
			}
		}
		individual, _ := makeInvoice("FINANCE", 299000)
		capture(individual, 299000)
		checkAgents(1)
		expect(do("POST", "/agent-billing", body{"action": "invoice", "offer_version": "synthetic-v1", "request_key": auth.UUID(), "product_codes": []string{"FULL_BUSINESS"}}), 409, "ACTIVE_BILLING_TERM")
		expire(individual)
		full, sameRequest := makeInvoice("FULL_BUSINESS", 1800000)
		expect(do("POST", "/agent-billing", sameRequest), 200, full)
		checkAgents(0)
		payment := capture(full, 1800000)
		expect(callback(payment, true), 200, `"applied":false`)
		payment["event_id"] = auth.UUID()
		expect(callback(payment, true), 422, "INVALID_BILLING_REQUEST")
		checkAgents(7)
		queued := do("POST", "/agent-tasks", body{"agent_id": "finance", "action": "read", "idempotency_key": auth.UUID()})
		expect(queued, 202, "id")
		var parent string
		if err := admin.QueryRow(ctx, `SELECT id FROM platform.agent_tasks WHERE organization_id=$1 AND agent_id='finance'`, fullOrg).Scan(&parent); err != nil {
			t.Fatal(err)
		}
		var allowed bool
		if err := admin.QueryRow(ctx, `SELECT platform.agent_billing_allowed($1,'analytics',$2,clock_timestamp())`, fullOrg, parent).Scan(&allowed); err != nil || !allowed {
			t.Fatalf("full plan delegation denied: %v", err)
		}
		expect(do("GET", "/agent-billing", nil), 200, `"access_model":"full_business"`)
		var lines int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM platform.agent_invoice_lines WHERE invoice_id=$1 AND product_code='FULL_BUSINESS' AND ends_at=((starts_at AT TIME ZONE 'UTC')+interval '1 month') AT TIME ZONE 'UTC'`, full).Scan(&lines); err != nil || lines != 1 {
			t.Fatalf("full plan must have one term: %d %v", lines, err)
		}
		expect(do("POST", "/agent-billing", body{"action": "invoice", "offer_version": "synthetic-v1", "request_key": auth.UUID(), "product_codes": []string{"SALES"}}), 409, "ACTIVE_BILLING_TERM")
		expire(full)
		checkAgents(0)
		individual, _ = makeInvoice("SALES", 299000)
		capture(individual, 299000)
		checkAgents(1)
		expect(do("POST", "/agent-tasks", body{"agent_id": "finance", "action": "read", "idempotency_key": auth.UUID()}), 403, "AGENT_ENTITLEMENT_REQUIRED")
		if err := admin.QueryRow(ctx, `SELECT platform.agent_billing_allowed($1,'sales',$2,clock_timestamp())`, fullOrg, parent).Scan(&allowed); err != nil || allowed {
			t.Fatalf("unpaid ancestor admitted: %v", err)
		}
		expect(do("GET", "/agent-billing", nil), 200, full)
		expect(requestFor(foreign, fullOrg, "GET", "/agent-billing", nil), 403, "FORBIDDEN")
		var renew []string
		if err := admin.QueryRow(ctx, `SELECT platform.agent_renewal_products($1,clock_timestamp()+interval '2 months')`, fullOrg).Scan(&renew); err != nil || !slices.Equal(renew, []string{"SALES"}) {
			t.Fatalf("previous plan resurrected: %v %v", renew, err)
		}
	})
	t.Run("scoped-telegram-pilot", func(t *testing.T) {
		checkABA026Pilot(t, ctx, database, admin, identity, owner, foreign)
		if err := migrate.Run(ctx, dsn, "down"); err != nil {
			t.Fatal("empty MFA schema rollback", err)
		}
		if err := migrate.Run(ctx, dsn, "down"); err == nil {
			t.Fatal("rollback discarded legal receipts")
		}
		clearSyntheticLegal(t, ctx, admin)
		if err := migrate.Run(ctx, dsn, "down"); err != nil {
			t.Fatal("empty legal schema rollback", err)
		}
		if err := migrate.Run(ctx, dsn, "down"); err != nil {
			t.Fatal("empty onboarding migration should roll back to schema 49", err)
		}
		if err := migrate.Run(ctx, dsn, "down"); err != nil {
			t.Fatal("worker fix should roll back to schema 48 without changing pilot history", err)
		}
		var version int
		if err := admin.QueryRow(ctx, `SELECT version FROM platform.service_metadata WHERE singleton`).Scan(&version); err != nil || version != 48 {
			t.Fatalf("pilot rollback must start at schema 48: version=%d err=%v", version, err)
		}
		if err := migrate.Run(ctx, dsn, "down"); err == nil {
			t.Fatal("rollback must preserve pilot history")
		}
		if err := migrate.Run(ctx, dsn, "up"); err != nil {
			t.Fatal("restore latest schema before the readiness check", err)
		}
	})
	if _, err := admin.Exec(ctx, "ALTER TABLE platform.agent_invoices DISABLE ROW LEVEL SECURITY"); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(context.Background(), "ALTER TABLE platform.agent_invoices ENABLE ROW LEVEL SECURITY")
	if err := database.Ready(ctx); err == nil {
		t.Fatal("readiness accepted invoices without RLS")
	}

}
