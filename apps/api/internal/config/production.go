package config

import (
	"errors"
	"net/url"
)

// Both application and migration credentials must target the isolated service.
func ValidateCommercialDatabase(dsn, role string) error {
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "postgresql" || u.User == nil || u.User.Username() != role ||
		u.Host != "postgres" || u.EscapedPath() != "/aba_commercial" || u.Fragment != "" {
		return errors.New("commercial database target invalid")
	}
	password, ok := u.User.Password()
	options, err := url.ParseQuery(u.RawQuery)
	if !ok || password == "" || err != nil || len(options) != 2 || len(options["sslmode"]) != 1 ||
		len(options["sslrootcert"]) != 1 || options.Get("sslmode") != "verify-full" ||
		options.Get("sslrootcert") != "/run/secrets/db_ca" {
		return errors.New("commercial database requires pinned TLS and credentials")
	}
	return nil
}

// The image entrypoint and the services agree on the same fail-closed profile.
// Live transports still require their own configuration and tenant admission.
func ValidateProduction(get func(string) string) error {
	if get("APP_ENV") != "production" || get("ABA_RUNTIME_PROFILE") != "production" {
		return errors.New("explicit production profile required")
	}
	origin, err := url.Parse(get("PUBLIC_ORIGIN"))
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil ||
		origin.String() != "https://"+origin.Host || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
		return errors.New("production HTTPS origin required")
	}
	for _, key := range []string{"ABA_TEST_PAYMENT_KEY_HEX", "ABA_INSTAGRAM_OFFLINE_PROVIDER", "LLM_LOCAL_BASE_URL", "LLM_LOCAL_SOCKET", "LLM_LOCAL_KEY_FILE", "ABA_LOCAL_LLM_TEST"} {
		if get(key) != "" {
			return errors.New("test-only setting is forbidden in production")
		}
	}
	if get("ABA_REGISTRATION_ENABLED") != "false" && get("ABA_REGISTRATION_ENABLED") != "true" {
		return errors.New("registration gate must be explicit")
	}
	if get("ABA_REGISTRATION_ENABLED") == "true" && (get("ABA_DISABLE_EMAIL_ACTIONS") != "false" ||
		get("SMTP_MODE") != "starttls" || !legalVersion.MatchString(get("ABA_REGISTRATION_LEGAL_VERSION")) ||
		get("ABA_REGISTRATION_TERMS_URL") != origin.String()+"/legal/terms" ||
		get("ABA_REGISTRATION_PRIVACY_URL") != origin.String()+"/legal/privacy") {
		return errors.New("approved registration edition and production email required")
	}
	if get("ABA_YOOKASSA_ENABLED") != "false" && get("ABA_YOOKASSA_ENABLED") != "true" {
		return errors.New("payment gate must be explicit")
	}
	if get("SMTP_MODE") != "starttls" && get("ABA_DISABLE_EMAIL_ACTIONS") != "true" {
		return errors.New("outbound email must be disabled until SMTP is configured")
	}
	if get("LLM_PROVIDER") != "disabled" && get("LLM_PROVIDER") != "openai_compatible" && get("LLM_PROVIDER") != "qwen_local" {
		return errors.New("production LLM requires a disabled or approved provider")
	}
	if get("TELEGRAM_TRANSPORT") != "disabled" && get("TELEGRAM_TRANSPORT") != "live" ||
		get("WHATSAPP_TRANSPORT") != "disabled" && get("WHATSAPP_TRANSPORT") != "live" {
		return errors.New("production channel transports must be explicit")
	}
	if get("LLM_PROVIDER") == "disabled" && (get("LLM_API_KEY_FILE") != "" || get("LLM_API_KEY") != "" ||
		get("LLM_ENABLE_LIVE") != "false" || get("LLM_EXTERNAL_REQUESTS_AUTHORIZED") != "false" ||
		get("LLM_KILL_SWITCH") != "true" || get("LLM_PLATFORM_BUDGET_MICRORUB") != "0") {
		return errors.New("disabled LLM cannot have credentials or spending authorization")
	}
	if get("TELEGRAM_TRANSPORT") == "disabled" && (get("TELEGRAM_ENCRYPTION_KEY_FILE") != "" ||
		get("TELEGRAM_EXTERNAL_REQUESTS_AUTHORIZED") != "false" || get("TELEGRAM_SENDING_ENABLED") != "false" ||
		get("TELEGRAM_SENDING_KILL_SWITCH") != "true") {
		return errors.New("disabled Telegram cannot have credentials or sending authorization")
	}
	if get("WHATSAPP_TRANSPORT") == "disabled" && (get("WHATSAPP_ENCRYPTION_KEY_FILE") != "" ||
		get("WHATSAPP_LIVE_ENABLED") != "false" || get("WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED") != "false" ||
		get("WHATSAPP_SENDING_KILL_SWITCH") != "true" || get("WHATSAPP_MONETARY_BUDGET_RUB") != "0") {
		return errors.New("disabled WhatsApp cannot have credentials or spending authorization")
	}
	if get("LLM_PROVIDER") != "disabled" && get("ABA_LLM_APPROVED") != "true" {
		return errors.New("LLM processing requires approval")
	}
	return nil
}
