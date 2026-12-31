package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type legalReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}
type Edition struct {
	Version         string `json:"version"`
	ConsentRequired bool   `json:"consent_required"`
	Terms           string `json:"terms"`
	Privacy         string `json:"privacy"`
}

func CurrentEdition(ctx context.Context, db legalReader) (Edition, error) {
	var e Edition
	err := db.QueryRow(ctx, "SELECT version,consent_required FROM platform.active_legal").Scan(&e.Version, &e.ConsentRequired)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, nil
	}
	if err != nil {
		return e, Unavailable()
	}
	e.Terms = "/legal/terms?v=" + e.Version
	e.Privacy = "/legal/privacy?v=" + e.Version
	return e, nil
}

// The public signup surface and the write path must agree on the same edition.
func (s *Service) RegistrationEdition(ctx context.Context) (Edition, error) {
	if s.Config.Production && !s.Config.RegistrationEnabled {
		return Edition{}, nil
	}
	edition, err := CurrentEdition(ctx, s.Pool)
	if s.Config.Production && edition.Version != s.Config.RegistrationLegal.Version {
		return Edition{}, err
	}
	return edition, err
}

// The activation trigger takes the exclusive side of this transaction lock.
func lockedEdition(ctx context.Context, tx pgx.Tx) (Edition, error) {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(510028,1)"); err != nil {
		return Edition{}, Unavailable()
	}
	return CurrentEdition(ctx, tx)
}

// Existing sessions retain access to privacy settings even if an edition changes.
func (s *Service) CheckUpdatedTerms(ctx context.Context, uid string) error {
	var outdated bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM platform.users u CROSS JOIN platform.active_legal e WHERE u.id=$1 AND u.accepted_legal_version IS NOT NULL AND (
 NOT EXISTS(SELECT FROM platform.legal_events l WHERE l.user_id=u.id AND l.kind='terms' AND l.version=e.version AND l.accepted)
 OR (e.consent_required AND NOT coalesce((SELECT l.accepted FROM platform.legal_events l WHERE l.user_id=u.id AND l.kind='consent' AND l.version=e.version ORDER BY sequence DESC LIMIT 1),false))))`, uid).Scan(&outdated)
	if err != nil {
		return Unavailable()
	}
	if outdated {
		return Failure(403, "LEGAL_UPDATE_REQUIRED", "Проверьте действующие документы в настройках конфиденциальности")
	}
	return nil
}
func registrationClosed() error {
	return Failure(503, "REGISTRATION_UNAVAILABLE", "Регистрация временно недоступна")
}
func legalRequired() error {
	return Failure(422, "LEGAL_ACCEPTANCE_REQUIRED", "Подтвердите действующую редакцию документа")
}
func recordRegistration(ctx context.Context, tx pgx.Tx, id string, e Edition) error {
	_, err := tx.Exec(ctx, `INSERT INTO platform.legal_events(user_id,version,kind,accepted)
 SELECT $1,$2,kind,true FROM unnest(ARRAY['terms','consent']) kind WHERE kind='terms' OR $3`, id, e.Version, e.ConsentRequired)
	if err != nil {
		return Unavailable()
	}
	return nil
}
func (s *Service) LegalDocument(ctx context.Context, kind, version string) (json.RawMessage, error) {
	var result json.RawMessage
	err := s.Pool.QueryRow(ctx, `SELECT jsonb_build_object('text',documents->$1::text,'version',version,'effective',effective_at,
 'seller_status',seller_status,'operator',operator_name,'proprietor',proprietor,'inn',inn,'ogrnip',ogrnip,'address',address,'contact',contact,'privacy_contact',privacy_contact)
 FROM platform.legal_editions WHERE documents ? $1 AND effective_at<=now() AND version=COALESCE(NULLIF($2,''),(SELECT version FROM platform.active_legal))
 AND (version=(SELECT version FROM platform.active_legal) OR EXISTS(SELECT FROM platform.legal_events WHERE legal_events.version=legal_editions.version))`, kind, version).Scan(&result)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, Failure(404, "NOT_FOUND", "Действующая редакция отсутствует")
	}
	if err != nil {
		return nil, Unavailable()
	}
	return result, nil
}
func (s *Service) PrivacyState(ctx context.Context, uid string) (json.RawMessage, error) {
	var result json.RawMessage
	err := s.Pool.QueryRow(ctx, `SELECT jsonb_build_object('version',(SELECT version FROM platform.active_legal),
 'events',coalesce((SELECT jsonb_agg(jsonb_build_object('kind',kind,'version',version,'accepted',accepted,'scope',scope,'time',recorded_at) ORDER BY sequence DESC) FROM platform.legal_events WHERE user_id=$1),'[]'),
 'requests',coalesce((SELECT jsonb_agg(jsonb_build_object('id',id,'kind',kind,'status',status,'time',created_at) ORDER BY created_at DESC) FROM platform.privacy_requests WHERE user_id=$1),'[]'))`, uid).Scan(&result)
	if err != nil {
		return nil, Unavailable()
	}
	return result, nil
}

type PrivacyAction struct {
	Kind     string `json:"kind"`
	Version  string `json:"version"`
	Accepted *bool  `json:"accepted"`
	Scope    string `json:"scope"`
}

func (s *Service) PrivacyAction(ctx context.Context, session Session, a PrivacyAction) error {
	uid := session.User.ID
	if err := s.Limit(ctx, "privacy:"+uid, 20, time.Minute); err != nil {
		return err
	}
	if a.Kind == "dpa" && challengePattern.MatchString(a.Scope) && a.Accepted != nil && *a.Accepted {
		return s.organizationDPA(ctx, session, a.Scope, a.Version, true)
	}
	if a.Scope != "" {
		return Failure(403, "FORBIDDEN", "Для действий с организацией требуется проверка полномочий")
	}
	switch a.Kind {
	case "access", "correction", "deletion":
		if a.Accepted != nil || a.Version != "" {
			return legalRequired()
		}
		_, err := s.Pool.Exec(ctx, "INSERT INTO platform.privacy_requests(id,user_id,kind) VALUES($1,$2,$3)", UUID(), uid, a.Kind)
		if err != nil {
			return Unavailable()
		}
		return nil
	case "marketing", "terms", "consent":
		if a.Accepted == nil || (!*a.Accepted && a.Kind == "terms") {
			return legalRequired()
		}
		tag, err := s.Pool.Exec(ctx, `INSERT INTO platform.legal_events(user_id,version,kind,accepted)
 SELECT $1,e.version,$3,$4 FROM platform.legal_editions e WHERE e.version=$2 AND
 (($4 AND e.version=(SELECT version FROM platform.active_legal)) OR (NOT $4 AND EXISTS(SELECT FROM platform.legal_events l WHERE l.user_id=$1 AND l.kind=$3 AND l.version=e.version AND l.accepted)))`, uid, a.Version, a.Kind, *a.Accepted)
		if err != nil {
			return Unavailable()
		}
		if tag.RowsAffected() != 1 {
			return legalRequired()
		}
		return nil
	}
	return Failure(422, "INVALID_ACTION", "Неизвестный вид обращения")
}

func (s *Service) RequireDPA(ctx context.Context, session Session, org string) error {
	return s.organizationDPA(ctx, session, org, "", false)
}
func (s *Service) organizationDPA(ctx context.Context, session Session, org, version string, accept bool) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Unavailable()
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT set_config('app.session_hash',$1,true),set_config('app.organization_id',$2,true)", hex.EncodeToString(session.Hash), org); err != nil {
		return Unavailable()
	}
	var role string
	if err = tx.QueryRow(ctx, "SELECT role FROM platform.list_organizations() WHERE id=$1", org).Scan(&role); err != nil || (accept && role != "owner") {
		return Failure(403, "FORBIDDEN", "Требуются права организации")
	}
	e, err := CurrentEdition(ctx, tx)
	if err != nil {
		return err
	}
	if e.Version == "" {
		return registrationClosed()
	}
	if accept {
		if version != e.Version {
			return legalRequired()
		}
		_, err = tx.Exec(ctx, "INSERT INTO platform.legal_events(user_id,version,kind,scope,accepted) VALUES($1,$2,'dpa',$3,true)", session.User.ID, version, org)
	} else {
		var ok bool
		err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM platform.legal_events WHERE version=$1 AND kind='dpa' AND scope=$2 AND accepted)", e.Version, org).Scan(&ok)
		if err == nil && !ok {
			return Failure(403, "DPA_REQUIRED", "Владельцу необходимо принять поручение в настройках аккаунта")
		}
	}
	if err != nil {
		return Unavailable()
	}
	return tx.Commit(ctx)
}
