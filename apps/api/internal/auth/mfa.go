package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func totp(secret []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(counter[:])
	digest := mac.Sum(nil)
	offset := digest[len(digest)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(digest[offset:])&0x7fffffff)%1000000)
}

func matchingStep(secret []byte, code string, now time.Time, last int64) (int64, bool) {
	if !codePattern.MatchString(code) {
		return 0, false
	}
	step := now.Unix() / 30
	for _, candidate := range []int64{step + 1, step, step - 1} {
		if candidate > last && hmac.Equal([]byte(code), []byte(totp(secret, candidate))) {
			return candidate, true
		}
	}
	return 0, false
}

func (s *Service) MFAEnabled(ctx context.Context, user string) (bool, error) {
	var enabled bool
	if err := s.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM platform.account_mfa WHERE user_id=$1 AND enabled)", user).Scan(&enabled); err != nil {
		return false, Unavailable()
	}
	return enabled, nil
}

func (s *Service) EnrollMFA(ctx context.Context, session Session, code string) (string, []string, error) {
	uid := session.User.ID
	if len(s.Config.EmailKey) != 32 {
		return "", nil, Unavailable()
	}
	if err := s.Limit(ctx, "mfa-enrollment:"+uid, 10, time.Hour); err != nil {
		return "", nil, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", nil, Unavailable()
	}
	defer tx.Rollback(ctx)
	var id string
	if err = tx.QueryRow(ctx, "SELECT id FROM platform.users WHERE id=$1 FOR UPDATE", uid).Scan(&id); err != nil {
		return "", nil, Unavailable()
	}
	var fresh *string
	if err = tx.QueryRow(ctx, "SELECT platform.fresh_session_user($1)", session.Hash).Scan(&fresh); err != nil {
		return "", nil, Unavailable()
	}
	if fresh == nil || *fresh != uid {
		return "", nil, Failure(403, "REAUTH_REQUIRED", "Войдите заново для настройки двухфакторной защиты")
	}
	key := s.emailCodeMAC("mfa-secret", uid)
	if code == "" {
		secret := make([]byte, 20)
		if _, err = rand.Read(secret); err != nil {
			return "", nil, Unavailable()
		}
		cipher, err := encrypt(key, secret)
		if err != nil {
			return "", nil, Unavailable()
		}
		tag, err := tx.Exec(ctx, `INSERT INTO platform.account_mfa(user_id,secret_cipher,pending_until)
   VALUES($1,$2,now()+interval '10 minutes') ON CONFLICT(user_id) DO UPDATE SET
   secret_cipher=excluded.secret_cipher,pending_until=excluded.pending_until WHERE NOT platform.account_mfa.enabled`, uid, cipher)
		if err != nil {
			return "", nil, Unavailable()
		}
		if tag.RowsAffected() != 1 {
			return "", nil, Failure(409, "MFA_ALREADY_ENABLED", "Двухфакторная защита уже подключена")
		}
		if err = tx.Commit(ctx); err != nil {
			return "", nil, Unavailable()
		}
		return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret), nil, nil
	}
	var cipher []byte
	err = tx.QueryRow(ctx, "SELECT secret_cipher FROM platform.account_mfa WHERE user_id=$1 AND NOT enabled AND pending_until>now()", uid).Scan(&cipher)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, Failure(422, "MFA_SETUP_EXPIRED", "Начните настройку заново")
	}
	if err != nil {
		return "", nil, Unavailable()
	}
	secret, err := decrypt(key, cipher)
	if err != nil {
		return "", nil, Unavailable()
	}
	step, ok := matchingStep(secret, code, time.Now(), -1)
	if !ok {
		return "", nil, invalidFactor()
	}
	codes := make([]string, 10)
	hashes := make([][]byte, len(codes))
	for i := range codes {
		codes[i] = Token()
		hashes[i] = s.emailCodeMAC("mfa-recovery", uid, codes[i])
	}
	if _, err = tx.Exec(ctx, "UPDATE platform.account_mfa SET enabled=true,last_step=$2,recovery_hashes=$3 WHERE user_id=$1", uid, step, hashes); err != nil {
		return "", nil, Unavailable()
	}
	if err = s.queueSecurityNotice(ctx, tx, session.User.Email, "mfa_enabled"); err != nil {
		return "", nil, Unavailable()
	}
	if err = s.revokeAll(ctx, tx, session); err != nil {
		return "", nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", nil, Unavailable()
	}
	return "", codes, nil
}

func MFASetupRequired() error {
	return Failure(403, "MFA_SETUP_REQUIRED", "Подключите двухфакторную защиту перед доступом к организации")
}

// WhatsApp operator grants are scoped to one organization and can exist
// independently of ordinary membership.
func (s *Service) RequireOperatorMFA(ctx context.Context, session Session, org string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Unavailable()
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT set_config('app.session_hash',$1,true),set_config('app.organization_id',$2,true)`, hex.EncodeToString(session.Hash), org); err != nil {
		return Unavailable()
	}
	var missing bool
	err = tx.QueryRow(ctx, `SELECT platform.wa_is_operator($1)
		AND NOT EXISTS (SELECT 1 FROM platform.account_mfa WHERE user_id=platform.current_user_id() AND enabled)`, org).Scan(&missing)
	if err != nil {
		return Unavailable()
	}
	if missing {
		return MFASetupRequired()
	}
	return nil
}

func invalidFactor() error {
	return Failure(422, "INVALID_MFA", "Код двухфакторной защиты неверен или уже использован")
}

func (s *Service) verifyFactor(ctx context.Context, tx pgx.Tx, uid, code string) error {
	var cipher []byte
	var last int64
	var hashes [][]byte
	err := tx.QueryRow(ctx, "SELECT secret_cipher,last_step,recovery_hashes FROM platform.account_mfa WHERE user_id=$1 AND enabled FOR UPDATE", uid).Scan(&cipher, &last, &hashes)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return Unavailable()
	}
	if code == "" {
		return Failure(428, "MFA_REQUIRED", "Введите код приложения или резервный код")
	}
	if len(code) == 43 {
		proof := s.emailCodeMAC("mfa-recovery", uid, code)
		for i, hash := range hashes {
			if hmac.Equal(hash, proof) {
				_, err = tx.Exec(ctx, "UPDATE platform.account_mfa SET recovery_hashes=$2 WHERE user_id=$1", uid, append(hashes[:i], hashes[i+1:]...))
				if err != nil {
					return Unavailable()
				}
				return nil
			}
		}
		return invalidFactor()
	}
	secret, err := decrypt(s.emailCodeMAC("mfa-secret", uid), cipher)
	if err != nil {
		return Unavailable()
	}
	step, ok := matchingStep(secret, code, time.Now(), last)
	if !ok {
		return invalidFactor()
	}
	if _, err = tx.Exec(ctx, "UPDATE platform.account_mfa SET last_step=$2 WHERE user_id=$1", uid, step); err != nil {
		return Unavailable()
	}
	return nil
}

func (s *Service) revokeAll(ctx context.Context, tx pgx.Tx, session Session) error {
	if _, err := tx.Exec(ctx, "SELECT platform.revoke_account_sessions($1)", session.Hash); err != nil {
		return Unavailable()
	}
	return nil
}
