package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type OnboardingDraft struct {
	Description string `json:"description"`
	Profile     string `json:"profile"`
	Status      string `json:"status"`
	Revision    int64  `json:"revision"`
}

func (s *Service) Onboarding(ctx context.Context, session Session, draft *OnboardingDraft) (OnboardingDraft, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return OnboardingDraft{}, Unavailable()
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT set_config('app.session_hash',$1,true)`, hex.EncodeToString(session.Hash)); err != nil {
		return OnboardingDraft{}, Unavailable()
	}
	var raw []byte
	var revision int64
	if draft == nil {
		err = tx.QueryRow(ctx, `SELECT onboarding_draft,onboarding_revision FROM platform.users WHERE id=platform.current_user_id()`).Scan(&raw, &revision)
	} else {
		draft.Description = strings.TrimSpace(draft.Description)
		if strings.ContainsRune(draft.Description, 0) || utf8.RuneCountInString(draft.Description) > 1000 || draft.Revision < 0 ||
			(draft.Status != "draft" && draft.Status != "skipped" && draft.Status != "confirmed") ||
			!knownOnboardingProfile(draft.Profile) || (draft.Status == "confirmed" && draft.Profile == "") ||
			(draft.Status != "confirmed" && draft.Profile != "") {
			return OnboardingDraft{}, Failure(422, "VALIDATION_ERROR", "Проверьте описание и выбранный профиль")
		}
		data, err := json.Marshal(draft)
		if err != nil {
			return OnboardingDraft{}, Unavailable()
		}
		err = tx.QueryRow(ctx, `UPDATE platform.users SET onboarding_draft=$1::jsonb,onboarding_revision=onboarding_revision+1
		 WHERE id=platform.current_user_id() AND onboarding_revision=$2 RETURNING onboarding_draft,onboarding_revision`,
			data, draft.Revision).Scan(&raw, &revision)
		if errors.Is(err, pgx.ErrNoRows) {
			return OnboardingDraft{}, Failure(409, "ONBOARDING_CONFLICT", "Настройки уже изменились. Обновите страницу")
		}
		if err != nil {
			return OnboardingDraft{}, Unavailable()
		}
	}
	if err != nil {
		return OnboardingDraft{}, Unavailable()
	}
	var result OnboardingDraft
	if err = json.Unmarshal(raw, &result); err != nil {
		return OnboardingDraft{}, Unavailable()
	}
	result.Revision = revision
	if err = tx.Commit(ctx); err != nil {
		return OnboardingDraft{}, Unavailable()
	}
	return result, nil
}

func knownOnboardingProfile(profile string) bool {
	switch profile {
	case "", "vehicle_service_hybrid", "vehicle_service", "electronics", "auto_parts", "building_materials", "furniture", "apparel", "personal_services", "real_estate":
		return true
	default:
		return false
	}
}
