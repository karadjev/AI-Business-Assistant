package specialists

const agentPriceKopecks int64 = 299000

type Product struct {
	AgentID             string `json:"agent_id"`
	Code                string `json:"code"`
	MonthlyPriceKopecks int64  `json:"monthly_price_kopecks"`
}

type Marketplace struct {
	Currency string    `json:"currency"`
	Products []Product `json:"products"`
}

type Quote struct {
	Currency            string    `json:"currency"`
	Products            []Product `json:"products"`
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
	return Marketplace{Currency: "RUB", Products: products}
}

func AgentQuote(codes []string) (Quote, bool) {
	catalog := AgentMarketplace()
	if codes == nil || len(codes) > len(catalog.Products) {
		return Quote{}, false
	}
	selected := make(map[string]bool, len(codes))
	for _, code := range codes {
		selected[code] = true
	}

	quote := Quote{Currency: catalog.Currency, Products: make([]Product, 0, len(codes))}
	for _, product := range catalog.Products {
		if selected[product.Code] {
			quote.Products = append(quote.Products, product)
			quote.MonthlyTotalKopecks += product.MonthlyPriceKopecks
		}
	}
	return quote, len(quote.Products) == len(codes)
}
