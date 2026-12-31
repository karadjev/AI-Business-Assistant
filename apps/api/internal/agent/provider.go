package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
)

type Call struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}
type Message struct {
	Role       string `json:"role"`
	Content    string `json:"content,omitempty"`
	Calls      []Call `json:"tool_calls,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}
type Request struct {
	Messages                  []Message
	Tools                     []Tool
	InputTokens, OutputTokens int
}
type Response struct {
	Calls                     []Call
	InputTokens, OutputTokens int
	UsageKnown                bool
}
type Provider interface {
	Generate(context.Context, Request) (Response, error)
	Mode() string
}
type Mock struct{}

func (Mock) Mode() string { return "mock" }

var words = regexp.MustCompile(`[\pL\pN._-]+`)

func (Mock) Generate(ctx context.Context, r Request) (Response, error) {
	if e := ctx.Err(); e != nil {
		return Response{}, e
	}
	if len(r.Messages) > 0 && r.Messages[len(r.Messages)-1].Role == "tool" {
		return Response{UsageKnown: true, InputTokens: 1, OutputTokens: 1}, nil
	}
	message := ""
	for _, m := range r.Messages {
		if m.Role == "user" {
			message = m.Content
		}
	}
	lower := strings.ToLower(message)
	name := "search_products"
	args := map[string]any{"query": "", "limit": 3}
	if strings.Contains(lower, "сотрудник") || strings.Contains(lower, "человек") {
		name = "handoff_to_human"
		args = map[string]any{"reason": "customer_request"}
	} else {
		parts := words.FindAllString(message, -1)
		for _, p := range parts {
			if regexp.MustCompile(`[0-9]`).MatchString(p) {
				args["query"] = p
				break
			}
		}
		if args["query"] == "" {
			stop := map[string]bool{"здравствуйте": true, "есть": true, "у": true, "вас": true, "сколько": true, "стоит": true, "хочу": true, "купить": true, "товар": true, "да": true, "пожалуйста": true}
			kept := []string{}
			for _, p := range parts {
				if !stop[strings.ToLower(p)] {
					kept = append(kept, p)
				}
			}
			if len(kept) > 0 {
				args["query"] = kept[len(kept)-1]
			}
		}
	}
	raw, _ := json.Marshal(args)
	call := Call{ID: "mock-call", Type: "function"}
	call.Function.Name = name
	call.Function.Arguments = string(raw)
	return Response{Calls: []Call{call}, UsageKnown: true, InputTokens: 1, OutputTokens: 1}, nil
}

// Compatible implements the Chat Completions function-tool wire protocol.
// Endpoint/client are injected only by trusted construction; no tool can set URL.
type Compatible struct {
	Key, Model, Endpoint string
	Client               *http.Client
	RequireBudget        bool
	Retries              int
	loopback             bool
	localAdmission       string
}

func (Compatible) Mode() string { return "live" }
func NewProvider(c config.Agent) Provider {
	if c.Provider == "mock" {
		return Mock{}
	}
	if c.LocalBaseURL != "" {
		provider, err := localReviewProvider(c.LocalBaseURL, c.Model)
		if err != nil {
			return Denied{}
		}
		if c.LocalSocket != "" {
			dialer := &net.Dialer{Timeout: 2 * time.Second}
			provider.Client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", c.LocalSocket)
			}}
			provider.Key = c.LocalKey
			provider.localAdmission = filepath.Join(filepath.Dir(c.LocalSocket), "inference.lock")
		}
		return provider
	}
	if !c.LiveEnabled || !c.Live.Ready() || c.Key == "" || c.Model == "" {
		return Denied{}
	}
	return Compatible{Key: c.Key, Model: c.Model, Endpoint: c.Live.BaseURL + "/chat/completions", Client: SafeClient(c.Timeout), RequireBudget: true, Retries: c.Live.Retries}
}
func (p Compatible) Generate(ctx context.Context, r Request) (Response, error) {
	if p.localAdmission != "" {
		lock, err := os.Open(p.localAdmission)
		if err != nil {
			return Response{}, errors.New("local inference admission unavailable")
		}
		defer lock.Close()
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return Response{}, errors.New("local inference busy or unavailable")
		}
	}
	if p.RequireBudget && ctx.Value(budgetPermitKey{}) != true {
		return Response{}, errors.New("live request requires reserved budget")
	}
	body := map[string]any{"model": p.Model, "messages": r.Messages, "tools": r.Tools, "tool_choice": "auto", "parallel_tool_calls": false, "max_completion_tokens": r.OutputTokens, "store": false}
	if p.loopback {
		body["temperature"] = 0
	}
	specialTool := ""
	if len(r.Tools) == 1 {
		name := r.Tools[0].Function.Name
		if name == reportLanguage || name == ReviewTaskTool || p.loopback && name == localDecisionTool {
			specialTool = name
			body["tool_choice"] = map[string]any{"type": "function", "function": map[string]string{"name": name}}
			body["temperature"] = 0
		}
		if p.loopback && specialTool != "" {
			// Local decisions and review drafts use schema-constrained output.
			delete(body, "tools")
			delete(body, "tool_choice")
			delete(body, "parallel_tool_calls")
			body["response_format"] = map[string]any{
				"type": "json_schema",
				"json_schema": map[string]any{
					"name": name, "strict": true, "schema": r.Tools[0].Function.Parameters,
				},
			}
		}
	}
	raw, e := json.Marshal(body)
	if e != nil {
		return Response{}, errors.New("provider request invalid")
	}
	if len(raw) > r.InputTokens {
		return Response{}, errors.New("input budget exceeded")
	}

	didRetry := false
	var response *http.Response
	for attempt := 0; ; attempt++ {
		request, e := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint, bytes.NewReader(raw))
		if e != nil {
			return Response{}, errors.New("provider configuration invalid")
		}
		if p.Key != "" {
			request.Header.Set("Authorization", "Bearer "+p.Key)
		}
		request.Header.Set("Content-Type", "application/json")
		response, e = p.Client.Do(request)
		if e != nil {
			return Response{}, errors.New("provider unavailable")
		}
		if response.StatusCode == 200 {
			break
		}
		retry := response.StatusCode == 429 && attempt < p.Retries
		delay := time.Duration(attempt+1) * 100 * time.Millisecond
		if v, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && v > 0 {
			if v > 2 {
				retry = false
			} else {
				delay = time.Duration(v) * time.Second
			}
		}
		_ = response.Body.Close()
		if !retry {
			return Response{}, errors.New("provider rejected request")
		}
		didRetry = true
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Response{}, ctx.Err()
		case <-timer.C:
		}
	}
	defer response.Body.Close()
	data, e := io.ReadAll(io.LimitReader(response.Body, 65537))
	if e != nil || len(data) > 65536 {
		return Response{}, errors.New("provider response too large")
	}
	var parsed struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Calls   []Call `json:"tool_calls"`
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			Input  *int `json:"prompt_tokens"`
			Output *int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if e = json.Unmarshal(data, &parsed); e != nil || len(parsed.Choices) != 1 {
		return Response{}, errors.New("provider response invalid")
	}
	result := Response{Calls: parsed.Choices[0].Message.Calls}
	if len(result.Calls) > 8 {
		return Response{}, errors.New("too many provider calls")
	}
	if parsed.Usage != nil && parsed.Usage.Input != nil && parsed.Usage.Output != nil {
		result.UsageKnown = !didRetry && *parsed.Usage.Input > 0
		result.InputTokens = *parsed.Usage.Input
		result.OutputTokens = *parsed.Usage.Output
		if result.InputTokens < 0 || result.OutputTokens < 0 || result.OutputTokens > r.OutputTokens || result.InputTokens > r.InputTokens {
			return Response{}, errors.New("provider usage outside limits")
		}
	}
	if p.loopback && specialTool != "" {
		choice := parsed.Choices[0]
		if len(result.Calls) != 0 || choice.FinishReason != "stop" || len(choice.Message.Content) == 0 {
			return Response{}, errors.New("local structured response missing or ambiguous")
		}
		var call Call
		call.ID, call.Type, call.Function.Name = "local-decision", "function", specialTool
		call.Function.Arguments = choice.Message.Content
		result.Calls = []Call{call}
	}
	if specialTool == ReviewTaskTool {
		if len(result.Calls) != 1 || result.Calls[0].Type != "function" || result.Calls[0].ID == "" || result.Calls[0].Function.Name != ReviewTaskTool {
			return Response{}, errors.New("invalid agent review")
		}
		return result, nil
	}
	if specialTool == localDecisionTool {
		// The orchestration layer validates against this request's dynamic FAQ choices.
		return result, nil
	}
	if specialTool == reportLanguage {
		if len(result.Calls) != 1 {
			return Response{}, errors.New("language review report missing or ambiguous")
		}
		if _, e := parseLanguageReport(result.Calls[0]); e != nil {
			return Response{}, e
		}
		return result, nil
	}
	for _, call := range result.Calls {
		if call.Type != "function" || call.ID == "" {
			return Response{}, errors.New("provider tool call invalid")
		}
		if _, e := Validate(call.Function.Name, call.Function.Arguments); e != nil {
			return Response{}, errors.New("provider tool arguments invalid")
		}
	}
	return result, nil
}
