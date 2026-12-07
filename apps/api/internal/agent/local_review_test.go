package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
)

func TestLocalReviewRejectsNonLoopback(t *testing.T) {
	for _, base := range []string{
		"https://127.0.0.1:8080/v1", "http://localhost:8080/v1", "http://127.0.0.2:8080/v1",
		"http://127.0.0.1:8080/v1?query=x", "http://user@127.0.0.1:8080/v1", "http://127.0.0.1:8080/v1/",
		"http://127.0.0.1:8080/v1/chat/completions",
	} {
		if _, e := localReviewProvider(base, "test-model"); e == nil {
			t.Errorf("unexpected admission for %s", base)
		}
	}
}

func TestLocalReviewCompatibleWireAndRedirect(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Method != "POST" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var payload struct {
			Model    string
			Tools    []Tool
			Messages []Message
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		if payload.Model == "redirect" {
			http.Redirect(w, r, "/outside", http.StatusTemporaryRedirect)
			return
		}
		if len(payload.Tools) != 1 || payload.Tools[0].Function.Name != reportLanguage || len(payload.Messages) != 4 ||
			payload.Messages[3].Content != "КӀант — когда открыт офис?" ||
			!strings.Contains(payload.Messages[1].Content, "09:00") {
			t.Errorf("unexpected synthetic review payload")
		}
		arguments, _ := json.Marshal(map[string]any{"meaning": "Часы работы", "intent": "knowledge_lookup",
			"entities": []map[string]string{{"name": "office", "value": "тестовый"}}, "russian_reply": "Открыто с 09:00.", "action": "answer"})
		var call Call
		call.Type, call.ID = "function", "fixture"
		call.Function.Name, call.Function.Arguments = reportLanguage, string(arguments)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"tool_calls": []Call{call}}}},
			"usage":   map[string]int{"prompt_tokens": 40, "completion_tokens": 12},
		})
	}))
	srv.Listener.Close()
	srv.Listener = listener
	srv.Start()
	defer srv.Close()

	contextData := &ReviewContext{Business: "synthetic", Approved: map[string]string{"Когда открыт офис?": "С 09:00."}}
	history := []Message{{Role: "assistant", Content: "Офис тестовый."}, {Role: "user", Content: "КӀант — когда открыт офис?"}}
	cfg := config.Agent{Model: "synthetic-wire-fixture", InputTokens: 4096, OutputTokens: 128}
	report, usage, err := LocalReview(context.Background(), srv.URL+"/v1", cfg, history, contextData)
	if err != nil || report.Entities["office"] != "тестовый" || report.Action != "answer" || !usage.UsageKnown || usage.OutputTokens != 12 {
		t.Fatalf("report=%+v usage=%+v err=%v", report, usage, err)
	}
	cfg.Model = "redirect"
	if _, _, err = LocalReview(context.Background(), srv.URL+"/v1", cfg, history, contextData); err == nil {
		t.Fatal("redirect followed")
	}
}

func TestLocalDecisionCannotSelectForeignFAQOrBusinessAction(t *testing.T) {
	var call Call
	call.ID, call.Type, call.Function.Name = "synthetic", "function", localDecisionTool
	for _, input := range []string{
		`{"decision":"faq_2"}`,
		`{"decision":"create_order_request"}`,
		`{"decision":"faq_1","organization_id":"other-tenant"}`,
	} {
		call.Function.Arguments = input
		if _, err := parseLocalDecision(call, []string{"clarify", "handoff", "faq_1"}); err == nil {
			t.Fatalf("out-of-scope decision accepted: %s", input)
		}
	}
	call.Function.Arguments = `{"decision":"faq_1"}`
	if decision, err := parseLocalDecision(call, []string{"clarify", "handoff", "faq_1"}); err != nil || decision != "faq_1" {
		t.Fatalf("approved FAQ key rejected: %q, %v", decision, err)
	}
}
