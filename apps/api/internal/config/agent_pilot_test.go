package config

import (
	"os"
	"path/filepath"
	"testing"
)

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
