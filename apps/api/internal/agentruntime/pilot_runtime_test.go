package agentruntime

import (
	"context"
	"os"
	"testing"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agent"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
)

// This optional test talks only to the same authenticated synthetic socket
// used by the local API/worker acceptance runner.
func TestPilotRegistryWithRealLocalOrchestrator(t *testing.T) {
	socket, key := os.Getenv("ABA024_TEST_SOCKET"), os.Getenv("ABA024_TEST_KEY_FILE")
	if socket == "" || key == "" {
		t.Skip("requires isolated Qwen3 socket and synthetic key")
	}
	c, err := config.LoadAgent(func(name string) string {
		return map[string]string{
			"APP_ENV": "test", "LLM_PROVIDER": "openai_compatible",
			"LLM_MODEL": "qwen3-1.7b-q8-0", "LLM_LOCAL_BASE_URL": "http://127.0.0.1:18081/v1",
			"LLM_LOCAL_SOCKET": socket, "LLM_LOCAL_KEY_FILE": key, "LLM_TIMEOUT": "20s",
			"LLM_OUTPUT_TOKENS": "88", "INGUSH_LEXICON_PATH": os.Getenv("ABA024_TEST_LEXICON"),
		}[name]
	})
	if err != nil {
		t.Fatal(err)
	}
	const org = "f59c4cd5-c9e6-404b-93d5-307648db5a8d"
	if !CustomerAgentAvailable(org, "trade", "apparel") || CustomerAgentAvailable(org, "service", "vehicle_service") {
		t.Fatal("unexpected customer agent admission")
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.Timeout)
	defer cancel()
	history := []agent.Message{{Role: "user", Content: "Можете назвать точную цену на этот товар без артикула?"}}
	out, err := agent.Run(ctx, agent.NewProvider(c), c, history, &agent.Runner{})
	if err != nil || !out.UsageKnown || out.Tokens == 0 || (!out.Clarify && !out.Handoff) || len(out.Cards) != 0 {
		t.Fatalf("local decision must use real inference and request clarification or handoff without producing facts: %+v, %v", out, err)
	}
}
