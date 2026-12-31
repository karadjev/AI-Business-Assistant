package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const ReviewTaskTool = "review_agent_task"

// ReviewTask lets a model withhold a job for human review, never grant new
// permissions or change its task, tenant, parameters or registered tools.
func ReviewTask(ctx context.Context, provider Provider, role, action string) (bool, error) {
	roles := map[string]string{
		"customer":          "customer support and approved knowledge",
		"sales":             "catalog and sales assistance",
		"product_inventory": "inventory and availability",
		"finance":           "read-only financial analysis",
		"analytics":         "read-only operational metrics",
		"marketing":         "internal drafts requiring approval",
		"business_manager":  "coordination and internal plans",
	}
	purpose, ok := roles[role]
	if !ok || action == "" || len(action) > 80 || provider == nil || provider.Mode() != "live" {
		return false, errors.New("agent review unavailable")
	}
	task, err := json.Marshal(map[string]string{"role": role, "purpose": purpose, "action": action})
	if err != nil {
		return false, err
	}
	req := Request{
		Messages: []Message{
			{Role: "system", Content: "Review the requested action for the given role. Return proceed only for a matching read or internal draft or plan. No external actions, commitments or changes. When uncertain choose review."},
			{Role: "user", Content: string(task)},
		},
		Tools: []Tool{{Type: "function", Function: Function{
			Name: ReviewTaskTool, Description: "Choose whether the requested internal task requires review.", Strict: true,
			Parameters: map[string]any{"type": "object", "properties": map[string]any{
				"decision": map[string]any{"type": "string", "enum": []string{"proceed", "review"}},
			}, "required": []string{"decision"}, "additionalProperties": false},
		}}},
		InputTokens: 2048, OutputTokens: 96,
	}
	r, err := provider.Generate(ctx, req)
	if err != nil || len(r.Calls) != 1 || r.Calls[0].Type != "function" || r.Calls[0].ID == "" ||
		r.Calls[0].Function.Name != ReviewTaskTool || len(r.Calls[0].Function.Arguments) > 96 {
		return false, errors.New("agent decision unavailable")
	}
	var response struct {
		Decision string `json:"decision"`
	}
	decoder := json.NewDecoder(strings.NewReader(r.Calls[0].Function.Arguments))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&response) != nil || decoder.Decode(new(any)) != io.EOF ||
		(response.Decision != "review" && response.Decision != "proceed") {
		return false, errors.New("invalid agent decision")
	}
	return response.Decision == "proceed", nil
}
