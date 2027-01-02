//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
	httpapi "github.com/karadjev/AI-Business-Assistant/apps/api/internal/http"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/db"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/migrate"
)

func TestEmailCodeAndOnboarding(t *testing.T) {
	if os.Getenv("ABA_TEST_EMAIL_CODE") != "1" {
		t.Skip("requires isolated email code runner and Mailpit")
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
	if err = admin.QueryRow(ctx, `SELECT marker='aba-synthetic-isolated' AND NOT EXISTS(
		SELECT 1 FROM information_schema.tables WHERE table_schema='platform' AND table_name<>'test_safety')
		FROM platform.test_safety WHERE singleton`).Scan(&safe); err != nil || !safe {
		t.Fatal("fresh isolated DB required")
	}
	if err = migrate.Run(ctx, dsn, "up"); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(ctx, testDSN(t, "ABA_TEST_DATABASE_URL", "aba_app"), 5, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	cfg := config.Auth{Origin: "http://127.0.0.1:3000", Secure: true, EmailKey: bytes.Repeat([]byte{25}, 32),
		SMTPAddr: os.Getenv("TEST_SMTP_ADDR"), SessionTTL: time.Hour, IdleTTL: time.Hour, VerificationTTL: time.Hour,
		RegistrationLegal: config.RegistrationLegal{Version: "synthetic-v1", Terms: "https://example.test/terms", Privacy: "https://example.test/privacy"}}
	service := auth.New(database.Pool, cfg)
	handler := httpapi.NewHandler(database, slog.New(slog.NewTextHandler(io.Discard, nil)), 5*time.Second, 16384, service)
	server := httptest.NewServer(handler)
	defer server.Close()
	sink := os.Getenv("TEST_MAILPIT_URL")
	if !regexp.MustCompile(`^127\.0\.0\.1:[0-9]+$`).MatchString(cfg.SMTPAddr) ||
		!regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`).MatchString(sink) {
		t.Fatal("requires a loopback test mail sink")
	}
	client := &http.Client{Timeout: 3 * time.Second}
	mailMessage := func(email, expected string) string {
		t.Helper()
		if sent, err := service.DeliverOne(ctx); err != nil || !sent {
			t.Fatal("test mail delivery", err)
		}
		var ids struct {
			Messages []struct {
				ID string
				To []struct{ Address string }
			}
		}
		read := func(path string, result any) {
			t.Helper()
			resp, err := client.Get(sink + path)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatal("mail sink", resp.StatusCode)
			}
			if err = json.NewDecoder(resp.Body).Decode(result); err != nil {
				t.Fatal(err)
			}
		}
		read("/api/v1/messages", &ids)
		for _, message := range ids.Messages {
			if len(message.To) != 1 || message.To[0].Address != email {
				continue
			}
			var detail struct{ Text string }
			read("/api/v1/message/"+message.ID, &detail)
			if expected != "" && strings.Contains(detail.Text, expected) {
				return detail.Text
			}
			if expected == "" {
				if code := regexp.MustCompile(`\b[0-9]{6}\b`).FindString(detail.Text); code != "" {
					return code
				}
			}
		}
		t.Fatal("synthetic code missing")
		return ""
	}
	mailCode := func(email string) string { return mailMessage(email, "") }
	checkError := func(err error, code string) {
		t.Helper()
		var failure *auth.Error
		if !errors.As(err, &failure) || failure.Code != code {
			t.Fatalf("wanted %s, got %v", code, err)
		}
	}
	request := func(method, path string, body any, token, csrf, origin string) *httptest.ResponseRecorder {
		t.Helper()
		encoded, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "/api/v1/"+path, bytes.NewReader(encoded))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("Origin", origin)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-aba_session", Value: token})
		}
		return httpOverLoopback(t, server, r)
	}
	email := "new-code@example.test"
	if w := request("POST", "auth/email-code", map[string]string{"email": email}, "", "", "https://different.invalid"); w.Code != 403 {
		t.Fatal("cross-origin admitted", w.Code)
	}
	if w := request("POST", "auth/email-code", map[string]string{"email": email}, "", "", cfg.Origin); w.Code != 202 {
		t.Fatal("closed OTP response", w.Code)
	}
	var queued int
	if err := admin.QueryRow(ctx, "SELECT (SELECT count(*) FROM platform.email_outbox)+(SELECT count(*) FROM platform.email_login_challenges)").Scan(&queued); err != nil || queued != 0 {
		t.Fatal("closed registration persisted data", queued, err)
	}
	if w := request("POST", "auth/register", map[string]string{"email": email, "password": "A-valid-test-password", "display_name": "Test", "legal_version": "synthetic-v1"}, "", "", cfg.Origin); w.Code != 503 {
		t.Fatal("closed password registration", w.Code)
	}
	activateSyntheticLegal(t, ctx, admin)
	t.Run("password registration through HTTP and Mailpit", func(t *testing.T) {
		const address = "http-registration@example.test"
		const password = "Synthetic-Password-12345!"
		fields := map[string]string{"email": address, "password": password, "display_name": "Synthetic HTTP Owner",
			"legal_version": "synthetic-v1", "consent_version": "synthetic-v1"}
		if w := request("POST", "auth/register", fields, "", "", cfg.Origin); w.Code != 202 {
			t.Fatalf("register status=%d", w.Code)
		}
		message := mailMessage(address, "/verify-email#token=")
		parts := regexp.MustCompile(`/verify-email#token=([A-Za-z0-9_-]+)`).FindStringSubmatch(message)
		if len(parts) != 2 {
			t.Fatal("verification token missing from test email")
		}
		if w := request("POST", "auth/verify-email", map[string]string{"token": parts[1]}, "", "", cfg.Origin); w.Code != 204 {
			var same, tokenActive bool
			_ = admin.QueryRow(ctx, `SELECT coalesce(bool_or(v.token_hash=$2),false),coalesce(bool_or(v.consumed_at IS NULL AND v.expires_at>now()),false) FROM platform.email_verification_tokens v JOIN platform.users u ON u.id=v.user_id WHERE u.email=$1`, address, auth.Hash(parts[1])).Scan(&same, &tokenActive)
			t.Fatalf("verify status=%d token_length=%d hash_matches=%t active=%t body=%s", w.Code, len(parts[1]), same, tokenActive, w.Body.String())
		}
		w := request("POST", "auth/login", map[string]string{"email": address, "password": password}, "", "", cfg.Origin)
		if w.Code != 200 {
			t.Fatalf("login status=%d", w.Code)
		}
		cookies := func(w *httptest.ResponseRecorder) (session, csrf string) {
			t.Helper()
			for _, c := range w.Result().Cookies() {
				switch c.Name {
				case "__Host-aba_session":
					session = c.Value
				case "aba_csrf":
					csrf = c.Value
				}
			}
			if session == "" || csrf == "" {
				t.Fatal("missing HTTP session or CSRF")
			}
			return
		}
		session, csrf := cookies(w)
		if draft := request("PUT", "auth/onboarding", auth.OnboardingDraft{Description: "Synthetic HTTP Store", Status: "draft"}, session, csrf, cfg.Origin); draft.Code != 200 {
			t.Fatalf("onboarding status=%d", draft.Code)
		}
		org := request("POST", "organizations/test", map[string]string{"name": "Synthetic HTTP Store"}, session, csrf, cfg.Origin)
		var created struct{ ID string }
		if org.Code != 201 || json.Unmarshal(org.Body.Bytes(), &created) != nil || created.ID == "" {
			t.Fatalf("create test org status=%d", org.Code)
		}
		setup := request("POST", "auth/mfa", map[string]string{}, session, csrf, cfg.Origin)
		var mfa struct {
			Key      string
			Recovery []string `json:"recovery_codes"`
		}
		if setup.Code != 200 || json.Unmarshal(setup.Body.Bytes(), &mfa) != nil || mfa.Key == "" {
			t.Fatalf("MFA setup status=%d", setup.Code)
		}
		finish := request("POST", "auth/mfa", map[string]string{"code": syntheticCode(t, mfa.Key)}, session, csrf, cfg.Origin)
		if finish.Code != 200 || json.Unmarshal(finish.Body.Bytes(), &mfa) != nil || len(mfa.Recovery) == 0 {
			t.Fatalf("MFA verify status=%d", finish.Code)
		}
		w = request("POST", "auth/login", map[string]string{"email": address, "password": password, "factor": mfa.Recovery[0]}, "", "", cfg.Origin)
		if w.Code != 200 {
			t.Fatalf("MFA login status=%d", w.Code)
		}
		session, csrf = cookies(w)
		key := bytes.Repeat([]byte{92}, 32)
		proof := sha256.Sum256(config.TestPaymentProof(key))
		if _, err := admin.Exec(ctx, "INSERT INTO platform.agent_payment_simulator(proof_hash) VALUES($1)", proof[:]); err != nil {
			t.Fatal(err)
		}
		pay := httptest.NewServer(httpapi.WithTestPayments(handler, service, key))
		defer pay.Close()
		type body = map[string]any
		prefix := "/api/v1/organizations/" + created.ID
		call := func(path string, data body) *httptest.ResponseRecorder {
			raw, _ := json.Marshal(data)
			r := httptest.NewRequest("POST", prefix+path, bytes.NewReader(raw)).WithContext(ctx)
			r.AddCookie(&http.Cookie{Name: "__Host-aba_session", Value: session})
			r.Header.Set("X-CSRF-Token", csrf)
			r.Header.Set("Origin", cfg.Origin)
			r.Header.Set("Content-Type", "application/json")
			return httpOverLoopback(t, pay, r)
		}
		expect := func(w *httptest.ResponseRecorder, status int, marker string) {
			t.Helper()
			if w.Code != status || !strings.Contains(w.Body.String(), marker) {
				t.Fatalf("expected %d / %s; got %d %s", status, marker, w.Code, w.Body.String())
			}
		}
		task := func() *httptest.ResponseRecorder {
			return call("/agent-tasks", body{"agent_id": "finance", "action": "read", "idempotency_key": auth.UUID()})
		}
		order := body{"action": "invoice", "offer_version": "synthetic-v1", "request_key": auth.UUID(), "product_codes": []string{"FINANCE"}}
		invoice := call("/agent-billing", order)
		expect(invoice, 200, `"amount":299000`)
		var state struct{ Invoices []struct{ ID string } }
		if json.Unmarshal(invoice.Body.Bytes(), &state) != nil || len(state.Invoices) != 1 {
			t.Fatal("missing invoice")
		}
		expect(call("/agent-billing", order), 200, state.Invoices[0].ID)
		expect(task(), 403, "AGENT_ENTITLEMENT_REQUIRED")
		event := func(kind string) body {
			return body{"event_id": auth.UUID(), "kind": kind, "organization_id": created.ID,
				"invoice_id": state.Invoices[0].ID, "currency": "RUB", "amount_kopecks": 299000}
		}
		postEvent := func(payload body) *httptest.ResponseRecorder {
			raw, _ := json.Marshal(payload)
			r := httptest.NewRequest("POST", "/api/v1/webhooks/test-agent-payments", bytes.NewReader(raw)).WithContext(ctx)
			mac := hmac.New(sha256.New, key)
			mac.Write(raw)
			r.Header.Set("X-ABA-Payment-Signature", hex.EncodeToString(mac.Sum(nil)))
			return httpOverLoopback(t, pay, r)
		}
		capture := event("capture")
		expect(postEvent(capture), 200, `"applied":true`)
		expect(postEvent(capture), 200, `"applied":false`)
		expect(task(), 202, `"id"`)
		expect(call("/agent-billing", body{"action": "renewal", "auto_renew": true}), 200, `"auto_renew":true`)
		expect(call("/agent-billing", body{"action": "renewal", "auto_renew": false}), 200, `"auto_renew":false`)
		refund := event("refund")
		expect(postEvent(refund), 200, `"applied":true`)
		expect(postEvent(refund), 200, `"applied":false`)
		expect(task(), 403, "AGENT_ENTITLEMENT_REQUIRED")
		t.Log("TCP HTTP registration → Mailpit verification → login → onboarding → org → invoice → capture/replay → access → cancel renewal → refund/replay → access revoked")

	})
	if os.Getenv("ABA032_HTTP_REGISTRATION_ONLY") == "1" {
		return
	}
	type outcome struct {
		id  string
		err error
	}
	issued := make(chan outcome, 2)
	var group sync.WaitGroup
	for i := 0; i < 2; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			id, err := service.RequestEmailCode(ctx, email, "synthetic-v1")
			issued <- outcome{id, err}
		}()
	}
	group.Wait()
	close(issued)
	var id string
	for receipt := range issued {
		if receipt.err != nil {
			checkError(receipt.err, "RATE_LIMITED")
			continue
		}
		if id != "" {
			t.Fatal("duplicate issue")
		}
		id = receipt.id
	}
	if id == "" {
		t.Fatal("missing challenge")
	}
	code := mailCode(email)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	_, _, _, err = service.VerifyEmailCode(ctx, email, id, wrong, "synthetic-v1", "")
	checkError(err, "INVALID_EMAIL_CODE")
	_, _, _, err = service.VerifyEmailCode(ctx, email, id, code, "obsolete", "")
	checkError(err, "LEGAL_ACCEPTANCE_REQUIRED")
	confirmed := make(chan outcome, 2)
	var tokens [2]string
	for i := range tokens {
		group.Add(1)
		go func() {
			defer group.Done()
			_, token, csrf, err := service.VerifyEmailCode(ctx, email, id, code, "synthetic-v1", "")
			tokens[i] = csrf
			confirmed <- outcome{token, err}
		}()
	}
	group.Wait()
	close(confirmed)
	var token string
	for result := range confirmed {
		if result.err != nil {
			checkError(result.err, "INVALID_EMAIL_CODE")
			continue
		}
		if token != "" {
			t.Fatal("replayed challenge issued a session")
		}
		token = result.id
	}
	if token == "" {
		t.Fatal("valid code did not issue a session")
	}
	var n int
	if err = admin.QueryRow(ctx, `SELECT count(*) FROM platform.users WHERE email=$1 AND accepted_legal_at IS NOT NULL AND accepted_legal_version='synthetic-v1'`, email).Scan(&n); err != nil || n != 1 {
		t.Fatal("account or legal receipt count", n, err)
	}
	csrf := tokens[0] + tokens[1]
	for _, kind := range []string{"access", "correction", "deletion", "marketing"} {
		input := map[string]any{"kind": kind}
		if kind == "marketing" {
			input["accepted"] = true
			input["version"] = "synthetic-v1"
		}
		if w := request("POST", "auth/privacy", input, token, csrf, cfg.Origin); w.Code != 204 {
			t.Fatal("privacy action", kind, w.Code, w.Body.String())
		}
	}
	if w := request("POST", "auth/privacy", map[string]any{"kind": "marketing", "accepted": false, "version": "synthetic-v1"}, token, csrf, cfg.Origin); w.Code != 204 {
		t.Fatal("revocation", w.Code)
	}
	if w := request("POST", "auth/privacy", map[string]string{"kind": "deletion", "scope": auth.UUID()}, token, csrf, cfg.Origin); w.Code != 403 {
		t.Fatal("foreign scope", w.Code)
	}
	if _, err := database.Pool.Exec(ctx, "DELETE FROM platform.legal_events"); err == nil {
		t.Fatal("runtime can erase receipts")
	}
	if _, err := admin.Exec(ctx, "UPDATE platform.legal_editions SET address='changed'"); err == nil {
		t.Fatal("approved edition mutable")
	}

	legacyEmail := "existing-code@example.test"
	legacyPassword := "Synthetic-Existing-Password-123!"
	if _, err = admin.Exec(ctx, `INSERT INTO platform.users(id,email,password_hash,display_name,email_verified_at)
	 VALUES($1,$2,$3,'Existing',now())`, auth.UUID(), legacyEmail, auth.PasswordHash(legacyPassword)); err != nil {
		t.Fatal(err)
	}
	_, oldSession, _, err := service.Login(ctx, legacyEmail, legacyPassword, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec(ctx, "UPDATE platform.legal_activation SET owner_confirmed=false"); err != nil {
		t.Fatal(err)
	}
	legacyID, err := service.RequestEmailCode(ctx, legacyEmail)
	if err != nil {
		t.Fatal(err)
	}
	legacyCode := mailCode(legacyEmail)
	payload := map[string]string{"email": legacyEmail, "challenge": legacyID, "code": legacyCode, "legal_version": ""}
	w := request("POST", "auth/email-code/verify", payload, oldSession, "", cfg.Origin)
	if w.Code != 200 {
		t.Fatalf("existing code login %d", w.Code)
	}
	var other string
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "__Host-aba_session" && cookie.HttpOnly && cookie.Secure && cookie.SameSite == http.SameSiteLaxMode {
			other = cookie.Value
		}
	}
	if other == "" {
		t.Fatal("secure session absent")
	}
	if _, err = service.Authenticate(ctx, oldSession); err == nil {
		t.Fatal("old session survived rotation")
	}
	if _, _, _, err = service.Login(ctx, legacyEmail, legacyPassword, ""); err != nil {
		t.Fatal("existing password no longer works", err)
	}

	if _, err = admin.Exec(ctx, "UPDATE platform.legal_activation SET owner_confirmed=true"); err != nil {
		t.Fatal(err)
	}
	if w := request("GET", "auth/privacy", nil, other, "", ""); w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte("deletion")) {
		t.Fatal("privacy history leaked", w.Code)
	}
	t.Run("mfa-enrollment-recovery-and-password-reset", func(t *testing.T) {
		_, old, csrf, err := service.Login(ctx, legacyEmail, legacyPassword, "")
		if err != nil {
			t.Fatal(err)
		}
		session, err := service.Authenticate(ctx, old)
		if err != nil {
			t.Fatal(err)
		}
		org, err := (organizations.Service{Pool: database.Pool}).CreateTest(ctx, session, "MFA test")
		if err != nil {
			t.Fatal(err)
		}
		if w := request("GET", "auth/me", nil, old, "", ""); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"mfa_setup_required":true`)) {
			t.Fatal("owner enrollment required", w.Code)
		}
		for _, path := range []string{"organizations", "organizations/" + org.ID, "organizations/" + org.ID + "/team"} {
			if w := request("GET", path, nil, old, "", ""); w.Code != 403 || !bytes.Contains(w.Body.Bytes(), []byte("MFA_SETUP_REQUIRED")) {
				t.Fatal("unenrolled owner access", path, w.Code)
			}
		}
		if _, err := admin.Exec(ctx, `INSERT INTO platform.wa_operator_grants(organization_id,user_id,expires_at,assigned_by)
			SELECT $1,id,now()+interval '1 hour','control:synthetic' FROM platform.users WHERE email=$2`, org.ID, email); err != nil {
			t.Fatal(err)
		}
		if w := request("GET", "organizations/"+org.ID+"/integrations/whatsapp/operator", nil, token, "", ""); w.Code != 403 || !bytes.Contains(w.Body.Bytes(), []byte("MFA_SETUP_REQUIRED")) {
			t.Fatal("unenrolled operator access", w.Code)
		}
		if w := request("POST", "auth/mfa", map[string]string{}, old, "", cfg.Origin); w.Code != 403 {
			t.Fatal("MFA CSRF", w.Code)
		}
		if w := request("GET", "auth/mfa", nil, old, "", ""); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte("false")) {
			t.Fatal("MFA status", w.Code, w.Body.String())
		}
		key, _, err := service.EnrollMFA(ctx, session, "")
		if err != nil {
			t.Fatal(err)
		}
		secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(key)
		if err != nil {
			t.Fatal(err)
		}
		var counter [8]byte
		binary.BigEndian.PutUint64(counter[:], uint64(time.Now().Unix()/30))
		mac := hmac.New(sha1.New, secret)
		mac.Write(counter[:])
		digest := mac.Sum(nil)
		offset := digest[19] & 15
		code := fmt.Sprintf("%06d", (binary.BigEndian.Uint32(digest[offset:])&0x7fffffff)%1000000)
		w := request("POST", "auth/mfa", map[string]string{"code": code}, old, csrf, cfg.Origin)
		var receipt struct {
			Codes []string `json:"recovery_codes"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &receipt) != nil || len(receipt.Codes) != 10 {
			t.Fatal("MFA enable", w.Code)
		}
		notice := mailMessage(legacyEmail, "включена двухфакторная защита")
		if strings.Contains(notice, key) || strings.Contains(notice, code) || strings.Contains(notice, receipt.Codes[0]) {
			t.Fatal("security notice contains credentials")
		}
		_, err = service.Authenticate(ctx, old)
		checkError(err, "UNAUTHENTICATED")
		_, _, _, err = service.Login(ctx, legacyEmail, legacyPassword, "")
		checkError(err, "MFA_REQUIRED")
		_, _, _, err = service.Login(ctx, legacyEmail, legacyPassword, "", code)
		checkError(err, "INVALID_MFA")
		_, enrolled, _, err := service.Login(ctx, legacyEmail, legacyPassword, "", receipt.Codes[0])
		if err != nil {
			t.Fatal(err)
		}
		if w := request("GET", "organizations/"+org.ID, nil, enrolled, "", ""); w.Code != 200 {
			t.Fatal("enrolled owner access", w.Code)
		}
		_, _, _, err = service.Login(ctx, legacyEmail, legacyPassword, "", receipt.Codes[0])
		checkError(err, "INVALID_MFA")
		if _, err = admin.Exec(ctx, "UPDATE platform.email_login_challenges SET sent_at=now()-interval '2 minutes' WHERE id=$1", legacyID); err != nil {
			t.Fatal(err)
		}
		next, err := service.RequestEmailCode(ctx, legacyEmail)
		if err != nil {
			t.Fatal(err)
		}
		otp := mailCode(legacyEmail)
		_, _, _, err = service.VerifyEmailCode(ctx, legacyEmail, next, otp, "", "")
		checkError(err, "MFA_REQUIRED")
		_, other, _, err = service.VerifyEmailCode(ctx, legacyEmail, next, otp, "", "", receipt.Codes[1])
		if err != nil {
			t.Fatal(err)
		}
		// Password recovery rotates sessions and leaves the enrolled factor required.
		reset := auth.Token()
		if _, err = admin.Exec(ctx, `INSERT INTO platform.password_reset_tokens(id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '10 minutes')`, auth.UUID(), session.User.ID, auth.Hash(reset)); err != nil {
			t.Fatal(err)
		}
		replacement := "Synthetic-Replacement-Password-123!"
		if err = service.ResetPassword(ctx, reset, replacement); err != nil {
			t.Fatal(err)
		}
		_, err = service.Authenticate(ctx, other)
		checkError(err, "UNAUTHENTICATED")
		_, _, _, err = service.Login(ctx, legacyEmail, replacement, "")
		checkError(err, "MFA_REQUIRED")
		_, other, _, err = service.Login(ctx, legacyEmail, replacement, "", receipt.Codes[2])
		if err != nil {
			t.Fatal(err)
		}

	})

	draft := auth.OnboardingDraft{Description: "Магазин электроники", Status: "draft"}
	if w = request("PUT", "auth/onboarding", draft, token, "", cfg.Origin); w.Code != 403 {
		t.Fatal("onboarding CSRF", w.Code)
	}
	if w = request("PUT", "auth/onboarding", draft, token, csrf, cfg.Origin); w.Code != 200 {
		t.Fatal("onboarding save", w.Code, w.Body.String())
	}
	if w = request("PUT", "auth/onboarding", draft, token, csrf, cfg.Origin); w.Code != 409 {
		t.Fatal("stale draft accepted", w.Code)
	}
	if w = request("GET", "auth/onboarding", nil, other, "", ""); w.Code != 200 || bytes.Contains(w.Body.Bytes(), []byte(draft.Description)) {
		t.Fatal("another user read the draft", w.Code)
	}
	draft.Revision = 1
	draft.Status = "skipped"
	if w = request("PUT", "auth/onboarding", draft, token, csrf, cfg.Origin); w.Code != 200 {
		t.Fatal("skip", w.Code)
	}
	if w = request("GET", "auth/onboarding", nil, token, "", ""); w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(draft.Description)) {
		t.Fatal("resume", w.Code)
	}
	draft.Revision = 2
	draft.Status = "confirmed"
	draft.Profile = "electronics"
	if w = request("PUT", "auth/onboarding", draft, token, csrf, cfg.Origin); w.Code != 200 {
		t.Fatal("confirmation", w.Code)
	}

	t.Run("login-limit-notice", func(t *testing.T) {
		for _, address := range []string{legacyEmail, "unknown-notice@example.test"} {
			for attempt := 1; attempt <= 7; attempt++ {
				w := request("POST", "auth/login", map[string]string{"email": address, "password": "Synthetic-Wrong-Password-123!"}, "", "", cfg.Origin)
				want := 401
				if attempt > 5 {
					want = 429
				}
				if w.Code != want {
					t.Fatalf("login attempt %d: got %d want %d", attempt, w.Code, want)
				}
			}
		}
		mailMessage(legacyEmail, "Слишком много попыток входа")
		if sent, err := service.DeliverOne(ctx); err != nil || sent {
			t.Fatal("duplicate or unknown-recipient security notice")
		}
	})
	t.Run("legacy-unverified-password", func(t *testing.T) {
		email := "unverified-code@example.test"
		if _, err := admin.Exec(ctx, `INSERT INTO platform.users(id,email,password_hash,display_name)
		 VALUES($1,$2,$3,'Unverified')`, auth.UUID(), email, auth.PasswordHash(legacyPassword)); err != nil {
			t.Fatal(err)
		}
		id, err := service.RequestEmailCode(ctx, email, "synthetic-v1")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err = service.VerifyEmailCode(ctx, email, id, mailCode(email), "synthetic-v1", ""); err != nil {
			t.Fatal(err)
		}
		_, _, _, err = service.Login(ctx, email, legacyPassword, "")
		checkError(err, "INVALID_CREDENTIALS")
	})
	t.Run("organization-create-idempotency", func(t *testing.T) {
		session, err := service.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		orgs := organizations.Service{Pool: database.Pool}
		key := auth.UUID()
		out := make(chan outcome, 2)
		for i := 0; i < 2; i++ {
			group.Add(1)
			go func() {
				defer group.Done()
				org, e := orgs.CreateWithRequest(ctx, session, "Synthetic organization", "Europe/Moscow", key)
				out <- outcome{org.ID, e}
			}()
		}
		group.Wait()
		close(out)
		var found string
		for result := range out {
			if result.err != nil || result.id == "" || (found != "" && found != result.id) {
				t.Fatal("duplicate organization", result)
			}
			found = result.id
		}
		items, err := orgs.List(ctx, session)
		if err != nil || len(items) != 1 || items[0].ID != found {
			t.Fatal("unexpected organizations", err)
		}
		otherSession, err := service.Authenticate(ctx, other)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = orgs.Get(ctx, otherSession, found); err == nil {
			t.Fatal("foreign organization visible")
		}
		_, err = orgs.CreateWithRequest(ctx, session, "Different input", "Europe/Moscow", key)
		checkError(err, "IDEMPOTENCY_CONFLICT")
	})

	for _, mode := range []string{"expiry", "resend", "attempts"} {
		t.Run(mode, func(t *testing.T) {
			address := mode + "@example.test"
			challenge, err := service.RequestEmailCode(ctx, address, "synthetic-v1")
			if err != nil {
				t.Fatal(err)
			}
			code := mailCode(address)
			verify := func(challenge, value string) error {
				_, _, _, e := service.VerifyEmailCode(ctx, address, challenge, value, "synthetic-v1", "")
				return e
			}
			switch mode {
			case "expiry":
				_, err = admin.Exec(ctx, `UPDATE platform.email_login_challenges SET expires_at=now()-interval '1 second' WHERE id=$1`, challenge)
				if err != nil {
					t.Fatal(err)
				}
				checkError(verify(challenge, code), "INVALID_EMAIL_CODE")
			case "resend":
				if _, err = admin.Exec(ctx, `UPDATE platform.email_login_challenges SET sent_at=now()-interval '61 seconds' WHERE id=$1`, challenge); err != nil {
					t.Fatal(err)
				}
				next, err := service.RequestEmailCode(ctx, address, "synthetic-v1")
				if err != nil || next == challenge {
					t.Fatal("replacement challenge missing", err)
				}
				fresh := mailCode(address)
				checkError(verify(challenge, code), "INVALID_EMAIL_CODE")
				if err = verify(next, fresh); err != nil {
					t.Fatal(err)
				}
			case "attempts":
				wrong := "000000"
				if code == wrong {
					wrong = "111111"
				}
				for i := 0; i < 5; i++ {
					checkError(verify(challenge, wrong), "INVALID_EMAIL_CODE")
				}
				checkError(verify(challenge, code), "INVALID_EMAIL_CODE")
			}
		})
	}
	for _, version := range []int{53, 52} {
		if err = migrate.Run(ctx, dsn, "down"); err != nil {
			t.Fatal("compatible rollback must preserve account data", err)
		}
		var current int
		if err = admin.QueryRow(ctx, "SELECT version FROM platform.service_metadata WHERE singleton").Scan(&current); err != nil || current != version {
			t.Fatal("unexpected rollback schema", current, err)
		}
	}
	if err = migrate.Run(ctx, dsn, "down"); err == nil {
		t.Fatal("rollback would discard enrolled MFA")
	}
}
