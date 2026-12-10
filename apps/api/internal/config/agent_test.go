package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProductionRejectsMockProviders(t *testing.T) {
	values := map[string]string{"APP_ENV": "production", "LLM_PROVIDER": "mock", "TELEGRAM_TRANSPORT": "mock"}
	if _, err := LoadAgent(lookup(values)); err == nil {
		t.Fatal("production accepted a mock LLM")
	}
	if _, err := LoadTelegram(lookup(values), "production"); err == nil {
		t.Fatal("production accepted a mock Telegram transport")
	}
	delete(values, "LLM_PROVIDER")
	delete(values, "TELEGRAM_TRANSPORT")
	if agent, err := LoadAgent(lookup(values)); err != nil || agent.Provider != "disabled" {
		t.Fatal("production LLM default must be disabled")
	}
	if telegram, err := LoadTelegram(lookup(values), "production"); err != nil || telegram.Mode != "disabled" || telegram.Enabled {
		t.Fatal("production Telegram default must be disabled")
	}
}

func TestAgentConfiguration(t *testing.T) {
	c, e := LoadAgent(func(string) string { return "" })
	if e != nil || c.Provider != "mock" || c.LiveEnabled {
		t.Fatal("default must not spend", e)
	}
	for _, env := range []map[string]string{{"LLM_PROVIDER": "openai_compatible"}, {"LLM_MAX_TOOL_CALLS": "9"}, {"LLM_TIMEOUT": "10s"}, {"INVENTORY_FRESHNESS": "0h"}, {"LLM_ENABLE_LIVE": "invalid"}} {
		if _, e = LoadAgent(func(k string) string { return env[k] }); e == nil {
			t.Fatal("invalid config", env)
		}
	}
}

func TestLoopbackLLMAdmission(t *testing.T) {
	values := map[string]string{
		"APP_ENV": "test", "LLM_PROVIDER": "openai_compatible", "LLM_MODEL": "qwen-local",
		"LLM_LOCAL_BASE_URL": "http://127.0.0.1:8080/v1", "LLM_TIMEOUT": "20s",
	}
	load := func() (Agent, error) {
		return LoadAgent(func(key string) string { return values[key] })
	}
	got, err := load()
	if err != nil || got.LocalBaseURL == "" || got.Live.Ready() {
		t.Fatalf("isolated local model admission: %v", err)
	}
	for key, bad := range map[string]string{
		"APP_ENV": "staging", "LLM_LOCAL_BASE_URL": "http://192.168.0.2:8080/v1",
		"LLM_EXTERNAL_REQUESTS_AUTHORIZED": "true", "LLM_ENABLE_LIVE": "true",
		"LLM_PLATFORM_BUDGET_MICRORUB": "1", "LLM_TIMEOUT": "30s",
	} {
		before := values[key]
		values[key] = bad
		if _, err := load(); err == nil {
			t.Errorf("unsafe combination accepted: %s", key)
		}
		values[key] = before
	}
}

func TestAuthenticatedLocalLLMStaysTestOnly(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	if err := os.WriteFile(keyFile, []byte(strings.Repeat("a", 64)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"APP_ENV": "test", "LLM_PROVIDER": "openai_compatible", "LLM_MODEL": "qwen-local",
		"LLM_LOCAL_BASE_URL": "http://127.0.0.1:18081/v1", "LLM_LOCAL_SOCKET": filepath.Join(dir, "model.sock"),
		"LLM_LOCAL_KEY_FILE": keyFile,
	}
	load := func() (Agent, error) { return LoadAgent(func(key string) string { return values[key] }) }
	if got, err := load(); err != nil || len(got.LocalKey) != 64 || got.Key != "" {
		t.Fatal("isolated authenticated configuration rejected")
	}
	for key, bad := range map[string]string{
		"APP_ENV": "production", "LLM_LOCAL_BASE_URL": "http://localhost:18081/v1",
		"LLM_LOCAL_SOCKET": "/tmp/model.sock", "LLM_LOCAL_KEY_FILE": "",
	} {
		before := values[key]
		values[key] = bad
		if _, err := load(); err == nil {
			t.Errorf("unsafe combination accepted: %s", key)
		}
		values[key] = before
	}
}
