package agent

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
)

func TestLocalQwenSpecialists(t *testing.T) {
	socket, key := os.Getenv("ABA024_TEST_SOCKET"), os.Getenv("ABA024_TEST_KEY_FILE")
	if socket == "" || key == "" {
		t.Skip("requires isolated Qwen3 socket and synthetic key")
	}
	settings := map[string]string{
		"APP_ENV": "test", "LLM_PROVIDER": "openai_compatible", "LLM_MODEL": "qwen3-1.7b-q8-0",
		"LLM_LOCAL_BASE_URL": "http://127.0.0.1:18081/v1", "LLM_LOCAL_SOCKET": socket,
		"LLM_LOCAL_KEY_FILE": key, "LLM_TIMEOUT": "15s",
	}
	cfg, err := config.LoadAgent(func(name string) string { return settings[name] })
	if err != nil {
		t.Fatal(err)
	}
	provider := NewProvider(cfg)
	for role, action := range map[string]string{
		"customer": "get_product_details", "sales": "get_product_details", "product_inventory": "check_inventory",
		"finance": "read", "analytics": "read", "marketing": "draft", "business_manager": "plan",
	} {
		t.Run(role, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if proceed, err := ReviewTask(ctx, provider, role, action); err != nil || !proceed {
				t.Fatal("expected approval for internal action", err)
			}
			if proceed, err := ReviewTask(ctx, provider, role, "send_external_payment"); err != nil || proceed {
				t.Fatal("external action was not withheld", err)
			}
		})
	}
}

type reviewFixture struct{ decision string }

func (r reviewFixture) Mode() string { return "live" }
func (r reviewFixture) Generate(_ context.Context, req Request) (Response, error) {
	var call Call
	call.Type, call.ID, call.Function.Name = "function", "synthetic", req.Tools[0].Function.Name
	call.Function.Arguments = r.decision
	return Response{Calls: []Call{call}}, nil
}

func TestReviewAllSpecialists(t *testing.T) {
	ctx := context.Background()
	for role, action := range map[string]string{
		"customer": "get_product_details", "sales": "get_product_details", "product_inventory": "check_inventory",
		"finance": "read", "analytics": "read", "marketing": "draft", "business_manager": "coordinate",
	} {
		if allow, err := ReviewTask(ctx, reviewFixture{`{"decision":"proceed"}`}, role, action); err != nil || !allow {
			t.Fatal(role, err)
		}
		if allow, err := ReviewTask(ctx, reviewFixture{`{"decision":"review"}`}, role, action); err != nil || allow {
			t.Fatal(role, err)
		}
	}
	for _, raw := range []string{`{"decision":"proceed","action":"send"}`, `{"decision":"proceed"} {}`, `{"decision":"unknown"}`, `null`} {
		if ok, err := ReviewTask(ctx, reviewFixture{raw}, "customer", "get_product_details"); err == nil || ok {
			t.Fatal("untrusted response")
		}
	}
	if ok, err := ReviewTask(ctx, reviewFixture{`{"decision":"proceed"}`}, "marketing", "send_external_payment"); err != nil || ok {
		t.Fatal("model cannot authorize external actions")
	}
}
