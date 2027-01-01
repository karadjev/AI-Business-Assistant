package config

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/ingush"
)

type Agent struct {
	ScopedFAQOnly                                                   bool
	TestChat                                                        *LocalTestChat
	Pilot                                                           *AgentPilot
	Commercial                                                      bool
	Live                                                            Live
	Lexicon                                                         *ingush.Lexicon
	Provider, Model, Key, LocalBaseURL                              string
	LocalSocket, LocalKey                                           string
	LiveEnabled                                                     bool
	Timeout, StockFreshness                                         time.Duration
	MaxCalls, InputTokens, OutputTokens, DailyRequests, DailyTokens int
}

// Local commercial inference is restricted to leased, admitted worker tasks.
func (c Agent) ForConversations() Agent {
	if c.Commercial && c.LocalSocket != "" {
		c.Provider = "disabled"
		c.LocalSocket, c.LocalKey, c.LocalBaseURL = "", "", ""
	}
	return c
}

// LocalTestChat is opt-in for one staff-operated synthetic tenant.
type LocalTestChat struct {
	Organization string
	Agent        Agent
}

func (c Agent) ForAPIConversations(get func(string) string) (Agent, error) {
	out := c.ForConversations()
	org := get("ABA_QWEN_TEST_CHAT_ORGANIZATION")
	if org == "" {
		return out, nil
	}
	if !pilotOrgID.MatchString(org) || !c.Commercial || c.LocalSocket != "/run/aba-commercial-llm/model.sock" ||
		c.Provider != "openai_compatible" || get("ABA_REGISTRATION_ENABLED") != "false" ||
		get("ABA_YOOKASSA_ENABLED") != "false" {
		return Agent{}, errors.New("test chat requires a closed commercial local Qwen profile and one organization")
	}
	c.TestChat = nil
	out.TestChat = &LocalTestChat{Organization: org, Agent: c}
	return out, nil
}

func LoadAgent(get func(string) string) (Agent, error) {
	production := get("APP_ENV") == "production"
	defaultProvider := "mock"
	if production {
		defaultProvider = "disabled"
	}
	c := Agent{Provider: value(get, "LLM_PROVIDER", defaultProvider), Model: get("LLM_MODEL"), Key: get("LLM_API_KEY")}
	var e error
	c.Live, e = LoadLive(get)
	if e != nil {
		return c, e
	}
	enabled, e := strconv.ParseBool(value(get, "LLM_ENABLE_LIVE", "false"))
	if e != nil {
		return c, errors.New("LLM_ENABLE_LIVE invalid")
	}
	c.LiveEnabled = enabled
	c.Commercial = production && get("ABA_RUNTIME_PROFILE") == "production"
	if c.Commercial && c.Provider == "openai_compatible" && get("ABA_LLM_APPROVED") != "true" {
		return c, errors.New("commercial LLM processing is not approved")
	}
	if c.Provider == "qwen_local" {
		c, e = loadCommercialQwen(get, c)
		if e != nil {
			return c, e
		}
		return loadAgentLexicon(get, c)
	}
	c.LocalBaseURL = get("LLM_LOCAL_BASE_URL")
	c.LocalSocket = get("LLM_LOCAL_SOCKET")
	keyFile := get("LLM_LOCAL_KEY_FILE")
	if c.LocalSocket != "" || keyFile != "" {
		if get("APP_ENV") != "test" || c.LocalBaseURL != "http://127.0.0.1:18081/v1" ||
			!filepath.IsAbs(c.LocalSocket) || filepath.Clean(c.LocalSocket) != c.LocalSocket ||
			filepath.Base(c.LocalSocket) != "model.sock" || keyFile == "" {
			return c, errors.New("authenticated local LLM requires a dedicated Unix socket and key file")
		}
		c.LocalKey, e = localSocketKey(c.LocalSocket, keyFile)
		if e != nil {
			return c, e
		}
	}
	if c.LocalBaseURL != "" {
		if get("APP_ENV") != "test" || c.Provider != "openai_compatible" || c.Model == "" ||
			len(c.Model) > 128 || c.Key != "" || enabled || c.Live.ExternalAuthorized || !c.Live.Kill ||
			c.Live.BaseURL != "" || len(c.Live.AllowedBases) != 0 || c.Live.PlatformMicroRUB != 0 ||
			c.Live.InputRate != 0 || c.Live.OutputRate != 0 {
			return c, errors.New("loopback LLM requires an isolated test configuration with external calls disabled")
		}
		if err := ValidateLoopbackLLM(c.LocalBaseURL); err != nil {
			return c, err
		}
	}
	if c.Provider != "mock" && c.Provider != "openai_compatible" && c.Provider != "disabled" {
		return c, errors.New("LLM_PROVIDER invalid")
	}
	if production && c.Provider == "mock" {
		return c, errors.New("mock LLM is prohibited in production")
	}
	if c.Provider == "disabled" && (enabled || c.Key != "" || c.Live.ExternalAuthorized) {
		return c, errors.New("disabled LLM cannot load live credentials or authorization")
	}
	if c.Provider == "openai_compatible" && c.LocalBaseURL == "" && (!enabled || c.Model == "" || c.Key == "" || !c.Live.Ready()) {
		return c, errors.New("live LLM requires explicit opt-in, model and key")
	}
	if c.Provider == "mock" {
		c.Model = "deterministic-test"
	}
	for _, entry := range []struct {
		name, def string
		target    *int
		max       int
	}{{"LLM_MAX_TOOL_CALLS", "3", &c.MaxCalls, 3}, {"LLM_INPUT_TOKENS", "16000", &c.InputTokens, 32000}, {"LLM_OUTPUT_TOKENS", "512", &c.OutputTokens, 2048}, {"LLM_DAILY_REQUESTS", "40", &c.DailyRequests, 1000}, {"LLM_DAILY_TOKENS", "2000000", &c.DailyTokens, 10000000}} {
		n, e := strconv.Atoi(value(get, entry.name, entry.def))
		if e != nil || n < 1 || n > entry.max {
			return c, errors.New(entry.name + " invalid")
		}
		*entry.target = n
	}
	c.Timeout, e = time.ParseDuration(value(get, "LLM_TIMEOUT", "2s"))
	maxTimeout := 3 * time.Second
	if c.LocalBaseURL != "" {
		maxTimeout = 20 * time.Second
	}
	if e != nil || c.Timeout < time.Millisecond || c.Timeout > maxTimeout {
		return c, errors.New("LLM_TIMEOUT exceeds the allowed range")
	}
	c.StockFreshness, e = time.ParseDuration(value(get, "INVENTORY_FRESHNESS", "24h"))
	if e != nil || c.StockFreshness < time.Hour || c.StockFreshness > 7*24*time.Hour {
		return c, errors.New("INVENTORY_FRESHNESS must be 1h..168h")
	}
	c, e = loadAgentLexicon(get, c)
	if e != nil {
		return c, e
	}
	c.Pilot, e = loadAgentPilot(get, c)
	return c, e
}

func loadAgentLexicon(get func(string) string, c Agent) (Agent, error) {
	if path := get("INGUSH_LEXICON_PATH"); path != "" {
		file, err := os.Open(path)
		if err != nil {
			return c, errors.New("reviewed Ingush lexicon is unavailable")
		}
		defer file.Close()
		c.Lexicon, err = ingush.Load(file)
		if err != nil {
			return c, err
		}
	}
	return c, nil
}

func ValidateLoopbackLLM(base string) error {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil ||
		u.Path != "/v1" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("local LLM requires http://127.0.0.1:<port>/v1")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1024 || port > 65535 {
		return errors.New("invalid loopback LLM port")
	}
	return nil
}
