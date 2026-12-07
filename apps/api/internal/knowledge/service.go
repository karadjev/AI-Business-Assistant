package knowledge

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/catalog"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/tenancy"
	"golang.org/x/text/unicode/norm"
)

type Service struct{ Pool *pgxpool.Pool }

type Change struct {
	Action   string `json:"action"`
	ID       string `json:"id"`
	Version  int64  `json:"version"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
	Category string `json:"category"`
}

type Context struct {
	Model, Industry  string
	EntryID          *string
	Version          *int64
	Answer, Category *string
	Auto, Review     bool
}

func Key(question string) string {
	s := strings.Join(strings.Fields(norm.NFC.String(strings.ToLower(question))), " ")
	return strings.TrimSpace(strings.TrimRight(s, "?!.,"))
}

func Lookup(ctx context.Context, tx pgx.Tx, org, conversation, question string) (Context, error) {
	var result Context
	err := tx.QueryRow(ctx, "SELECT * FROM platform.communication_context($1,$2,$3)", org, conversation, Key(question)).Scan(
		&result.Model, &result.Industry, &result.EntryID, &result.Version, &result.Answer, &result.Category, &result.Auto, &result.Review)
	if err != nil {
		return Context{}, tenancy.Error(err)
	}
	return result, nil
}

type FAQ struct{ Question, Answer string }

func Candidates(ctx context.Context, tx pgx.Tx, org, conversation, question string) ([]FAQ, error) {
	rows, err := tx.Query(ctx, "SELECT * FROM platform.communication_faq($1,$2,$3)", org, conversation, question)
	if err != nil {
		return nil, tenancy.Error(err)
	}
	entries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[FAQ])
	if err != nil {
		return nil, tenancy.Error(err)
	}
	return entries, nil
}

func (s Service) Manage(ctx context.Context, tenant catalog.Tenant, change *Change) (json.RawMessage, error) {
	tx, err := tenancy.Begin(ctx, s.Pool, tenant, false, false)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var owner bool
	if err := tx.QueryRow(ctx, "SELECT platform.has_membership($1,true)", tenant.OrganizationID).Scan(&owner); err != nil {
		return nil, tenancy.Error(err)
	}
	if !owner || tenant.ChannelCapability != "" {
		return nil, tenancy.Failure(403, "FORBIDDEN", "База знаний доступна владельцу")
	}
	if change != nil {
		if err := apply(ctx, tx, tenant.OrganizationID, *change); err != nil {
			return nil, err
		}
	}
	var entries json.RawMessage
	if err := tx.QueryRow(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(k) ORDER BY k.updated_at DESC,k.id),'[]')
		FROM (SELECT id,question,answer,category,status,version,updated_at,approved_by FROM platform.knowledge_entries
		WHERE organization_id=$1 ORDER BY updated_at DESC,id LIMIT 200) k`, tenant.OrganizationID).Scan(&entries); err != nil {
		return nil, tenancy.Error(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, tenancy.Error(err)
	}
	return entries, nil
}

func apply(ctx context.Context, tx pgx.Tx, org string, c Change) error {
	invalid := tenancy.Failure(422, "VALIDATION_ERROR", "Проверьте поля и действие записи")
	if c.Action == "save" {
		c.Question, c.Answer, c.Category = strings.TrimSpace(c.Question), strings.TrimSpace(c.Answer), strings.TrimSpace(c.Category)
		key := Key(c.Question)
		if !valid(c.Question, 300) || !valid(key, 300) || !valid(c.Answer, 850) || !valid(c.Category, 60) {
			return invalid
		}
		if c.ID == "" && c.Version == 0 {
			_, err := tx.Exec(ctx, `INSERT INTO platform.knowledge_entries(organization_id,id,question,question_key,answer,category)
				VALUES($1,$2,$3,$4,$5,$6)`, org, auth.UUID(), c.Question, key, c.Answer, c.Category)
			if err != nil {
				return tenancy.Error(err)
			}
			return nil
		}
	}
	if !organizations.ValidID(c.ID) || c.Version < 1 {
		return invalid
	}
	var state string
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT status,version FROM platform.knowledge_entries
		WHERE organization_id=$1 AND id=$2 FOR UPDATE`, org, c.ID).Scan(&state, &revision); err != nil {
		return tenancy.Error(err)
	}
	if revision != c.Version || state == "archived" || (c.Action == "approve" && state != "draft") {
		return tenancy.Failure(409, "VERSION_CONFLICT", "Запись изменилась. Обновите список")
	}
	var err error
	switch c.Action {
	case "save":
		_, err = tx.Exec(ctx, `UPDATE platform.knowledge_entries SET question=$3,question_key=$4,answer=$5,category=$6,
			status='draft',approved_by=NULL,version=version+1,updated_at=now() WHERE organization_id=$1 AND id=$2`,
			org, c.ID, c.Question, Key(c.Question), c.Answer, c.Category)
	case "approve", "archive":
		_, err = tx.Exec(ctx, `UPDATE platform.knowledge_entries SET
			status=CASE WHEN $3='approve' THEN 'approved' ELSE 'archived' END,
			approved_by=CASE WHEN $3='approve' THEN platform.current_user_id() ELSE approved_by END,
			version=version+1,updated_at=now() WHERE organization_id=$1 AND id=$2`, org, c.ID, c.Action)
	default:
		return invalid
	}
	if err != nil {
		return tenancy.Error(err)
	}
	return nil
}

func valid(s string, max int) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && !strings.ContainsRune(s, 0)
}
