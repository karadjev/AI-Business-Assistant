package specialists

const (
	agentPriceKopecks        int64 = 299000
	fullBusinessCode               = "FULL_BUSINESS"
	fullBusinessPriceKopecks int64 = 1800000
)

type AgentPlan struct {
	Code                string `json:"code"`
	MonthlyPriceKopecks int64  `json:"monthly_price_kopecks"`
}

type Product struct {
	AgentID             string `json:"agent_id"`
	Code                string `json:"code"`
	MonthlyPriceKopecks int64  `json:"monthly_price_kopecks"`
}

type Marketplace struct {
	Currency     string    `json:"currency"`
	Products     []Product `json:"products"`
	FullBusiness AgentPlan `json:"full_business"`
}

type Quote struct {
	Currency            string    `json:"currency"`
	Products            []Product `json:"products"`
	PlanCode            string    `json:"plan_code"`
	MonthlyTotalKopecks int64     `json:"monthly_total_kopecks"`
}

func AgentMarketplace() Marketplace {
	codes := map[string]string{
		"customer": "CUSTOMER_SUPPORT", "sales": "SALES", "product_inventory": "INVENTORY",
		"marketing": "MARKETING", "finance": "FINANCE", "analytics": "ANALYTICS",
		"business_manager": "BUSINESS_MANAGER",
	}
	products := make([]Product, 0, len(ids))
	for _, agentID := range ids {
		products = append(products, Product{agentID, codes[agentID], agentPriceKopecks})
	}
	return Marketplace{Currency: "RUB", Products: products, FullBusiness: AgentPlan{fullBusinessCode, fullBusinessPriceKopecks}}
}

func AgentQuote(codes []string) (Quote, bool) {
	catalog := AgentMarketplace()
	if codes == nil || len(codes) > len(catalog.Products) {
		return Quote{}, false
	}
	if len(codes) == 1 && codes[0] == catalog.FullBusiness.Code {
		return Quote{Currency: catalog.Currency, PlanCode: fullBusinessCode, Products: []Product{},
			MonthlyTotalKopecks: catalog.FullBusiness.MonthlyPriceKopecks}, true
	}
	selected := make(map[string]bool, len(codes))
	for _, code := range codes {
		selected[code] = true
	}

	quote := Quote{Currency: catalog.Currency, PlanCode: "INDIVIDUAL", Products: make([]Product, 0, len(codes))}
	for _, product := range catalog.Products {
		if selected[product.Code] {
			quote.Products = append(quote.Products, product)
			quote.MonthlyTotalKopecks += product.MonthlyPriceKopecks
		}
	}
	return quote, len(quote.Products) == len(codes)
}
