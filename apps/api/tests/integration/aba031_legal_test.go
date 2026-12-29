//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/db"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/migrate"
)

func TestABA031Legal(t *testing.T) {
	if os.Getenv("ABA_TEST_LEGAL031") != "1" {
		t.Skip("requires isolated database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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
		t.Fatal("fresh synthetic database required")
	}
	if err = migrate.Run(ctx, dsn, "up"); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(ctx, testDSN(t, "ABA_TEST_DATABASE_URL", "aba_app"), 4, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	svc := auth.New(d.Pool, config.Auth{})
	activateSyntheticLegal(t, ctx, admin)
	if err = migrate.Run(ctx, dsn, "down"); err != nil {
		t.Fatal("old edition rollback", err)
	}
	if err = migrate.Run(ctx, dsn, "up"); err != nil {
		t.Fatal(err)
	}
	var status string
	if err = admin.QueryRow(ctx, "SELECT seller_status FROM platform.legal_editions WHERE version='synthetic-v1'").Scan(&status); err != nil || status != "ip" {
		t.Fatal("legacy status", err)
	}
	const insert = `INSERT INTO platform.legal_editions(version,effective_at,operator_name,proprietor,inn,ogrnip,address,contact,privacy_contact,consent_required,documents,seller_status)
 SELECT 'synthetic-npd',now(),operator_name,proprietor,inn,$1,address,contact,privacy_contact,consent_required,documents,$2 FROM platform.legal_editions WHERE version='synthetic-v1'`
	for _, invalid := range []struct {
		number any
		status string
	}{{nil, "ip"}, {"000000000000000", "self_employed"}, {nil, "unknown"}} {
		if _, err = admin.Exec(ctx, insert, invalid.number, invalid.status); err == nil {
			t.Fatal("invalid seller accepted")
		}
	}
	if _, err = admin.Exec(ctx, insert, nil, "self_employed"); err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec(ctx, "UPDATE platform.legal_activation SET version='synthetic-npd',owner_confirmed=false"); err != nil {
		t.Fatal(err)
	}
	if edition, err := auth.CurrentEdition(ctx, d.Pool); err != nil || edition.Version != "" {
		t.Fatal("unconfirmed edition exposed")
	}
	if _, err = svc.LegalDocument(ctx, "offer", "synthetic-npd"); err == nil {
		t.Fatal("unconfirmed offer exposed")
	}
	if _, err = admin.Exec(ctx, "UPDATE platform.legal_activation SET owner_confirmed=true"); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"terms", "offer"} {
		raw, err := svc.LegalDocument(ctx, kind, "")
		var doc struct {
			Status  string  `json:"seller_status"`
			OGRNIP  *string `json:"ogrnip"`
			Version string  `json:"version"`
		}
		if err != nil || json.Unmarshal(raw, &doc) != nil || doc.Status != "self_employed" || doc.OGRNIP != nil || doc.Version != "synthetic-npd" {
			t.Fatal("public legal status", err)
		}
	}
	if err = migrate.Run(ctx, dsn, "down"); err == nil {
		t.Fatal("unsafe rollback admitted")
	}
	if err = d.Ready(ctx); err != nil {
		t.Fatal("failed rollback changed schema", err)
	}
}
