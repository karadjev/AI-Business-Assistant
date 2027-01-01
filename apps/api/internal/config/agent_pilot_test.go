package config

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommercialQwenRequiresScopedLocalSocketAndKey(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "aba-qwen-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "model.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := os.Chmod(socket, 0660); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "commercial.key")
	if err := os.WriteFile(key, []byte(strings.Repeat("a", 64)+"\n"), 0400); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"ABA_LLM_APPROVED": "true"}
	get := func(k string) string { return values[k] }
	base := Agent{
		Commercial: true, Provider: "qwen_local", Model: "qwen3-1.7b-q8-0",
		Live: Live{Kill: true},
	}
	got, err := loadCommercialQwenAt(get, base, socket, key)
	if err != nil {
		t.Fatalf("valid dedicated local Qwen configuration rejected: %v", err)
	}
	if got.Provider != "openai_compatible" || got.LocalSocket != socket || got.LocalBaseURL != "http://127.0.0.1:18081/v1" || got.LocalKey == "" ||
		got.LiveEnabled || got.Live.ExternalAuthorized || !got.Live.Kill || got.Live.PlatformMicroRUB != 0 || got.MaxCalls != 1 || got.DailyRequests != 40 {
		t.Fatal("commercial Qwen did not remain local-only and bounded")
	}
	chat := got.ForConversations()
	if chat.Provider != "disabled" || chat.LocalSocket != "" || chat.LocalKey != "" {
		t.Fatal("commercial socket provider escaped into ordinary conversations")
	}

	for name, mutate := range map[string]func(*Agent, map[string]string){
		"approval":               func(_ *Agent, env map[string]string) { env["ABA_LLM_APPROVED"] = "false" },
		"external key":           func(c *Agent, _ map[string]string) { c.Key = "unexpected" },
		"external authorization": func(c *Agent, _ map[string]string) { c.Live.ExternalAuthorized = true },
		"production budget":      func(c *Agent, _ map[string]string) { c.Live.PlatformMicroRUB = 1 },
		"wrong model":            func(c *Agent, _ map[string]string) { c.Model = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			env := map[string]string{"ABA_LLM_APPROVED": "true"}
			cfg := base
			mutate(&cfg, env)
			if _, err := loadCommercialQwenAt(func(k string) string { return env[k] }, cfg, socket, key); err == nil {
				t.Fatal("unsafe commercial Qwen config was admitted")
			}
		})
	}

	if _, err := loadCommercialQwenAt(get, base, filepath.Join(dir, "missing.sock"), key); err == nil {
		t.Fatal("missing commercial socket was admitted")
	}
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCommercialQwenAt(get, base, socket, key); err == nil {
		t.Fatal("group/world-readable Qwen key was admitted")
	}
}

func TestPilotDefaultsOffAndRefusesPartialScope(t *testing.T) {
	cfg, err := LoadAgent(func(string) string { return "" })
	if err != nil || cfg.Pilot != nil {
		t.Fatalf("pilot must default off: %v", err)
	}
	for _, values := range []map[string]string{
		{"LLM_PILOT_ORGANIZATION": "f59c4cd5-c9e6-404b-93d5-307648db5a8d"},
		{"APP_ENV": "test", "LLM_PILOT_ORGANIZATION": "f59c4cd5-c9e6-404b-93d5-307648db5a8d", "LLM_PILOT_AGENT": "customer", "LLM_PILOT_CHANNEL": "telegram"},
		{"APP_ENV": "production", "LLM_PILOT_ORGANIZATION": "f59c4cd5-c9e6-404b-93d5-307648db5a8d", "LLM_PILOT_AGENT": "finance", "LLM_PILOT_CHANNEL": "telegram"},
	} {
		if _, err := LoadAgent(func(k string) string { return values[k] }); err == nil {
			t.Fatal("unexpected pilot scope admitted")
		}
	}
}

func TestPilotApprovalIsExactAndRemovable(t *testing.T) {
	const org = "f59c4cd5-c9e6-404b-93d5-307648db5a8d"
	dir := t.TempDir()
	path := filepath.Join(dir, "approval")
	p := &AgentPilot{organization: org, channel: "telegram", approval: path}
	if _, ok := p.ForChannel(org, PilotAgentID, "telegram"); ok {
		t.Fatal("missing approval")
	}
	if err := os.WriteFile(path, []byte(org+" customer telegram language-accepted\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, scope := range [][3]string{{"other", PilotAgentID, "telegram"}, {org, "finance", "telegram"}, {org, PilotAgentID, "whatsapp"}} {
		if _, ok := p.ForChannel(scope[0], scope[1], scope[2]); ok {
			t.Fatal("foreign scope admitted")
		}
	}
	if _, ok := p.ForChannel(org, PilotAgentID, "telegram"); ok != (os.Getuid() == 0) {
		t.Fatal("approval must be owned by root")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.ForChannel(org, PilotAgentID, "telegram"); ok {
		t.Fatal("revocation must apply immediately")
	}
}
