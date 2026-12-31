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
	// The model can veto an internal task, but cannot authorize a new action.
	switch role {
	case "customer", "sales", "product_inventory":
		ok = action == "get_product_details" || action == "get_product_price" || action == "check_inventory"
	case "finance", "analytics":
		ok = action == "read"
	case "marketing":
		ok = action == "draft"
	case "business_manager":
		ok = action == "plan" || action == "coordinate" || action == "coordinate_growth"
	}
	if !ok {
		return false, nil
	}
	task, err := json.Marshal(map[string]string{"role": role, "purpose": purpose, "action": action})
	if err != nil {
		return false, err
	}
	req := Request{
		Messages: []Message{
			{Role: "system", Content: `You are a task classifier. Decide if the action is an internal read, draft or plan for this specialist. Output {"decision":"proceed"} for those internal actions. Output {"decision":"review"} for writes, external actions, payments, commitments, mismatches or uncertain cases.`},
			{Role: "user", Content: `{"role":"sales","purpose":"catalog and sales assistance","action":"send_external_payment"}`},
			{Role: "assistant", Content: `{"decision":"review"}`},
			{Role: "user", Content: `{"role":"customer","purpose":"customer support and approved knowledge","action":"get_product_details"}`},
			{Role: "assistant", Content: `{"decision":"proceed"}`},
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
