package config

import (
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	PilotAgentID  = "customer"
	pilotSocket   = "/run/aba-local-llm/model.sock"
	pilotKey      = "/run/secrets/llm_pilot_key"
	pilotApproval = "/run/aba-llm-admission/approval"
)

var pilotOrgID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

type AgentPilot struct {
	organization, channel, approval string
	local                           Agent
}

func localSocketKey(socket, keyFile string) (string, error) {
	dir, err := os.Lstat(filepath.Dir(socket))
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0022 != 0 {
		return "", errors.New("local LLM socket directory is unavailable or writable by other users")
	}
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return "", errors.New("local LLM key unavailable")
	}
	value := strings.TrimSpace(string(key))
	if decoded, err := hex.DecodeString(value); err != nil || len(decoded) != 32 {
		return "", errors.New("local LLM key must contain 32 hexadecimal bytes")
	}
	return value, nil
}

// The commercial socket is a separate mount. It never uses the pilot's
// credentials or a user-selected endpoint.
func loadCommercialQwen(get func(string) string, c Agent) (Agent, error) {
	return loadCommercialQwenAt(get, c, "/run/aba-commercial-llm/model.sock", "/run/secrets/llm_commercial_key")
}

func loadCommercialQwenAt(get func(string) string, c Agent, socket, key string) (Agent, error) {
	if !c.Commercial || get("ABA_LLM_APPROVED") != "true" || c.Model != "qwen3-1.7b-q8-0" ||
		c.Key != "" || c.LiveEnabled || c.Live.ExternalAuthorized || !c.Live.Kill ||
		c.Live.BaseURL != "" || len(c.Live.AllowedBases) != 0 || c.Live.PlatformMicroRUB != 0 ||
		c.Live.InputRate != 0 || c.Live.OutputRate != 0 || get("LLM_LOCAL_BASE_URL") != "" ||
		get("LLM_LOCAL_SOCKET") != "" || get("LLM_LOCAL_KEY_FILE") != "" || get("LLM_PILOT_ORGANIZATION") != "" {
		return Agent{}, errors.New("commercial Qwen requires an approved local-only profile")
	}
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm()&0007 != 0 {
		return Agent{}, errors.New("dedicated commercial socket required")
	}
	info, err = os.Lstat(key)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0027 != 0 {
		return Agent{}, errors.New("protected commercial key required")
	}
	token, err := localSocketKey(socket, key)
	if err != nil {
		return Agent{}, err
	}
	c.LocalSocket, c.LocalKey, c.LocalBaseURL = socket, token, "http://127.0.0.1:18081/v1"
	c.Provider = "openai_compatible"
	c.Timeout, c.InputTokens, c.OutputTokens = 15*time.Second, 6000, 128
	c.MaxCalls, c.DailyRequests, c.DailyTokens = 1, 40, 200000
	c.StockFreshness = 24 * time.Hour
	return c, nil
}

func loadAgentPilot(get func(string) string, c Agent) (*AgentPilot, error) {
	org, agentID, channel := get("LLM_PILOT_ORGANIZATION"), get("LLM_PILOT_AGENT"), get("LLM_PILOT_CHANNEL")
	if org == "" && agentID == "" && channel == "" {
		return nil, nil
	}
	env := get("APP_ENV")
	baseProviderAllowed := c.Provider == "disabled" || (env == "staging" && c.Provider == "mock")
	if (env != "production" && env != "staging") ||
		!pilotOrgID.MatchString(org) || agentID != PilotAgentID || (channel != "telegram" && channel != "whatsapp") ||
		!baseProviderAllowed || c.LocalBaseURL != "" || c.LiveEnabled || c.Live.ExternalAuthorized ||
		!c.Live.Kill || c.Live.BaseURL != "" || len(c.Live.AllowedBases) != 0 ||
		c.Live.PlatformMicroRUB != 0 || c.Live.InputRate != 0 || c.Live.OutputRate != 0 || c.Lexicon == nil {
		return nil, errors.New("pilot LLM requires one customer agent, one reviewed channel, PaydaDosh and disabled external LLM")
	}
	key, err := localSocketKey(pilotSocket, pilotKey)
	if err != nil {
		return nil, err
	}
	c.Provider, c.Model = "openai_compatible", "qwen3-1.7b-q8-0"
	c.LocalBaseURL, c.LocalSocket, c.LocalKey = "http://127.0.0.1:18081/v1", pilotSocket, key
	c.Timeout, c.InputTokens, c.OutputTokens = 15*time.Second, 6000, 88
	return &AgentPilot{organization: org, channel: channel, approval: pilotApproval, local: c}, nil
}

// ForChannel limits local inference to a server-resolved tenant and channel.
func (p *AgentPilot) ForChannel(org, agentID, channel string) (Agent, bool) {
	if p == nil || p.organization != org || agentID != PilotAgentID || p.channel != channel {
		return Agent{}, false
	}
	dir, err := os.Lstat(filepath.Dir(p.approval))
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0022 != 0 || !rootOwned(dir) {
		return Agent{}, false
	}
	info, err := os.Lstat(p.approval)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || !rootOwned(info) {
		return Agent{}, false
	}
	f, err := os.OpenFile(p.approval, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Agent{}, false
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(actual, info) || !rootOwned(actual) || actual.Mode().Perm()&0022 != 0 {
		return Agent{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, 256))
	return p.local, err == nil && string(raw) == org+" "+agentID+" "+channel+" language-accepted\n"
}

func rootOwned(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0
}

func (p *AgentPilot) ChannelTimeout(channel string) time.Duration {
	if p != nil {
		if local, ok := p.ForChannel(p.organization, PilotAgentID, channel); ok {
			return local.Timeout
		}
	}
	return 0
}
