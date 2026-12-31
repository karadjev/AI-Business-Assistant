//go:build integration

package integration

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"sync"
	"testing"
	"time"
)

var fixtureFactors sync.Map

func nextFixtureFactor(uid string) string {
	raw, ok := fixtureFactors.Load(uid)
	if !ok {
		return ""
	}
	codes := raw.([]string)
	if len(codes) == 0 {
		return ""
	}
	fixtureFactors.Store(uid, codes[1:])
	return codes[0]
}

func syntheticCode(t *testing.T, encoded string) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(time.Now().Unix()/30))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	digest := mac.Sum(nil)
	offset := digest[19] & 15
	code := fmt.Sprintf("%06d", (binary.BigEndian.Uint32(digest[offset:])&0x7fffffff)%1000000)

	return code
}

// Exercise the same TOTP enrollment and session rotation as a real owner.
// Fixtures are isolated accounts created with a synthetic password.
func enrollFixture(t *testing.T, ctx context.Context, identity *auth.Service, session auth.Session) (auth.Session, string, string) {
	t.Helper()
	if len(identity.Config.EmailKey) == 0 {
		identity.Config.EmailKey = make([]byte, 32)
	}
	secret, _, err := identity.EnrollMFA(ctx, session, "")
	if err != nil {
		t.Fatal(err)
	}
	_, codes, err := identity.EnrollMFA(ctx, session, syntheticCode(t, secret))
	if err != nil || len(codes) != 10 {
		t.Fatal("fixture MFA", err)
	}
	fixtureFactors.Store(session.User.ID, codes[1:])
	t.Cleanup(func() { fixtureFactors.Delete(session.User.ID) })
	_, token, csrf, err := identity.Login(ctx, session.User.Email, roleFixturePassword, "", codes[0])
	if err != nil {
		t.Fatal(err)
	}
	renewed, err := identity.Authenticate(ctx, token)
	if err != nil || renewed.User.MFASetupRequired || renewed.User.ID != session.User.ID {
		t.Fatal("owner MFA session", err)
	}
	return renewed, token, csrf
}

// Historical rollback tests run against a disposable test database only.
// Preserve the MFA migration's refusal on populated databases.
func clearFixtureFactors(t *testing.T, ctx context.Context, admin *pgx.Conn) {
	t.Helper()
	var safe bool
	if err := admin.QueryRow(ctx, `SELECT current_database()='aba_test' AND marker='aba-synthetic-isolated' FROM platform.test_safety WHERE singleton`).Scan(&safe); err != nil || !safe {
		t.Fatal("synthetic database required")
	}
	if _, err := admin.Exec(ctx, `DELETE FROM platform.account_mfa WHERE user_id IN (SELECT id FROM platform.users WHERE email LIKE '%@%.test')`); err != nil {
		t.Fatal(err)
	}
}
