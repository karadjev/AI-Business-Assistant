package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

const emailCodeTTL = 10 * time.Minute
const emailCodeCooldown = time.Minute
const maxEmailCodeAttempts = 5

var codePattern = regexp.MustCompile(`^[0-9]{6}$`)
var challengePattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func (s *Service) emailCodeMAC(purpose string, parts ...string) []byte {
	mac := hmac.New(sha256.New, s.Config.EmailKey)
	mac.Write([]byte("aba:email-login:v1:" + purpose))
	for _, part := range parts {
		mac.Write([]byte{0})
		mac.Write([]byte(part))
	}
	return mac.Sum(nil)
}

func (s *Service) RequestEmailCode(ctx context.Context, address string, consentVersion ...string) (string, error) {
	email, err := Email(address)
	if err != nil {
		return "", err
	}
	if len(s.Config.EmailKey) != 32 || s.Config.EmailActionsDisabled {
		return "", Unavailable()
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", Unavailable()
	}
	defer tx.Rollback(ctx)
	edition, err := lockedEdition(ctx, tx)
	if err != nil {
		return "", err
	}
	consent := ""
	if len(consentVersion) == 1 {
		consent = consentVersion[0]
	}
	existingOnly := edition.Version == "" || (edition.ConsentRequired && consent != edition.Version) ||
		(s.Config.Production && (!s.Config.RegistrationEnabled || s.Config.RegistrationLegal.Version != edition.Version))
	if existingOnly {
		var exists bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM platform.users WHERE email=$1 AND email_verified_at IS NOT NULL)", email).Scan(&exists); err != nil {
			return "", Unavailable()
		}
		if !exists {
			return UUID(), nil
		}
	}
	key := s.emailCodeMAC("address", email)
	for _, limit := range []struct {
		stem   string
		max    int
		period time.Duration
	}{{"global", 90, time.Minute}, {fmt.Sprintf("address:%x", key), 5, time.Hour}} {
		if err = limitRow(ctx, tx, "email-code:send:"+limit.stem, limit.max, limit.period); err != nil {
			var limited *Error
			if errors.As(err, &limited) && limited.Status == 429 {
				if commitErr := tx.Commit(ctx); commitErr != nil {
					return "", Unavailable()
				}
				if existingOnly {
					return UUID(), nil
				}
			}
			return "", err
		}
	}
	number, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", Unavailable()
	}
	code, id := fmt.Sprintf("%06d", number.Int64()), UUID()
	if consent != edition.Version {
		consent = ""
	}
	var inserted string
	err = tx.QueryRow(ctx, `INSERT INTO platform.email_login_challenges(address_key,id,code_mac,sent_at,expires_at,consent_version)
	 VALUES($1,$2,$3,now(),now()+make_interval(secs=>$4),NULLIF($6,''))
	 ON CONFLICT(address_key) DO UPDATE SET id=excluded.id,code_mac=excluded.code_mac,sent_at=excluded.sent_at,
	 expires_at=excluded.expires_at,consent_version=excluded.consent_version,attempts=0,consumed_at=NULL
	 WHERE platform.email_login_challenges.sent_at<=now()-make_interval(secs=>$5) RETURNING id`,
		key, id, s.emailCodeMAC("code", id, code), emailCodeTTL.Seconds(), emailCodeCooldown.Seconds(), consent).Scan(&inserted)
	if errors.Is(err, pgx.ErrNoRows) {
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return "", Unavailable()
		}
		if existingOnly {
			return UUID(), nil
		}
		return "", Failure(429, "RATE_LIMITED", "Запросить новый код можно через минуту")
	}
	if err != nil {
		return "", Unavailable()
	}
	if _, err = tx.Exec(ctx, `DELETE FROM platform.email_login_challenges WHERE address_key IN (
	 SELECT address_key FROM platform.email_login_challenges WHERE expires_at<now()-interval '1 day'
	 ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED)`); err != nil {
		return "", Unavailable()
	}
	plain, err := json.Marshal(emailPayload{To: email, Kind: "login_code", Code: code, Challenge: id})
	if err != nil {
		return "", Unavailable()
	}
	payload, err := encrypt(s.Config.EmailKey, plain)
	if err != nil {
		return "", Unavailable()
	}
	if _, err = tx.Exec(ctx, `INSERT INTO platform.email_outbox(id,payload) VALUES($1,$2)`, UUID(), payload); err != nil {
		return "", Unavailable()
	}
	if err = tx.Commit(ctx); err != nil {
		return "", Unavailable()
	}
	return id, nil
}

func (s *Service) VerifyEmailCode(ctx context.Context, address, id, code, legalVersion, previous string, factor ...string) (User, string, string, error) {
	invalid := Failure(422, "INVALID_EMAIL_CODE", "Код неверный, истёк или уже использован")
	email, err := Email(address)
	if err != nil || !challengePattern.MatchString(id) || !codePattern.MatchString(code) {
		return User{}, "", "", invalid
	}
	if len(s.Config.EmailKey) != 32 || s.Config.EmailActionsDisabled {
		return User{}, "", "", Unavailable()
	}
	key := s.emailCodeMAC("address", email)
	if err = s.Limit(ctx, fmt.Sprintf("email-code:verify:%x", key), 15, time.Hour); err != nil {
		return User{}, "", "", err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return User{}, "", "", Unavailable()
	}
	defer tx.Rollback(ctx)
	legal, readErr := lockedEdition(ctx, tx)
	if readErr != nil {
		return User{}, "", "", readErr
	}
	var stored []byte
	var consent string
	err = tx.QueryRow(ctx, `UPDATE platform.email_login_challenges SET attempts=attempts+1
	 WHERE address_key=$1 AND id=$2 AND expires_at>clock_timestamp() AND consumed_at IS NULL
	 AND attempts<$3 RETURNING code_mac,coalesce(consent_version,'')`, key, id, maxEmailCodeAttempts).Scan(&stored, &consent)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, "", "", invalid
	}
	if err != nil {
		return User{}, "", "", Unavailable()
	}
	if !hmac.Equal(stored, s.emailCodeMAC("code", id, code)) {
		if err = tx.Commit(ctx); err != nil {
			return User{}, "", "", Unavailable()
		}
		return User{}, "", "", invalid
	}

	var user User
	err = tx.QueryRow(ctx, `SELECT id,email,display_name FROM platform.users
	 WHERE email=$1 AND email_verified_at IS NOT NULL FOR UPDATE`, email).Scan(&user.ID, &user.Email, &user.DisplayName)
	if errors.Is(err, pgx.ErrNoRows) {
		if legal.Version == "" || (s.Config.Production && (!s.Config.RegistrationEnabled || s.Config.RegistrationLegal.Version != legal.Version)) {
			return User{}, "", "", Failure(503, "REGISTRATION_UNAVAILABLE", "Регистрация временно недоступна")
		}
		if legalVersion != legal.Version || (legal.ConsentRequired && consent != legal.Version) {
			return User{}, "", "", Failure(422, "LEGAL_ACCEPTANCE_REQUIRED", "Примите действующие документы для создания аккаунта")
		}
		// If a legacy signup has never proved ownership, its password must not
		// become usable merely because the mailbox owner signed in with a code.
		err = tx.QueryRow(ctx, `INSERT INTO platform.users(id,email,password_hash,display_name,email_verified_at,accepted_legal_version,accepted_legal_at)
		 VALUES($1,$2,'!passwordless','Пользователь',now(),$3,now())
		 ON CONFLICT(email) DO UPDATE SET
		  password_hash=CASE WHEN platform.users.email_verified_at IS NULL THEN excluded.password_hash ELSE platform.users.password_hash END,
		  accepted_legal_version=coalesce(platform.users.accepted_legal_version,excluded.accepted_legal_version),
		  accepted_legal_at=coalesce(platform.users.accepted_legal_at,excluded.accepted_legal_at),
		  email_verified_at=coalesce(platform.users.email_verified_at,excluded.email_verified_at)
		 RETURNING id,email,display_name`, UUID(), email, legalVersion).Scan(&user.ID, &user.Email, &user.DisplayName)
		if err == nil {
			err = recordRegistration(ctx, tx, user.ID, legal)
		}
	}
	if err != nil {
		return User{}, "", "", Unavailable()
	}
	codeMFA := ""
	if len(factor) == 1 {
		codeMFA = factor[0]
	}
	if err = s.verifyFactor(ctx, tx, user.ID, codeMFA); err != nil {
		return User{}, "", "", err
	}
	if _, err = tx.Exec(ctx, `UPDATE platform.email_login_challenges SET consumed_at=now() WHERE address_key=$1 AND id=$2`, key, id); err != nil {
		return User{}, "", "", Unavailable()
	}
	token, csrf, err := s.createSession(ctx, tx, user.ID, previous)
	if err != nil {
		return User{}, "", "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return User{}, "", "", Unavailable()
	}
	return user, token, csrf, nil
}
