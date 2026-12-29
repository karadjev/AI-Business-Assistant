package auth

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
	"strings"
	"time"
	"unicode/utf8"
)

type Error struct {
	Status        int
	Code, Message string
}

func (e *Error) Error() string                       { return e.Code }
func Failure(status int, code, message string) error { return &Error{status, code, message} }
func Unavailable() error {
	return Failure(503, "SERVICE_UNAVAILABLE", "Сервис временно недоступен")
}

type User struct {
	ID               string `json:"id"`
	Email            string `json:"email"`
	DisplayName      string `json:"display_name"`
	MFASetupRequired bool   `json:"mfa_setup_required,omitempty"`
}
type Session struct {
	User     User
	Hash     []byte
	CSRFHash []byte
}
type Service struct {
	Pool   *pgxpool.Pool
	Config config.Auth
	dummy  string
	slots  chan struct{}
}

func New(pool *pgxpool.Pool, c config.Auth) *Service {
	return &Service{Pool: pool, Config: c, dummy: PasswordHash("a-dummy-password-not-a-login"), slots: make(chan struct{}, 2)}
}
func (s *Service) Limit(ctx context.Context, key string, limit int, window time.Duration) error {
	return limitRow(ctx, s.Pool, key, limit, window)
}
func limitRow(ctx context.Context, db legalReader, key string, limit int, window time.Duration) error {
	var count int
	bucket := time.Now().UTC().Truncate(window)
	err := db.QueryRow(ctx, `INSERT INTO platform.auth_rate_limits(key_hash,bucket,attempts) VALUES($1,$2,1) ON CONFLICT(key_hash,bucket) DO UPDATE SET attempts=auth_rate_limits.attempts+1 RETURNING attempts`, Hash(key), bucket).Scan(&count)
	if err != nil {
		return Unavailable()
	}
	if count > limit {
		return Failure(429, "RATE_LIMITED", "Слишком много попыток. Повторите позже")
	}
	return nil
}
func (s *Service) Register(ctx context.Context, email, password, name string, legalVersion ...string) error {
	normalized, e := Email(email)
	if e != nil {
		return e
	}
	name = strings.TrimSpace(name)
	if strings.ContainsRune(name, 0) || !PasswordValid(password) || utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 100 {
		return Failure(422, "VALIDATION_ERROR", "Пароль: 12–128 символов; имя: 1–100 символов")
	}
	legal, readErr := CurrentEdition(ctx, s.Pool)
	if readErr != nil {
		return readErr
	}
	if legal.Version == "" {
		return Failure(503, "REGISTRATION_UNAVAILABLE", "Регистрация временно недоступна")
	}
	if len(legalVersion) < 1 || legalVersion[0] != legal.Version || (legal.ConsentRequired && (len(legalVersion) != 2 || legalVersion[1] != legal.Version)) {
		return Failure(422, "LEGAL_ACCEPTANCE_REQUIRED", "Примите действующие документы для создания аккаунта")
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	hash := PasswordHash(password)
	<-s.slots
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return Unavailable()
	}
	defer tx.Rollback(ctx)
	current, err := lockedEdition(ctx, tx)
	if err != nil {
		return err
	}
	if current.Version != legal.Version {
		return registrationClosed()
	}
	id := UUID()
	tag, e := tx.Exec(ctx, `INSERT INTO platform.users(id,email,password_hash,display_name,accepted_legal_version,accepted_legal_at)
	 VALUES($1,$2,$3,$4,$5,now()) ON CONFLICT(email) DO NOTHING`,
		id, normalized, hash, name, legal.Version)
	if e != nil {
		return Unavailable()
	}
	if tag.RowsAffected() > 0 {
		if e = recordRegistration(ctx, tx, id, legal); e != nil {
			return e
		}
		if e = s.queueVerification(ctx, tx, id, normalized); e != nil {
			return e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return Unavailable()
	}
	return nil
}
func (s *Service) queueVerification(ctx context.Context, tx pgx.Tx, id, email string) error {
	token := Token()
	_, e := tx.Exec(ctx, `UPDATE platform.email_verification_tokens SET consumed_at=now() WHERE user_id=$1 AND consumed_at IS NULL`, id)
	if e != nil {
		return Unavailable()
	}
	_, e = tx.Exec(ctx, `INSERT INTO platform.email_verification_tokens(id,user_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`, UUID(), id, Hash(token), time.Now().Add(s.Config.VerificationTTL))
	if e != nil {
		return Unavailable()
	}
	plain, _ := json.Marshal(emailPayload{To: email, Link: s.Config.Origin + "/verify-email#token=" + token})
	payload, e := encrypt(s.Config.EmailKey, plain)
	if e != nil {
		return Unavailable()
	}
	_, e = tx.Exec(ctx, `INSERT INTO platform.email_outbox(id,payload) VALUES($1,$2)`, UUID(), payload)
	if e != nil {
		return Unavailable()
	}
	return nil
}
func (s *Service) Resend(ctx context.Context, email string) error {
	normalized, e := Email(email)
	if e != nil {
		return e
	}
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return Unavailable()
	}
	defer tx.Rollback(ctx)
	var id string
	e = tx.QueryRow(ctx, `SELECT id FROM platform.users WHERE email=$1 AND email_verified_at IS NULL FOR UPDATE`, normalized).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil
	}
	if e != nil {
		return Unavailable()
	}
	if e = s.queueVerification(ctx, tx, id, normalized); e != nil {
		return e
	}
	if e = tx.Commit(ctx); e != nil {
		return Unavailable()
	}
	return nil
}
func (s *Service) Verify(ctx context.Context, token string) error {
	if len(token) != 43 {
		return Failure(422, "INVALID_TOKEN", "Ссылка недействительна или истекла")
	}
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return Unavailable()
	}
	defer tx.Rollback(ctx)
	var id string
	e = tx.QueryRow(ctx, `UPDATE platform.email_verification_tokens SET consumed_at=now() WHERE token_hash=$1 AND consumed_at IS NULL AND expires_at>now() RETURNING user_id`, Hash(token)).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) {
		return Failure(422, "INVALID_TOKEN", "Ссылка недействительна или истекла")
	}
	if e != nil {
		return Unavailable()
	}
	_, e = tx.Exec(ctx, `UPDATE platform.users SET email_verified_at=coalesce(email_verified_at,now()) WHERE id=$1`, id)
	if e != nil {
		return Unavailable()
	}
	if e = tx.Commit(ctx); e != nil {
		return Unavailable()
	}
	return nil
}

// RequestPasswordReset always succeeds for validly shaped addresses so callers
// cannot discover whether an account exists. Only verified accounts receive mail.
func (s *Service) RequestPasswordReset(ctx context.Context, email string) error {
	normalized, err := Email(email)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Unavailable()
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `SELECT id FROM platform.users WHERE email=$1 AND email_verified_at IS NOT NULL FOR UPDATE`, normalized).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return Unavailable()
	}
	if _, err = tx.Exec(ctx, `UPDATE platform.password_reset_tokens SET consumed_at=now() WHERE user_id=$1 AND consumed_at IS NULL`, id); err != nil {
		return Unavailable()
	}
	token := Token()
	if _, err = tx.Exec(ctx, `INSERT INTO platform.password_reset_tokens(id,user_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`, UUID(), id, Hash(token), time.Now().Add(30*time.Minute)); err != nil {
		return Unavailable()
	}
	plain, _ := json.Marshal(emailPayload{To: normalized, Link: s.Config.Origin + "/reset-password#token=" + token, Kind: "password_reset"})
	payload, err := encrypt(s.Config.EmailKey, plain)
	if err != nil {
		return Unavailable()
	}
	if _, err = tx.Exec(ctx, `INSERT INTO platform.email_outbox(id,payload) VALUES($1,$2)`, UUID(), payload); err != nil {
		return Unavailable()
	}
	if err = tx.Commit(ctx); err != nil {
		return Unavailable()
	}
	return nil
}

// ResetPassword consumes a one-time token, changes the password and revokes all
// active sessions in one transaction.
func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	if len(token) != 43 || !PasswordValid(password) {
		return Failure(422, "INVALID_RESET", "Ссылка недействительна или истекла")
	}
	if err := s.acquire(ctx); err != nil {
		return err
	}
	hash := PasswordHash(password)
	<-s.slots
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Unavailable()
	}
	defer tx.Rollback(ctx)
	var completed bool
	err = tx.QueryRow(ctx, `SELECT platform.complete_password_reset($1,$2)`, Hash(token), hash).Scan(&completed)
	if err != nil {
		return Unavailable()
	}
	if !completed {
		return Failure(422, "INVALID_RESET", "Ссылка недействительна или истекла")
	}
	if err = tx.Commit(ctx); err != nil {
		return Unavailable()
	}
	return nil
}

func (s *Service) Login(ctx context.Context, email, password, previous string, factor ...string) (User, string, string, error) {
	normalized, e := Email(email)
	if e != nil || !PasswordValid(password) {
		return User{}, "", "", Failure(401, "INVALID_CREDENTIALS", "Неверные данные или email ещё не подтверждён")
	}
	var user User
	var hash string
	var verified bool
	e = s.Pool.QueryRow(ctx, `SELECT id,email,display_name,password_hash,email_verified_at IS NOT NULL FROM platform.users WHERE email=$1`, normalized).Scan(&user.ID, &user.Email, &user.DisplayName, &hash, &verified)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return User{}, "", "", Unavailable()
	}
	if errors.Is(e, pgx.ErrNoRows) || hash == "!passwordless" {
		hash = s.dummy
		verified = false
	}
	if err := s.acquire(ctx); err != nil {
		return User{}, "", "", err
	}
	matches := PasswordMatches(password, hash)
	<-s.slots
	if !matches || !verified {
		return User{}, "", "", Failure(401, "INVALID_CREDENTIALS", "Неверные данные или email ещё не подтверждён")
	}
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return User{}, "", "", Unavailable()
	}
	defer tx.Rollback(ctx)
	var currentHash string
	if e = tx.QueryRow(ctx, "SELECT password_hash FROM platform.users WHERE id=$1 AND email_verified_at IS NOT NULL FOR UPDATE", user.ID).Scan(&currentHash); e != nil || currentHash != hash {
		return User{}, "", "", Failure(401, "INVALID_CREDENTIALS", "Неверные данные или email ещё не подтверждён")
	}
	code := ""
	if len(factor) == 1 {
		code = factor[0]
	}
	if e = s.verifyFactor(ctx, tx, user.ID, code); e != nil {
		return User{}, "", "", e
	}
	token, csrf, e := s.createSession(ctx, tx, user.ID, previous)
	if e != nil {
		return User{}, "", "", e
	}
	if e = tx.Commit(ctx); e != nil {
		return User{}, "", "", Unavailable()
	}
	return user, token, csrf, nil
}

func (s *Service) createSession(ctx context.Context, tx pgx.Tx, userID, previous string) (string, string, error) {
	token, csrf := Token(), Token()
	if previous != "" {
		if _, err := tx.Exec(ctx, `SELECT platform.revoke_session($1)`, Hash(previous)); err != nil {
			return "", "", Unavailable()
		}
	}
	now := time.Now()
	if _, err := tx.Exec(ctx, `INSERT INTO platform.sessions(id,user_id,token_hash,csrf_hash,expires_at,idle_expires_at) VALUES($1,$2,$3,$4,$5,$6)`, UUID(), userID, Hash(token), Hash(csrf), now.Add(s.Config.SessionTTL), now.Add(s.Config.IdleTTL)); err != nil {
		return "", "", Unavailable()
	}
	return token, csrf, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (Session, error) {
	if len(token) != 43 {
		return Session{}, Failure(401, "UNAUTHENTICATED", "Войдите в аккаунт")
	}
	session := Session{Hash: Hash(token)}
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return Session{}, Unavailable()
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `SELECT set_config('app.session_hash',$1,true)`, hex.EncodeToString(session.Hash)); e != nil {
		return Session{}, Unavailable()
	}
	e = tx.QueryRow(ctx, `SELECT id,email,display_name,csrf_hash,
		NOT EXISTS (SELECT 1 FROM platform.account_mfa WHERE user_id=u.id AND enabled)
		AND EXISTS (SELECT 1 FROM platform.list_organizations() o
			JOIN platform.list_organization_access() a USING(id)
			WHERE o.role='owner' OR a.can_manage_orders)
		FROM platform.session_user($1) u`, session.Hash).Scan(&session.User.ID, &session.User.Email, &session.User.DisplayName, &session.CSRFHash, &session.User.MFASetupRequired)
	if errors.Is(e, pgx.ErrNoRows) {
		return Session{}, Failure(401, "UNAUTHENTICATED", "Войдите в аккаунт")
	}
	if e != nil {
		return Session{}, Unavailable()
	}
	if _, e = tx.Exec(ctx, `SELECT platform.touch_session($1,$2::interval)`, session.Hash, fmt.Sprintf("%f seconds", s.Config.IdleTTL.Seconds())); e != nil {
		return Session{}, Unavailable()
	}
	if e = tx.Commit(ctx); e != nil {
		return Session{}, Unavailable()
	}
	return session, nil
}
func (s *Service) CSRF(session Session, token string) bool {
	return len(token) == 43 && subtle.ConstantTimeCompare(Hash(token), session.CSRFHash) == 1
}
func (s *Service) Logout(ctx context.Context, session Session) error {
	if _, e := s.Pool.Exec(ctx, `SELECT platform.revoke_session($1)`, session.Hash); e != nil {
		return Unavailable()
	}
	return nil
}

func (s *Service) acquire(ctx context.Context) error {
	select {
	case s.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return Unavailable()
	}
}
