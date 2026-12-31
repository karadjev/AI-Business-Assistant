package agent

import (
	"context"
	"testing"
)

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
		if ok, err := ReviewTask(ctx, reviewFixture{raw}, "customer", "read"); err == nil || ok {
			t.Fatal("untrusted response")
		}
	}
}
