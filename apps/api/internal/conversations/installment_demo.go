package conversations

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/catalog"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/knowledge"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/tenancy"
)

const installmentCategory = "installment_demo"
const installmentConsent = "Согласен передать синтетическое обращение сотруднику."

type InstallmentAction struct {
	Action       string `json:"action"`
	Conversation string `json:"conversation"`
	Entry        string `json:"entry"`
	Offer        string `json:"offer"`
	Accepted     bool   `json:"accepted"`
}

type installmentOffer struct {
	Entry    string `json:"entry"`
	Version  int64  `json:"version"`
	Question string `json:"question"`
}

func (s Service) InstallmentDemo(ctx context.Context, tenant catalog.Tenant, input *InstallmentAction) (any, error) {
	if s.Provider.Mode() != "mock" || tenant.ChannelCapability != "" {
		return nil, tenancy.Failure(403, "DEMO_ONLY", "Доступно только в локальном тестовом режиме")
	}
	tx, err := s.begin(ctx, tenant)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	org := tenant.OrganizationID
	if input == nil {
		return readJSON(ctx, tx, `SELECT jsonb_build_object(
			'questions',coalesce((SELECT jsonb_agg(to_jsonb(k)) FROM (
				SELECT id,question FROM platform.knowledge_entries WHERE organization_id=$1 AND status='approved' AND category=$2
				ORDER BY question LIMIT 50) k),'[]'::jsonb),
			'inquiries',coalesce((SELECT jsonb_agg(to_jsonb(i)) FROM (
				SELECT conversation_id,consented_at FROM platform.installment_demo_inquiries WHERE organization_id=$1
				ORDER BY consented_at DESC LIMIT 50) i),'[]'::jsonb))`, org, installmentCategory)
	}
	var owner bool
	if err := tx.QueryRow(ctx, "SELECT platform.has_membership($1,true)", org).Scan(&owner); err != nil {
		return nil, tenancy.Error(err)
	}
	if !owner || !organizations.ValidID(input.Conversation) {
		return nil, tenancy.Failure(403, "FORBIDDEN", "Тестовое обращение оформляет владелец")
	}
	id := input.Conversation
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,45301))", org+":"+id); err != nil {
		return nil, tenancy.Error(err)
	}
	var view any = map[string]string{"conversation": id}
	switch input.Action {
	case "preview":
		view, err = s.previewInstallment(ctx, tx, tenant, *input)
	case "consent":
		err = confirmInstallment(ctx, tx, tenant, *input)
	case "delete":
		err = deleteInstallment(ctx, tx, tenant, id)
	default:
		err = tenancy.Failure(422, "VALIDATION_ERROR", "Неизвестное действие")
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, tenancy.Error(err)
	}
	return view, nil
}

func (s Service) previewInstallment(ctx context.Context, tx pgx.Tx, tenant catalog.Tenant, input InstallmentAction) (any, error) {
	if !organizations.ValidID(input.Entry) {
		return nil, tenancy.Failure(422, "VALIDATION_ERROR", "Выберите утверждённый тестовый вопрос")
	}
	org, id := tenant.OrganizationID, input.Conversation
	var question string
	if err := tx.QueryRow(ctx, `SELECT question FROM platform.knowledge_entries
		WHERE organization_id=$1 AND id=$2 AND category=$3 AND status='approved' FOR SHARE`,
		org, input.Entry, installmentCategory).Scan(&question); err != nil {
		return nil, tenancy.Error(err)
	}
	var offerID, answer string
	var offer installmentOffer
	err := tx.QueryRow(ctx, `SELECT m.client_key,m.content,m.data->'installment_offer'
		FROM platform.messages m JOIN platform.conversations c ON c.organization_id=m.organization_id AND c.id=m.conversation_id
		WHERE m.organization_id=$1 AND m.conversation_id=$2 AND m.role='assistant' AND m.data ? 'installment_offer'
		AND c.created_by=platform.current_user_id() AND c.status='open' AND c.expires_at>now()`, org, id).
		Scan(&offerID, &answer, &offer)
	if err == nil {
		current, err := knowledge.Lookup(ctx, tx, org, id, question)
		if err != nil {
			return nil, err
		}
		if offer.Entry != input.Entry || current.Version == nil || *current.Version != offer.Version || !current.Auto || current.Review {
			return nil, tenancy.Failure(409, "OFFER_CHANGED", "Запросите актуальный тестовый ответ")
		}
		return map[string]string{"conversation": id, "offer": offerID, "answer": answer}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, tenancy.Error(err)
	}
	if err := createConversation(ctx, tx, tenant, id); err != nil {
		return nil, err
	}
	approved, err := knowledge.Lookup(ctx, tx, org, id, question)
	if err != nil {
		return nil, err
	}
	if approved.EntryID == nil || *approved.EntryID != input.Entry || !approved.Auto || approved.Review {
		return nil, tenancy.Failure(409, "OFFER_CHANGED", "Тестовый ответ сейчас недоступен")
	}
	var entitled bool
	if err := tx.QueryRow(ctx, "SELECT platform.agent_customer_reply_allowed($1,$2)", org, id).Scan(&entitled); err != nil {
		return nil, tenancy.Error(err)
	}
	if !entitled {
		return nil, tenancy.Failure(403, "FORBIDDEN", "Доступ агента не активен")
	}
	offerID = auth.UUID()
	answer = "[SYNTHETIC · MOCK] " + *approved.Answer + "\nМогу передать тестовое обращение сотруднику. Подтверждаете?"
	offer = installmentOffer{Entry: input.Entry, Version: *approved.Version, Question: question}
	if err := message(ctx, tx, tenant, id, "customer", question, auth.UUID(), nil, nil); err != nil {
		return nil, err
	}
	if err := message(ctx, tx, tenant, id, "assistant", answer, offerID, nil, map[string]any{"installment_offer": offer, "mode": "mock"}); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE platform.conversations SET message_count=1,version=version+1 WHERE organization_id=$1 AND id=$2`, org, id)
	if err != nil {
		return nil, tenancy.Error(err)
	}
	return map[string]string{"conversation": id, "offer": offerID, "answer": answer}, nil
}

func confirmInstallment(ctx context.Context, tx pgx.Tx, tenant catalog.Tenant, input InstallmentAction) error {
	if !input.Accepted || !organizations.ValidID(input.Offer) {
		return tenancy.Failure(422, "CONSENT_REQUIRED", "Требуется явное согласие на передачу обращения")
	}
	org, id := tenant.OrganizationID, input.Conversation
	var offer installmentOffer
	var already, fresh bool
	if err := tx.QueryRow(ctx, `SELECT m.data->'installment_offer',
		EXISTS(SELECT 1 FROM platform.installment_demo_inquiries i WHERE i.organization_id=m.organization_id AND i.conversation_id=m.conversation_id),
		m.created_at>now()-interval '15 minutes' AND c.expires_at>now()
		FROM platform.conversations c JOIN platform.messages m ON m.organization_id=c.organization_id AND m.conversation_id=c.id
		WHERE c.organization_id=$1 AND c.id=$2 AND c.status='open' AND c.created_by=platform.current_user_id()
		AND m.role='assistant' AND m.client_key=$3 AND m.data ? 'installment_offer' FOR UPDATE OF c`,
		org, id, input.Offer).Scan(&offer, &already, &fresh); err != nil {
		return tenancy.Error(err)
	}
	if already {
		return nil
	}
	var approved bool
	if err := tx.QueryRow(ctx, `SELECT status='approved' AND category=$3 AND version=$4 FROM platform.knowledge_entries
		WHERE organization_id=$1 AND id=$2 FOR SHARE`, org, offer.Entry, installmentCategory, offer.Version).Scan(&approved); err != nil {
		return tenancy.Error(err)
	}
	current, err := knowledge.Lookup(ctx, tx, org, id, offer.Question)
	if err != nil {
		return err
	}
	var entitled bool
	if err := tx.QueryRow(ctx, "SELECT platform.agent_customer_reply_allowed($1,$2)", org, id).Scan(&entitled); err != nil {
		return tenancy.Error(err)
	}
	if !fresh || !approved || !entitled || !current.Auto || current.Review {
		return tenancy.Failure(409, "OFFER_CHANGED", "Подтвердите актуальный тестовый ответ")
	}
	if err := message(ctx, tx, tenant, id, "customer", installmentConsent, auth.UUID(), nil, nil); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO platform.installment_demo_inquiries(organization_id,conversation_id,knowledge_id,knowledge_version)
		VALUES($1,$2,$3,$4)`, org, id, offer.Entry, offer.Version); err != nil {
		return tenancy.Error(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE platform.conversations SET control_mode='human',version=version+1,
		message_count=message_count+1,updated_at=now() WHERE organization_id=$1 AND id=$2`, org, id); err != nil {
		return tenancy.Error(err)
	}
	return event(ctx, tx, tenant, id, "handoff")
}

func deleteInstallment(ctx context.Context, tx pgx.Tx, tenant catalog.Tenant, id string) error {
	org := tenant.OrganizationID
	var found string
	if err := tx.QueryRow(ctx, `SELECT c.id FROM platform.conversations c
		WHERE c.organization_id=$1 AND c.id=$2 AND c.created_by=platform.current_user_id()
		AND EXISTS(SELECT 1 FROM platform.messages m WHERE m.organization_id=c.organization_id AND m.conversation_id=c.id
			AND m.role='assistant' AND m.data ? 'installment_offer') FOR UPDATE`, org, id).Scan(&found); err != nil {
		return tenancy.Error(err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM platform.installment_demo_inquiries WHERE organization_id=$1 AND conversation_id=$2", org, id); err != nil {
		return tenancy.Error(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE platform.messages SET content='',data='{}',request_hash=NULL WHERE organization_id=$1 AND conversation_id=$2", org, id); err != nil {
		return tenancy.Error(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE platform.conversations SET control_mode='human',status='closed',version=version+1,
		in_flight=NULL,lease_until=NULL,updated_at=now() WHERE organization_id=$1 AND id=$2`, org, id); err != nil {
		return tenancy.Error(err)
	}
	return event(ctx, tx, tenant, id, "deleted")
}
