//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agent"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agentruntime"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/catalog"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/conversations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/orders"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/db"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/servicebooking"
)

func seedAuditRLSFixtures(t *testing.T, d *db.Database, admin *pgx.Conn, ctx context.Context, tenant catalog.Tenant, conversation string) string {
	t.Helper()
	variant := seedInstagramCatalog(t, d, ctx, tenant, 505).VariantID
	seedAuditServiceWork(t, d, admin, ctx, tenant)
	org, actor := tenant.OrganizationID, tenant.Session.User.ID
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, statement, append([]any{pgx.QueryExecModeSimpleProtocol, org}, args...)...); err != nil {
			t.Fatalf("seed synthetic RLS rows: %v", err)
		}
	}

	// Use a real message so the consent trigger supplies the source and hash.
	exec(`INSERT INTO platform.messages(id,organization_id,conversation_id,role,content,client_key)
		VALUES(gen_random_uuid(),$1,$2,'customer','согласен получать предложения по услугам',gen_random_uuid())`, conversation)
	exec(`INSERT INTO platform.team_invites(organization_id,email,token_hash,can_manage_orders,created_by)
		VALUES($1,'audit-invite@example.test',sha256(uuid_send(gen_random_uuid())),true,$2);
		INSERT INTO platform.team_audit(organization_id,actor_id,action) VALUES($1,$2,'invite.created')`, actor)
	exec(`WITH task AS (
		INSERT INTO platform.agent_tasks(id,organization_id,initiator,agent_id,correlation_id,conversation_id,action,variant_id,idempotency_key,worker_hash,status,deadline)
		VALUES(gen_random_uuid(),$1,$2,'customer',gen_random_uuid(),$3,'get_product_price',$4,gen_random_uuid(),
			sha256(uuid_send(gen_random_uuid())),'completed',now()+interval '1 hour') RETURNING id
	)
	INSERT INTO platform.inbox_reply_drafts(organization_id,conversation_id,task_id,body,expires_at)
	SELECT $1,$3,id,'Synthetic inbox reply',now()+interval '1 hour' FROM task`, actor, conversation, variant)

	request, report, customer := auth.UUID(), auth.UUID(), auth.UUID()
	exec(`INSERT INTO platform.workshop_admissions(organization_id) VALUES($1);
		INSERT INTO platform.workshop_customers(id,organization_id,name) VALUES($4,$1,'Synthetic workshop customer');
		INSERT INTO platform.agent_tasks(id,organization_id,initiator,agent_id,correlation_id,action,idempotency_key,worker_hash,status,deadline)
		VALUES($3,$1,$2,'product_inventory',$3,'workshop_inspect',gen_random_uuid(),sha256(uuid_send(gen_random_uuid())),
			'completed',now()+interval '1 hour');
		INSERT INTO platform.workshop_requests(id,organization_id,customer_id,variant_id,quantity,vehicle,service)
		VALUES($3,$1,$4,$5,1,'Synthetic vehicle','Synthetic inspection');
		INSERT INTO platform.agent_tasks(id,organization_id,initiator,agent_id,parent_id,correlation_id,action,idempotency_key,worker_hash,status,deadline,delegation_input)
		VALUES($6,$1,$2,'business_manager',$3,$3,'delegate_workshop_finance',gen_random_uuid(),
			sha256(uuid_send(gen_random_uuid())),'completed',now()+interval '1 hour','{}');
		INSERT INTO platform.workshop_financials(organization_id,request_id,report_task_id,service_minor,part_cost_minor,recorded_by)
		VALUES($1,$3,$6,10000,5000,$2);
		INSERT INTO platform.workshop_manager_turns(organization_id,actor_id,id,body,reply,request_hint,task_id)
		VALUES($1,$2,gen_random_uuid(),'Synthetic request','Synthetic reply',$3,$3)`, actor, request, customer, variant, report)

	activateSyntheticLegal(t, ctx, admin)
	invoice, payment := auth.UUID(), auth.UUID()
	exec(`INSERT INTO platform.commercial_admin_grants(organization_id,user_id) VALUES($1,$2);
		INSERT INTO platform.commercial_subscriptions(organization_id,plan_code,status,agent_billing) VALUES($1,'pilot','active',true);
		INSERT INTO platform.commercial_audit(organization_id,actor_id,new_settings)
		VALUES($1,$2,'{"plan_code":"pilot","status":"active"}');
		INSERT INTO platform.agent_invoices(id,organization_id,request_key,actor_id,amount,captured_at)
		VALUES($3,$1,gen_random_uuid(),$2,299000,now());
		INSERT INTO platform.yoo_payments(organization_id,invoice_id) VALUES($1,$3);
 INSERT INTO platform.wa_live_approval(organization_id,app_id,business_id,phone_id,graph_version,legal_version,evidence_reference,expires_at)
 VALUES($1,'1','2','3','v99.0','synthetic-v1','ticket:fixture001',now()-interval '1 hour');
 INSERT INTO platform.commercial_ai_approval(organization_id,provider,model,legal_version,expires_at)
 VALUES($1,'qwen_local','synthetic','synthetic-v1',now()-interval '1 hour');
 INSERT INTO platform.agent_invoice_lines(organization_id,invoice_id,product_code,price_version,agent_id,amount,starts_at,ends_at)
		VALUES($1,$3,'CUSTOMER_SUPPORT',1,'customer',299000,now(),now()+interval '30 days');
		INSERT INTO platform.agent_payment_events(event_id,organization_id,invoice_id,kind,amount,currency)
		VALUES($4,$1,$3,'capture',299000,'RUB');
		INSERT INTO platform.agent_simulator_feed(event_id,organization_id,invoice_id,kind,currency,amount,processed_at)
		VALUES($4,$1,$3,'capture','RUB',299000,now());
		INSERT INTO platform.agent_pilot_access(organization_id,agent_id,expires_at)
		VALUES($1,'sales',now()+interval '1 day')`, actor, invoice, payment)
	exec(`WITH entry AS (
		INSERT INTO platform.knowledge_entries(organization_id,id,question,question_key,answer,category,status,approved_by)
		VALUES($1,gen_random_uuid(),'Test FAQ?','test faq','Synthetic audit answer','installment_demo','approved',$2)
		RETURNING id,version
	)
	INSERT INTO platform.installment_demo_inquiries(organization_id,conversation_id,knowledge_id,knowledge_version)
	SELECT $1,$3,id,version FROM entry`, actor, conversation)
	return report
}

func seedAuditServiceWork(t *testing.T, d *db.Database, admin *pgx.Conn, ctx context.Context, tenant catalog.Tenant) {
	t.Helper()
	profiles := agentruntime.Service{Pool: d.Pool}
	if err := profiles.UpdateProfile(ctx, tenant, "hybrid", "mixed_nonfood", 1); err != nil {
		t.Fatal(err)
	}
	booking := servicebooking.Service{Pool: d.Pool}
	resource, err := booking.SaveResource(ctx, tenant, servicebooking.Resource{Name: "Synthetic audit staff", Kind: "staff", Capacity: 1, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	offering, err := booking.SaveOffering(ctx, tenant, servicebooking.Offering{
		Name: "Synthetic audit service", Status: "active", PriceModel: "on_request", PriceState: "unknown",
		Currency: "RUB", MinMinutes: 30, MaxMinutes: 60, Timezone: "UTC", ResourceIDs: []string{resource.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Truncate(24 * time.Hour).Add(48 * time.Hour)
	for _, layer := range []string{"business", "offering", "shift"} {
		if _, err = booking.SaveWindow(ctx, tenant, servicebooking.Window{
			OfferingID: offering.ID, ResourceID: resource.ID, Layer: layer, StartsAt: base, EndsAt: base.Add(24 * time.Hour), Timezone: "UTC",
		}); err != nil {
			t.Fatal(err)
		}
	}
	offerings, err := booking.Search(ctx, tenant, offering.Name, 1)
	if err != nil || len(offerings) != 1 {
		t.Fatalf("audit service offering: %v", err)
	}
	selection := servicebooking.Selection{
		OfferingID: offering.ID, OfferingRevision: offerings[0].Revision, StartsAt: base.Add(time.Hour),
		EndsAt: base.Add(2 * time.Hour), Timezone: "UTC", Units: 1,
	}
	chat := conversations.Service{Pool: d.Pool, Provider: agent.Mock{}}
	raw, err := chat.Create(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	var conversation struct{ ID string }
	if err = json.Unmarshal(raw, &conversation); err != nil || conversation.ID == "" {
		t.Fatalf("audit service conversation: %v", err)
	}
	service := orders.Service{Pool: d.Pool}
	raw, err = service.PrepareIntake(ctx, tenant, orders.Intake{
		ConversationID: conversation.ID, IdempotencyKey: auth.UUID(), Kind: "service_booking",
		Details: orders.IntakeDetails{Selection: &selection},
	})
	if err != nil {
		t.Fatal(err)
	}
	var order struct {
		ID      string
		Version int64
	}
	if err = json.Unmarshal(raw, &order); err != nil || order.ID == "" {
		t.Fatalf("audit service order: %v", err)
	}
	if _, err = service.Change(ctx, tenant, order.ID, "confirm", stage26Command(order.Version)); err != nil {
		t.Fatal(err)
	}
	if _, err = service.AssignService(ctx, tenant, orders.StaffAssignment{
		OrderID: order.ID, ResourceID: resource.ID, UserID: tenant.Session.User.ID,
	}); err != nil {
		t.Fatal(err)
	}
	// Seed historical completion for the policy probe. Booking dates and
	// allocations are immutable after confirmation.
	if _, err = admin.Exec(ctx, `
		UPDATE platform.orders SET status='completed',version=version+1
		WHERE organization_id=$1 AND id=$2 AND status='confirmed'
	`, tenant.OrganizationID, order.ID); err != nil {
		t.Fatal(err)
	}
	cost := int64(5000)
	if _, err = service.RecordServiceReceipt(ctx, tenant, orders.ServiceReceipt{
		OrderID: order.ID, ReceivedMinor: 10000, CostMinor: &cost,
	}); err != nil {
		t.Fatal(err)
	}
}

func cleanupAuditRLSFixtures(t *testing.T, admin *pgx.Conn, org, report string) {
	defer clearSyntheticLegal(t, context.Background(), admin)
	t.Helper()
	// The subsequent rollback rehearsal must reach the preexisting migration
	// boundary. Only remove records from the dedicated synthetic audit tenant.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := admin.Exec(ctx, `
		DELETE FROM platform.installment_demo_inquiries WHERE organization_id=$1;
		DELETE FROM platform.knowledge_entries WHERE organization_id=$1;
		DELETE FROM platform.agent_simulator_feed WHERE organization_id=$1;
		DELETE FROM platform.agent_payment_events WHERE organization_id=$1;
		DELETE FROM platform.agent_invoice_lines WHERE organization_id=$1;
		DELETE FROM platform.yoo_payments WHERE organization_id=$1;
 DELETE FROM platform.agent_invoices WHERE organization_id=$1;
		DELETE FROM platform.agent_pilot_access WHERE organization_id=$1;
		DELETE FROM platform.commercial_audit WHERE organization_id=$1;
		DELETE FROM platform.commercial_subscriptions WHERE organization_id=$1;
		DELETE FROM platform.commercial_admin_grants WHERE organization_id=$1;
		DELETE FROM platform.customer_consent_events WHERE organization_id=$1;
		DELETE FROM platform.service_receipts WHERE organization_id=$1;
		DELETE FROM platform.service_assignments WHERE organization_id=$1;
		DELETE FROM platform.service_staff_resources WHERE organization_id=$1;
		DELETE FROM platform.team_audit WHERE organization_id=$1;
		DELETE FROM platform.team_invites WHERE organization_id=$1;
		DELETE FROM platform.inbox_reply_drafts WHERE organization_id=$1;
		DELETE FROM platform.workshop_manager_turns WHERE organization_id=$1;
		DELETE FROM platform.workshop_financials WHERE organization_id=$1;
		DELETE FROM platform.workshop_requests WHERE organization_id=$1;
		DELETE FROM platform.agent_tasks WHERE organization_id=$1 AND (
			(id=$2 AND action='delegate_workshop_finance') OR
			(action='workshop_inspect' AND id=(SELECT parent_id FROM platform.agent_tasks
				WHERE organization_id=$1 AND id=$2 AND action='delegate_workshop_finance')));
		DELETE FROM platform.workshop_customers WHERE organization_id=$1;
		DELETE FROM platform.workshop_admissions WHERE organization_id=$1
	`, pgx.QueryExecModeSimpleProtocol, org, report)
	if err != nil {
		t.Errorf("clean synthetic RLS rows before rollback rehearsal: %v", err)
	}
}
