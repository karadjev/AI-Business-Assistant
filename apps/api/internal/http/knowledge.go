package httpapi

import (
	"net/http"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/catalog"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/conversations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/knowledge"
)

func knowledgeRoutes(register func(string, string, func(http.ResponseWriter, *http.Request, auth.Session)), identity *auth.Service,
	decode func(http.ResponseWriter, *http.Request, any) bool, fail func(http.ResponseWriter, *http.Request, error)) {
	const path = "/api/v1/organizations/{id}/knowledge"
	service := knowledge.Service{Pool: identity.Pool}
	for _, method := range []string{"GET", "POST"} {
		register(method, path, func(w http.ResponseWriter, r *http.Request, session auth.Session) {
			if err := identity.Limit(r.Context(), "knowledge:"+session.User.ID, 60, time.Minute); err != nil {
				fail(w, r, err)
				return
			}
			var change *knowledge.Change
			if method == "POST" {
				change = new(knowledge.Change)
				if !decode(w, r, change) {
					return
				}
			}
			result, err := service.Manage(r.Context(), catalog.Tenant{Session: session, OrganizationID: r.PathValue("id")}, change)
			if err != nil {
				fail(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, result)
		})
	}
}

func installmentRoutes(register func(string, string, func(http.ResponseWriter, *http.Request, auth.Session)), identity *auth.Service, chat *conversations.Service,
	decode func(http.ResponseWriter, *http.Request, any) bool, fail func(http.ResponseWriter, *http.Request, error)) {
	const path = "/api/v1/organizations/{id}/installment-demo"
	for _, method := range []string{"GET", "POST"} {
		register(method, path, func(w http.ResponseWriter, r *http.Request, session auth.Session) {
			if err := identity.Limit(r.Context(), "installment-demo:"+session.User.ID, 30, time.Minute); err != nil {
				fail(w, r, err)
				return
			}
			var change *conversations.InstallmentAction
			if method == "POST" {
				change = new(conversations.InstallmentAction)
				if !decode(w, r, change) {
					return
				}
			}
			result, err := chat.InstallmentDemo(r.Context(), catalog.Tenant{Session: session, OrganizationID: r.PathValue("id")}, change)
			if err != nil {
				fail(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, result)
		})
	}
}
