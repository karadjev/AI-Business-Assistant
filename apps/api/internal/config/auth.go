package config

import (
	"encoding/hex"
	"errors"
	"net/url"
	"regexp"
	"time"
)

type RegistrationLegal struct {
	Version string `json:"version"`
	Terms   string `json:"terms"`
	Privacy string `json:"privacy"`
}

var legalVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type Auth struct {
	RegistrationLegal                    RegistrationLegal
	Origin                               string
	EmailKey                             []byte
	CatalogRetentionKey                  []byte
	SMTPAddr                             string
	SMTP                                 SMTP
	Secure                               bool
	EmailActionsDisabled                 bool
	Production                           bool
	RegistrationEnabled                  bool
	PaymentShop, PaymentKey              string
	PaymentTest                          bool
	SessionTTL, IdleTTL, VerificationTTL time.Duration
}

func LoadAuth(get func(string) string, env string) (Auth, error) {
	c := Auth{Origin: value(get, "PUBLIC_ORIGIN", "http://127.0.0.1:3000"), SMTPAddr: value(get, "SMTP_ADDR", "127.0.0.1:1025"), Secure: requiresTLS(env), SessionTTL: 7 * 24 * time.Hour, IdleTTL: 24 * time.Hour, VerificationTTL: 24 * time.Hour}
	switch get("ABA_DISABLE_EMAIL_ACTIONS") {
	case "", "false":
	case "true":
		c.EmailActionsDisabled = true
	default:
		return Auth{}, errors.New("ABA_DISABLE_EMAIL_ACTIONS must be true or false")
	}
	u, e := url.Parse(c.Origin)
	if e != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || (c.Secure && u.Scheme != "https") {
		return Auth{}, errors.New("PUBLIC_ORIGIN is invalid")
	}
	c.RegistrationLegal = RegistrationLegal{Version: get("ABA_REGISTRATION_LEGAL_VERSION"), Terms: get("ABA_REGISTRATION_TERMS_URL"), Privacy: get("ABA_REGISTRATION_PRIVACY_URL")}
	c.Production = env == "production"
	c.RegistrationEnabled = get("ABA_REGISTRATION_ENABLED") == "true"
	if get("ABA_YOOKASSA_ENABLED") == "true" {
		if !c.Production || get("ABA_RUNTIME_PROFILE") != "production" || !c.RegistrationEnabled ||
			get("ABA_PAYMENT_APPROVED") != "true" || get("YOOKASSA_SHOP_ID") == "" || get("YOOKASSA_SECRET_KEY") == "" ||
			(get("YOOKASSA_TEST") != "true" && get("YOOKASSA_TEST") != "false") {
			return Auth{}, errors.New("payment provider requires explicit approval and an active registration profile")
		}
		c.PaymentShop, c.PaymentKey, c.PaymentTest = get("YOOKASSA_SHOP_ID"), get("YOOKASSA_SECRET_KEY"), get("YOOKASSA_TEST") == "true"
	} else if get("YOOKASSA_SECRET_KEY") != "" || get("YOOKASSA_SHOP_ID") != "" {
		return Auth{}, errors.New("payment credentials require provider authorization")
	}
	if c.Production && c.RegistrationEnabled && (get("ABA_RUNTIME_PROFILE") != "production" ||
		c.EmailActionsDisabled || c.RegistrationLegal.Version == "" || get("SMTP_MODE") != "starttls") {
		return Auth{}, errors.New("registration requires approved production documents and verified SMTP")
	}
	if legal := c.RegistrationLegal; legal != (RegistrationLegal{}) {
		if !legalVersion.MatchString(legal.Version) || !legalURL(legal.Terms) || !legalURL(legal.Privacy) {
			return Auth{}, errors.New("registration documents require a version and two HTTPS URLs")
		}
	}
	c.EmailKey, e = hex.DecodeString(get("AUTH_EMAIL_KEY"))
	if e != nil || len(c.EmailKey) != 32 {
		return Auth{}, errors.New("AUTH_EMAIL_KEY must be 32 bytes encoded as hex")
	}
	if raw := get("CATALOG_RETENTION_KEY"); raw != "" {
		c.CatalogRetentionKey, e = hex.DecodeString(raw)
		if e != nil || len(c.CatalogRetentionKey) != 32 {
			return Auth{}, errors.New("CATALOG_RETENTION_KEY must be 32 bytes encoded as hex")
		}
	}
	c.SMTP, e = loadSMTP(get, c.SMTPAddr, c.Secure, env == "test")
	if e != nil {
		return Auth{}, e
	}
	for _, entry := range []struct {
		key    string
		target *time.Duration
	}{{"SESSION_TTL", &c.SessionTTL}, {"SESSION_IDLE_TTL", &c.IdleTTL}, {"VERIFICATION_TTL", &c.VerificationTTL}} {
		if raw := get(entry.key); raw != "" {
			v, err := time.ParseDuration(raw)
			if err != nil || v < time.Second || v > 7*24*time.Hour {
				return Auth{}, errors.New(entry.key + " must be between 1s and 168h")
			}
			*entry.target = v
		}
	}
	if c.IdleTTL > 24*time.Hour || c.IdleTTL > c.SessionTTL {
		return Auth{}, errors.New("SESSION_IDLE_TTL must not exceed 24h or SESSION_TTL")
	}
	return c, nil
}

// RetentionKey preserves legacy derivation until a dedicated key is supplied.
func (c Auth) RetentionKey() []byte {
	if len(c.CatalogRetentionKey) > 0 {
		return c.CatalogRetentionKey
	}
	return c.EmailKey
}

func legalURL(raw string) bool {
	u, err := url.Parse(raw)
	return len(raw) <= 1024 && err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path != ""
}
