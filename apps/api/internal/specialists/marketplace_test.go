package specialists

import "testing"

func TestMarketplaceCombinations(t *testing.T) {
	codes := []string{"CUSTOMER_SUPPORT", "SALES", "INVENTORY", "MARKETING", "FINANCE", "ANALYTICS", "BUSINESS_MANAGER"}
	for mask := 0; mask < 1<<len(codes); mask++ {
		selected := []string{}
		for index, code := range codes {
			if mask&(1<<index) != 0 {
				selected = append(selected, code)
			}
		}

		quote, ok := AgentQuote(selected)
		if !ok || quote.Currency != "RUB" || quote.MonthlyTotalKopecks != int64(len(selected))*299000 || len(quote.Products) != len(selected) {
			t.Fatalf("selection %v: got %+v, accepted=%v", selected, quote, ok)
		}
		for index, product := range quote.Products {
			if product.Code != selected[index] || product.MonthlyPriceKopecks != 299000 {
				t.Fatalf("selection %v: unexpected product %+v", selected, product)
			}
		}
	}
}

func TestMarketplaceRejectsInvalidSelection(t *testing.T) {
	for _, codes := range [][]string{nil, {""}, {"UNKNOWN"}, {"FINANCE", "FINANCE"}, {"FINANCE", "UNKNOWN"}} {
		if _, ok := AgentQuote(codes); ok {
			t.Fatalf("accepted invalid selection %v", codes)
		}
	}
}
