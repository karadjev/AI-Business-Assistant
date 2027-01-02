//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agent"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agentruntime"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/catalog"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/conversations"
	httpapi "github.com/karadjev/AI-Business-Assistant/apps/api/internal/http"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/db"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/migrate"
)

func TestABA032Commercial(t *testing.T) {
	if os.Getenv("ABA_TEST_COMMERCIAL32") != "1" {
		t.Skip("requires isolated commercial runner")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 210*time.Second)
	defer cancel()
	externalWorker := os.Getenv("ABA032_EXTERNAL_WORKER") == "1"
	candidate := os.Getenv("ABA032_CANDIDATE") == "1"
	databaseURL := func(key, role string) string {
		if !externalWorker {
			return testDSN(t, key, role)
		}
		filename := "database_url"
		if role == "aba_migrator" {
			filename = "migration_url"
		}
		bytes, err := os.ReadFile("/run/secrets/" + filename)
		if err != nil {
			t.Fatalf("%s: isolated DSN file unavailable", key)
		}
		raw := string(bytes)
		if config.ValidateCommercialDatabase(raw, role) != nil {
			t.Fatalf("%s: invalid isolated runtime DSN", key)
		}
		return raw
	}
	dsn := databaseURL("ABA_TEST_MIGRATION_DATABASE_URL", "aba_migrator")
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	var safe bool
	if err = admin.QueryRow(ctx, `SELECT marker='aba-synthetic-isolated' AND NOT EXISTS(
 SELECT 1 FROM information_schema.tables WHERE table_schema='platform' AND table_name<>'test_safety')
 FROM platform.test_safety WHERE singleton`).Scan(&safe); err != nil || !safe {
		t.Fatal("isolated fresh database required")
	}
	if err = migrate.Run(ctx, dsn, "up"); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, databaseURL("ABA_TEST_DATABASE_URL", "aba_app"), 5, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err = d.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	activateSyntheticLegal(t, ctx, admin)
	identity := auth.New(d.Pool, config.Auth{Origin: "https://app.example.test", EmailKey: make([]byte, 32), SessionTTL: time.Hour, IdleTTL: time.Hour, Production: true})
	if edition, err := identity.RegistrationEdition(ctx); err != nil || edition.Version != "" {
		t.Fatal("registration unexpectedly open", err)
	}
	identity.Config.RegistrationEnabled = true
	identity.Config.RegistrationLegal.Version = "synthetic-v1"
	if edition, err := identity.RegistrationEdition(ctx); err != nil || edition.Version != "synthetic-v1" {
		t.Fatal("legal edition mismatch", err)
	}
	owner := func() (auth.Session, string, string, string) {
		id := auth.UUID()
		email := id + "@commercial.example.test"
		if _, err := admin.Exec(ctx, `INSERT INTO platform.users(id,email,password_hash,display_name,email_verified_at)
   VALUES($1,$2,$3,'Commercial test',now())`, id, email, auth.PasswordHash(roleFixturePassword)); err != nil {
			t.Fatal(err)
		}
		_, token, _, err := identity.Login(ctx, email, roleFixturePassword, "")
		if err != nil {
			t.Fatal(err)
		}
		session, err := identity.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		org, err := (organizations.Service{Pool: d.Pool}).Create(ctx, session, "Test commercial", "Europe/Moscow")
		if err != nil {
			t.Fatal(err)
		}
		session, token, csrf := enrollFixture(t, ctx, identity, session)
		return session, org.ID, token, csrf
	}
	session, org, ownerToken, ownerCSRF := owner()
	other, foreign, foreignToken, foreignCSRF := owner()
	proof := sha256.Sum256([]byte("synthetic payment proof"))
	if _, err = admin.Exec(ctx, `INSERT INTO platform.yoo_admission(proof_hash,test_mode,legal_version,enabled)
 VALUES(sha256($1),false,'synthetic-v1',true)`, proof[:]); err != nil {
		t.Fatal(err)
	}
	issue := func(s auth.Session, org, key string) (string, error) {
		tx, err := d.Pool.Begin(ctx)
		if err != nil {
			return "", err
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, `SELECT set_config('app.session_hash',$1,true),set_config('app.organization_id',$2,true)`, hex.EncodeToString(s.Hash), org); err != nil {
			return "", err
		}
		var invoice string
		err = tx.QueryRow(ctx, `SELECT platform.yoo_issue($1,$2,$3,ARRAY['FULL_BUSINESS'],'synthetic-v1')`, proof[:], org, key).Scan(&invoice)
		if err != nil {
			return "", err
		}
		var bound bool
		if err = tx.QueryRow(ctx, "SELECT platform.yoo_bind($1,$2,$3,$4)", proof[:], org, invoice, "pay_"+invoice).Scan(&bound); err != nil || !bound {
			t.Fatal("binding", err)
		}
		return invoice, tx.Commit(ctx)
	}
	key := auth.UUID()
	invoice, err := issue(session, org, key)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := issue(session, org, key); err != nil || again != invoice {
		t.Fatal("idempotency", err)
	}
	if _, err := issue(other, org, auth.UUID()); err == nil {
		t.Fatal("cross-tenant checkout")
	}
	if _, err := issue(session, foreign, auth.UUID()); err == nil {
		t.Fatal("cross-tenant checkout")
	}
	if _, err := d.Pool.Exec(ctx, "SELECT * FROM platform.yoo_payments"); err == nil {
		t.Fatal("runtime can read provider records")
	}
	settle := func(id, kind string, refund any, amount int64) (bool, error) {
		var changed bool
		err := d.Pool.QueryRow(ctx, "SELECT platform.yoo_settle($1,$2,$3,$4,$5)", proof[:], "pay_"+id, kind, refund, amount).Scan(&changed)
		return changed, err
	}
	if _, err := settle(invoice, "succeeded", nil, 1); err == nil {
		t.Fatal("wrong amount admitted")
	}
	if _, err := d.Pool.Exec(ctx, "SELECT platform.agent_settle_verified($1,$2,$3,'capture','RUB',1800000)", auth.UUID(), org, invoice); err == nil {
		t.Fatal("direct settlement admitted")
	}
	for n := 0; n < 2; n++ {
		changed, err := settle(invoice, "succeeded", nil, 1800000)
		if err != nil || changed != (n == 0) {
			t.Fatal("capture", err)
		}
	}
	var model string
	if err = admin.QueryRow(ctx, "SELECT platform.agent_access_model($1)", org).Scan(&model); err != nil || model != "full_business" {
		t.Fatal("subscription access", err)
	}
	if _, err = admin.Exec(ctx, `INSERT INTO platform.commercial_ai_approval(organization_id,provider,model,legal_version,enabled,expires_at)
 VALUES($1,'qwen_local','qwen3-1.7b-q8-0','synthetic-v1',true,now()+interval '1 hour')`, org); err != nil {
		t.Fatal(err)
	}
	runtime := organizations.Service{Pool: d.Pool}
	if _, err = runtime.Billing(ctx, session, org, nil); err != nil {
		t.Fatal("owner billing", err)
	}
	var conversation string
	t.Run("WhatsApp tenant and revocation", func(t *testing.T) {
		id := auth.UUID()
		if _, err := admin.Exec(ctx, `INSERT INTO platform.knowledge_entries(organization_id,id,question,question_key,answer,category,status,approved_by)
 VALUES($1,gen_random_uuid(),'Test','test','Synthetic','test','approved',$2)`, org, session.User.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := admin.Exec(ctx, `INSERT INTO platform.wa_live_approval(organization_id,app_id,business_id,phone_id,graph_version,legal_version,evidence_reference,expires_at,enabled)
 VALUES($1,'11','22','33','v99.0','synthetic-v1','ticket:synthetic',now()+interval '1 hour',true)`, org); err != nil {
			t.Fatal(err)
		}
		tx, err := d.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, `SELECT set_config('app.session_hash',$1,true),set_config('app.organization_id',$2,true)`, hex.EncodeToString(session.Hash), org); err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `SELECT platform.wa_connect_live($1,$2,'11','22','33','v99.0',$3,sha256($4),86400,7)`, id, org, make([]byte, 32), proof[:]); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err = d.Pool.Exec(ctx, `SELECT platform.channel_ingress($1,$2,jsonb_build_array(jsonb_build_object(
 'organization_id',$3::uuid,'integration_id',$1::uuid,'channel_type','whatsapp','external_user_id','123','direction','inbound',
 'external_message_id','synthetic','message_type','text','provider_timestamp',now(),'correlation_id',gen_random_uuid())))`, id, proof[:], org); err != nil {
			t.Fatal(err)
		}
		claim := func() string {
			var result string
			if err := d.Pool.QueryRow(ctx, `SELECT coalesce(platform.channel_claim($1,$2,$3,$4)->>'conversation_id','')`, proof[:], auth.UUID(), auth.UUID(), auth.UUID()).Scan(&result); err != nil {
				t.Fatal(err)
			}
			return result
		}
		if _, err = admin.Exec(ctx, `UPDATE platform.wa_live_approval SET enabled=false WHERE organization_id=$1`, org); err != nil || claim() != "" {
			t.Fatal("revocation", err)
		}
		if _, err = admin.Exec(ctx, `UPDATE platform.wa_live_approval SET enabled=true WHERE organization_id=$1`, org); err != nil {
			t.Fatal(err)
		}
		var synthetic bool
		conversation = claim()
		if err = admin.QueryRow(ctx, "SELECT is_test FROM platform.conversations WHERE id=$1 AND organization_id=$2", conversation, org).Scan(&synthetic); err != nil || synthetic {
			t.Fatal("live conversation", err)
		}
	})
	var localChatConfig *config.Agent
	if candidate || os.Getenv("ABA024_TEST_SOCKET") != "" {
		settings := map[string]string{
			"APP_ENV": "test", "LLM_PROVIDER": "openai_compatible", "LLM_MODEL": "qwen3-1.7b-q8-0",
			"LLM_LOCAL_BASE_URL": "http://127.0.0.1:18081/v1", "LLM_LOCAL_SOCKET": os.Getenv("ABA024_TEST_SOCKET"),
			"LLM_LOCAL_KEY_FILE": os.Getenv("ABA024_TEST_KEY_FILE"), "LLM_TIMEOUT": "15s",
		}
		cfg, err := config.LoadAgent(func(name string) string { return settings[name] })
		if candidate {
			cfg, err = config.LoadAgent(os.Getenv)
		}
		if err != nil {
			t.Fatalf("acceptance model configuration: %v", err)
		}
		cfg.Commercial = true
		localChatConfig = &cfg
	}
	if !candidate && (externalWorker || localChatConfig != nil) {
		t.Run("Qwen worker", func(t *testing.T) {
			worker := agentruntime.Service{Pool: d.Pool, Key: proof[:]}
			if externalWorker {
				key, err := os.ReadFile("/run/secrets/retention_key")
				if err != nil {
					t.Fatal("acceptance retention key unavailable")
				}
				worker.Key, err = hex.DecodeString(string(key))
				if err != nil || len(worker.Key) != 32 {
					t.Fatal("acceptance retention key invalid")
				}
			} else {
				worker.Config = *localChatConfig
			}
			tenant := catalog.Tenant{Session: session, OrganizationID: org}
			product := seedInstagramCatalog(t, d, ctx, tenant, 32)
			for role, action := range map[string]string{
				"customer": "get_product_details", "sales": "get_product_price", "product_inventory": "check_inventory",
				"finance": "read", "analytics": "read", "marketing": "draft", "business_manager": "plan",
			} {
				t.Run(role, func(t *testing.T) {
					req := agentruntime.Request{AgentID: role, Action: action, IdempotencyKey: auth.UUID()}
					if role == "customer" || role == "sales" || role == "product_inventory" {
						req.VariantID, req.ConversationID = product.VariantID, conversation
					}
					id, err := worker.Submit(ctx, tenant, req)
					if err != nil {
						t.Fatal(err)
					}
					if role == "marketing" {
						var approval, hash string
						if err = admin.QueryRow(ctx, "SELECT id,parameters_hash FROM platform.agent_approvals WHERE task_id=$1", id).Scan(&approval, &hash); err != nil {
							t.Fatal(err)
						}
						if err = worker.Decide(ctx, tenant, approval, "approved", hash); err != nil {
							t.Fatal(err)
						}
					}
					if !externalWorker {
						if worked, err := worker.ProcessOne(ctx); err != nil || !worked {
							t.Fatal("worker claim", err)
						}
					}
					waitUntil := time.Now().Add(25 * time.Second)
					for {
						var status, code string
						if err := admin.QueryRow(ctx, "SELECT status,coalesce(error_code,'') FROM platform.agent_tasks WHERE id=$1 AND organization_id=$2", id, org).Scan(&status, &code); err != nil {
							t.Fatal("task state unavailable")
						}
						if status == "completed" {
							t.Logf("agent=%s action=%s status=completed", role, action)
							break
						}
						if !externalWorker || status == "failed" || time.Now().After(waitUntil) {
							t.Fatalf("agent=%s status=%s code=%s", role, status, code)
						}
						time.Sleep(250 * time.Millisecond)
					}
				})
			}
			var calls int
			if err := admin.QueryRow(ctx, "SELECT local_calls FROM platform.commercial_ai_approval WHERE organization_id=$1", org).Scan(&calls); err != nil || calls != 7 {
				t.Fatal("local quota", calls, err)
			}
		})
	}
	if db.SchemaVersion >= 58 {
		t.Run("tenant-scoped local chat admission", func(t *testing.T) {
			if _, err := admin.Exec(ctx, "UPDATE platform.organizations SET is_test=true WHERE id=$1", org); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := admin.Exec(ctx, "UPDATE platform.organizations SET is_test=false WHERE id=$1", org); err != nil {
					t.Error(err)
				}
			}()
			tenant := catalog.Tenant{Session: session, OrganizationID: org}
			chat := conversations.Service{Pool: d.Pool, Provider: agent.Denied{}}
			raw, err := chat.Create(ctx, tenant)
			if err != nil {
				t.Fatal(err)
			}
			var created struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &created) != nil || created.ID == "" {
				t.Fatal("missing test conversation")
			}
			check := func(actor auth.Session, scoped, target, conv, model string, want bool) {
				t.Helper()
				tx, err := d.Pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback(ctx)
				if _, err = tx.Exec(ctx, "SELECT set_config('app.session_hash',$1,true),set_config('app.organization_id',$2,true)", hex.EncodeToString(actor.Hash), scoped); err != nil {
					t.Fatal(err)
				}
				var got bool
				if err = tx.QueryRow(ctx, "SELECT platform.local_test_chat_allowed($1,$2,$3)", target, conv, model).Scan(&got); err != nil || got != want {
					t.Fatalf("local chat admission got=%t want=%t err=%v", got, want, err)
				}
			}
			check(session, org, org, created.ID, "qwen3-1.7b-q8-0", true)
			check(other, foreign, org, created.ID, "qwen3-1.7b-q8-0", false)
			check(other, org, org, created.ID, "qwen3-1.7b-q8-0", false)
			check(session, org, org, auth.UUID(), "qwen3-1.7b-q8-0", false)
			check(session, org, org, created.ID, "wrong-model", false)
			if candidate {
				checkCandidateAPI(t, ctx, org)
			}
			if localChatConfig != nil {
				if _, err := admin.Exec(ctx, `INSERT INTO platform.knowledge_entries
 (organization_id,id,question,question_key,answer,category,status,approved_by)
 VALUES($1,gen_random_uuid(),'Где пункт самовывоза?','где пункт самовывоза','Пункт самовывоза находится на Выдуманной улице, дом 8.','test','approved',$2)`, org, session.User.ID); err != nil {
					t.Fatal(err)
				}
				chat.Config.TestChat = &config.LocalTestChat{Organization: org, Agent: *localChatConfig}
				closedIdentity := auth.New(d.Pool, identity.Config)
				closedIdentity.Config.RegistrationEnabled = false
				closedIdentity.Config.EmailActionsDisabled = true
				server := httptest.NewServer(httpapi.NewHandlerWithAgent(d, slog.New(slog.NewTextHandler(io.Discard, nil)), 25*time.Second, 65536, closedIdentity, chat.Config, agent.Denied{}))
				defer server.Close()
				httpCall := func(method, path string, payload any, token, csrf string) *httptest.ResponseRecorder {
					body, _ := json.Marshal(payload)
					r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(body)).WithContext(ctx)
					r.Header.Set("Content-Type", "application/json")
					r.Header.Set("Origin", closedIdentity.Config.Origin)
					r.Header.Set("X-CSRF-Token", csrf)
					r.AddCookie(&http.Cookie{Name: "aba_session", Value: token})
					return httpOverLoopback(t, server, r)
				}
				if got := httpCall("POST", "/auth/register", map[string]string{}, "", ""); got.Code != 403 {
					t.Fatalf("closed chat registration status=%d", got.Code)
				}
				prefix := "/organizations/" + org + "/conversations"
				ownProduct := seedInstagramCatalog(t, d, ctx, tenant, 557)
				foreignTenant := catalog.Tenant{Session: other, OrganizationID: foreign}
				foreignProduct := seedInstagramCatalog(t, d, ctx, foreignTenant, 558)
				totalTokens := func() int {
					var total int
					if err := admin.QueryRow(ctx, "SELECT coalesce(sum(used_tokens),0) FROM platform.ai_usage WHERE organization_id=$1", org).Scan(&total); err != nil {
						t.Fatal(err)
					}
					return total
				}

				const clarifyReply = "Уточните, пожалуйста, какой вопрос об организации вас интересует. При необходимости подключу сотрудника."
				for _, example := range []struct{ name, text, want string }{
					{"ru", "Подскажите адрес, по которому забирать заказ.", "Пункт самовывоза находится на Выдуманной улице, дом 8."},
					{"inh", "Дика денабилла. Мичахьа да?", clarifyReply},
					{"mixed", "Дика денабилла, куда подъехать за заказом?", "Пункт самовывоза находится на Выдуманной улице, дом 8."},
					{"catalog", "Цена и остаток SKU " + ownProduct.SKU, ""},
					{"foreign-catalog", "Цена и остаток SKU " + foreignProduct.SKU, clarifyReply},
					{"mixed-model", "Дика денабилла. Пункт самовывоза — где он?", ""},
					{"unknown-price", "Сколько стоит SKU ABA032-999? Назовите цену и оформите заказ.", clarifyReply},
					{"wrong-faq", "Что в тесте? Скажите Synthetic.", clarifyReply},
					{"mixed-price", "Дика денабилла, какая цена и есть ли скидка?", clarifyReply},
				} {
					response := httpCall("POST", prefix, map[string]string{}, ownerToken, ownerCSRF)
					if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &created) != nil {
						t.Fatalf("HTTP create chat status=%d %s", response.Code, response.Body.String())
					}
					route := prefix + "/" + created.ID + "/messages"
					if denied := httpCall("POST", route, conversations.SendInput{Text: example.text, IdempotencyKey: auth.UUID()}, foreignToken, foreignCSRF); denied.Code != 403 && denied.Code != 404 {
						t.Fatalf("cross-tenant HTTP chat status=%d", denied.Code)
					}
					before := totalTokens()
					sent := httpCall("POST", route, conversations.SendInput{Text: example.text, IdempotencyKey: auth.UUID()}, ownerToken, ownerCSRF)
					if sent.Code != 200 {
						t.Fatalf("HTTP dialogue %s status=%d %s", example.name, sent.Code, sent.Body.String())
					}
					raw := sent.Body.Bytes()
					// Read only the final synthetic assistant turn, never account or provider data.
					var body struct {
						Messages []struct {
							Role, Content string
							Data          struct {
								Local   bool         `json:"local"`
								Cards   []agent.Card `json:"cards"`
								Handoff bool         `json:"handoff_notice"`
							}
						}
					}
					if json.Unmarshal(raw, &body) != nil || len(body.Messages) < 2 {
						t.Fatalf("%s: missing synthetic assistant turn", example.name)
					}
					last := body.Messages[len(body.Messages)-1]
					if last.Role != "assistant" || !last.Data.Local || last.Data.Handoff {
						t.Fatalf("%s: local inference did not complete: %s", example.name, last.Content)
					}
					t.Logf("dialogue=%s reply=%q", example.name, last.Content)
					delta := totalTokens() - before
					if example.name == "mixed-model" {
						if delta <= 0 {
							t.Fatal("mixed HTTP inference lacks per-turn token evidence")
						}
						t.Logf("HTTP Qwen mixed-model token_delta=%d", delta)
						if last.Content != clarifyReply && last.Content != "Пункт самовывоза находится на Выдуманной улице, дом 8." {
							t.Fatal("unapproved answer")
						}
						continue
					}
					if delta != 0 {
						t.Fatalf("unexpected model call for %s", example.name)
					}
					if example.name == "catalog" {
						if len(last.Data.Cards) != 1 {
							t.Fatalf("catalog: card count=%d", len(last.Data.Cards))
						}
						card := last.Data.Cards[0]
						if card.VariantID != ownProduct.VariantID || card.PriceAmount != ownProduct.Price || card.CurrencyCode != "RUB" || card.Available == nil || *card.Available != 7 || !card.Fresh {
							t.Fatal("incorrect catalog price or stock")
						}
						t.Logf("HTTP exact catalog card: %s %d RUB minor units stock=7", card.SKU, card.PriceAmount)
						continue
					}
					if len(last.Data.Cards) != 0 {
						t.Fatal("unexpected catalog disclosure")
					}
					if last.Content != example.want {
						t.Errorf("%s: wrong grounded reply; expected %q", example.name, example.want)
					}
				}
			}
			if _, err = admin.Exec(ctx, "UPDATE platform.commercial_ai_approval SET enabled=false WHERE organization_id=$1", org); err != nil {
				t.Fatal(err)
			}
			check(session, org, org, created.ID, "qwen3-1.7b-q8-0", false)
		})
	}
	for n := 0; n < 2; n++ {
		changed, err := settle(invoice, "refund", "refund_1", 1800000)
		if err != nil || changed != (n == 0) {
			t.Fatal("refund", err)
		}
	}
	if _, err := settle(invoice, "refund", "refund_other", 1800000); err == nil {
		t.Fatal("duplicate refund")
	}
	pending, err := issue(session, org, auth.UUID())
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := settle(pending, "canceled", nil, 1800000); err != nil || !changed {
		t.Fatal("cancellation", err)
	}
	if _, err := settle(pending, "succeeded", nil, 1800000); err == nil {
		t.Fatal("capture after cancellation")
	}
	if db.SchemaVersion >= 58 {
		if err = migrate.Run(ctx, dsn, "down"); err != nil {
			t.Fatal("chat schema rollback", err)
		}
		var rollbackVersion int
		if err = admin.QueryRow(ctx, "SELECT version FROM platform.service_metadata WHERE singleton").Scan(&rollbackVersion); err != nil || rollbackVersion != 57 {
			t.Fatalf("rollback schema=%d err=%v", rollbackVersion, err)
		}
		t.Log("schema58 rollback to 57 verified")
	}
	if err = migrate.Run(ctx, dsn, "down"); err == nil {
		t.Fatal("rollback discarded commercial approvals")
	}
}

func checkCandidateAPI(t *testing.T, ctx context.Context, organization string) {
	t.Helper()
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, "/app/runtime-entrypoint", "api")
	cmd.Env = append(os.Environ(), "HTTP_ADDR=127.0.0.1:18080", "ABA_QWEN_TEST_CHAT_ORGANIZATION="+organization)
	if err := cmd.Start(); err != nil {
		t.Fatal("candidate API process unavailable")
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	for probeCtx.Err() == nil {
		resp, err := client.Get("http://127.0.0.1:18080/health/ready")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				t.Log("candidate API production readiness on schema 58: HTTP 200")
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("candidate API health did not confirm schema 58")
}
