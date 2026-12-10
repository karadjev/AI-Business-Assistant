package config

import (
	"strings"
	"testing"
)

func TestWhatsAppOfflineOnly(t *testing.T) {
	for _, key := range []string{"WHATSAPP_LIVE_ENABLED", "WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED", "WHATSAPP_MONETARY_BUDGET_RUB", "WHATSAPP_SENDING_KILL_SWITCH"} {
		if _, e := LoadWhatsApp(func(k string) string {
			if k == key {
				return "1"
			}
			return ""
		}, "development"); e == nil {
			t.Fatal("unsafe configuration accepted", key)
		}
	}
	if c, e := LoadWhatsApp(func(string) string { return "" }, "development"); e != nil || len(c.Key) != 0 {
		t.Fatal("safe default")
	}
}

func TestWhatsAppCloudSelectorStaysDisabled(t *testing.T) {
	values := map[string]string{
		"WHATSAPP_TRANSPORT": "live", "WHATSAPP_GRAPH_VERSIONS": "v99.0",
		"WHATSAPP_ENCRYPTION_KEY": strings.Repeat("a", 64),
	}
	get := func(key string) string { return values[key] }
	if c, err := LoadWhatsApp(get, "development"); err != nil || c.Mode != "live" || len(c.Versions) != 1 {
		t.Fatal("Cloud client preparation rejected")
	}
	for _, env := range []string{"test", "staging", "production"} {
		if _, err := LoadWhatsApp(get, env); err == nil {
			t.Errorf("Cloud selector accepted in %s", env)
		}
	}
	for key, bad := range map[string]string{
		"WHATSAPP_LIVE_ENABLED": "true", "WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED": "true",
		"WHATSAPP_MONETARY_BUDGET_RUB": "1", "WHATSAPP_SENDING_KILL_SWITCH": "false",
		"WHATSAPP_GRAPH_VERSIONS": "v0.0", "WHATSAPP_ENCRYPTION_KEY": "",
	} {
		saved := values[key]
		values[key] = bad
		if _, err := LoadWhatsApp(get, "development"); err == nil {
			t.Errorf("accepted unsafe %s", key)
		}
		values[key] = saved
	}
}
