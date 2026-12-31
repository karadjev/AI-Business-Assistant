package config

import (
	"strings"
	"testing"
)

func TestCommercialLocalModelIsWorkerOnly(t *testing.T) {
	c := Agent{Commercial: true, LocalSocket: "test.sock", LocalKey: "test", LocalBaseURL: "http://localhost", Provider: "openai_compatible"}
	chat := c.ForConversations()
	if chat.Provider != "disabled" || chat.LocalSocket != "" || chat.LocalKey != "" || chat.LocalBaseURL != "" || c.LocalSocket == "" {
		t.Fatal("local model must remain confined to admitted worker tasks")
	}
}

func productionSettings() map[string]string {
	return map[string]string{
		"APP_ENV": "production", "ABA_RUNTIME_PROFILE": "production", "PUBLIC_ORIGIN": "https://app.example.test",
		"ABA_DISABLE_EMAIL_ACTIONS": "true", "ABA_REGISTRATION_ENABLED": "false", "ABA_YOOKASSA_ENABLED": "false",
		"LLM_PROVIDER": "disabled", "LLM_ENABLE_LIVE": "false", "LLM_EXTERNAL_REQUESTS_AUTHORIZED": "false", "LLM_KILL_SWITCH": "true", "LLM_PLATFORM_BUDGET_MICRORUB": "0",
		"TELEGRAM_TRANSPORT": "disabled", "TELEGRAM_EXTERNAL_REQUESTS_AUTHORIZED": "false", "TELEGRAM_SENDING_ENABLED": "false", "TELEGRAM_SENDING_KILL_SWITCH": "true",
		"WHATSAPP_TRANSPORT": "disabled", "WHATSAPP_LIVE_ENABLED": "false", "WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED": "false", "WHATSAPP_SENDING_KILL_SWITCH": "true", "WHATSAPP_MONETARY_BUDGET_RUB": "0",
	}
}

func TestCommercialDatabaseIsolation(t *testing.T) {
	const target = "postgresql://aba_migrator:secret@postgres/aba_commercial?sslmode=verify-full&sslrootcert=/run/secrets/db_ca"
	if err := ValidateCommercialDatabase(target, "aba_migrator"); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.Replace(target, "aba_commercial", "aba_stage", 1),
		strings.Replace(target, "@postgres", "@db", 1),
		strings.Replace(target, "aba_migrator", "aba_app", 1),
		target + "&host=other", target + "&sslmode=disable",
	} {
		if ValidateCommercialDatabase(invalid, "aba_migrator") == nil {
			t.Fatal("foreign database or ambiguous TLS settings accepted")
		}
	}
}

func TestProductionProfileRequiresExplicitAdmission(t *testing.T) {
	settings := productionSettings()
	get := func(key string) string { return settings[key] }
	if err := ValidateProduction(get); err != nil {
		t.Fatal(err)
	}
	if wa, err := LoadWhatsApp(get, "production"); err != nil || wa.Authorized || len(wa.Key) != 0 {
		t.Fatal("disabled WhatsApp", err)
	}
	for _, k := range []string{"WHATSAPP_LIVE_ENABLED", "WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED", "WHATSAPP_MONETARY_BUDGET_RUB", "WHATSAPP_ENCRYPTION_KEY"} {
		previous := settings[k]
		settings[k] = "1"
		if _, err := LoadWhatsApp(get, "production"); err == nil {
			t.Errorf("disabled WhatsApp accepted %s", k)
		}
		settings[k] = previous
	}
	for key, unsafe := range map[string]string{
		"APP_ENV": "test", "PUBLIC_ORIGIN": "http://example.test", "LLM_PROVIDER": "mock", "WHATSAPP_TRANSPORT": "mock",
		"TELEGRAM_TRANSPORT": "mock", "ABA_REGISTRATION_ENABLED": "true", "ABA_DISABLE_EMAIL_ACTIONS": "false",
		"ABA_TEST_PAYMENT_KEY_HEX": strings.Repeat("a", 64), "LLM_LOCAL_BASE_URL": "http://127.0.0.1:8080/v1",
		"WHATSAPP_MONETARY_BUDGET_RUB": "1", "TELEGRAM_SENDING_ENABLED": "true", "LLM_ENABLE_LIVE": "true",
	} {
		previous := settings[key]
		settings[key] = unsafe
		if ValidateProduction(get) == nil {
			t.Errorf("accepted %s", key)
		}
		settings[key] = previous
	}
}

func TestProductionChannelConfiguration(t *testing.T) {
	settings := map[string]string{"ABA_RUNTIME_PROFILE": "production", "TELEGRAM_TRANSPORT": "live", "TELEGRAM_ENCRYPTION_KEY": strings.Repeat("ab", 32),
		"TELEGRAM_EXTERNAL_REQUESTS_AUTHORIZED": "true", "TELEGRAM_TEST_USER_IDS": "42",
		"TELEGRAM_WEBHOOK_BASE_URL": "https://app.example.test", "TELEGRAM_APPROVED_WEBHOOK_BASE_URL": "https://app.example.test",
		"WHATSAPP_TRANSPORT": "live", "WHATSAPP_ENCRYPTION_KEY": strings.Repeat("bc", 32), "WHATSAPP_GRAPH_VERSIONS": "v99.0",
		"WHATSAPP_LIVE_ENABLED": "true", "WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED": "true", "WHATSAPP_SENDING_KILL_SWITCH": "false",
		"WHATSAPP_MONETARY_BUDGET_RUB": "0", "WHATSAPP_ORG_BUDGET_RUB": "1"}
	get := func(key string) string { return settings[key] }
	if _, err := LoadTelegram(get, "production"); err == nil {
		t.Fatal("unapproved Telegram")
	}
	settings["ABA_TELEGRAM_PRIVACY_APPROVED"] = "true"
	if tg, err := LoadTelegram(get, "production"); err != nil || tg.CanSendLive() || tg.Allowed(43) {
		t.Fatal("Telegram sending or allowlist", err)
	}
	settings["ABA_WHATSAPP_PRIVACY_APPROVED"] = "true"
	if _, err := LoadWhatsApp(get, "production"); err == nil {
		t.Fatal("zero budget")
	}
	// Synthetic values only. This test never constructs a network transport.
	settings["WHATSAPP_MONETARY_BUDGET_RUB"] = "10"
	if wa, err := LoadWhatsApp(get, "production"); err != nil || !wa.Authorized {
		t.Fatal("Cloud admission", err)
	}
	settings["WHATSAPP_ORG_BUDGET_RUB"] = "11"
	if _, err := LoadWhatsApp(get, "production"); err == nil {
		t.Fatal("tenant exceeds platform")
	}
}
