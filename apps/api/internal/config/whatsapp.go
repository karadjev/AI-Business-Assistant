package config

import (
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

type WhatsApp struct {
	Key                []byte
	Mode               string
	Versions           []string
	PlatformBudget     int64
	OrganizationBudget int64
	Authorized         bool
}

var whatsappGraphVersion = regexp.MustCompile(`^v[1-9][0-9]{0,2}\.[0-9]{1,2}$`)

func LoadWhatsApp(get func(string) string, environment string) (WhatsApp, error) {
	c := WhatsApp{Mode: value(get, "WHATSAPP_TRANSPORT", "mock")}
	if environment == "production" {
		if c.Mode == "live" {
			return productionWhatsApp(get)
		}
		if c.Mode != "disabled" || get("WHATSAPP_ENCRYPTION_KEY") != "" {
			return c, errors.New("production WhatsApp requires an approved Cloud profile")
		}
	}
	if c.Mode != "mock" && c.Mode != "live" && !(environment == "production" && c.Mode == "disabled") {
		return c, errors.New("invalid WhatsApp transport")
	}
	if v := get("WHATSAPP_SENDING_KILL_SWITCH"); v != "" && v != "true" {
		return c, errors.New("WhatsApp sending kill switch must remain enabled")
	}
	for _, key := range []string{"WHATSAPP_LIVE_ENABLED", "WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED"} {
		v := get(key)
		if v != "" && v != "false" {
			return c, errors.New("WhatsApp live access is not authorized")
		}
	}
	if v := get("WHATSAPP_MONETARY_BUDGET_RUB"); v != "" && v != "0" {
		return c, errors.New("WhatsApp budget must remain zero")
	}
	if v := get("WHATSAPP_ENCRYPTION_KEY"); v != "" {
		var e error
		c.Key, e = hex.DecodeString(v)
		if e != nil || len(c.Key) != 32 || environment == "production" {
			return WhatsApp{}, errors.New("invalid or prohibited WhatsApp configuration")
		}
	}
	if c.Mode == "live" {
		if environment != "development" || len(c.Key) != 32 {
			return WhatsApp{}, errors.New("preparing WhatsApp Cloud requires development and an encryption key")
		}
		for _, raw := range strings.Split(get("WHATSAPP_GRAPH_VERSIONS"), ",") {
			v := strings.TrimSpace(raw)
			if !whatsappGraphVersion.MatchString(v) {
				return WhatsApp{}, errors.New("WhatsApp Cloud requires approved Graph versions")
			}
			c.Versions = append(c.Versions, v)
		}
	}
	return c, nil
}

func productionWhatsApp(get func(string) string) (WhatsApp, error) {
	c := WhatsApp{Mode: "live"}
	if get("ABA_RUNTIME_PROFILE") != "production" || get("ABA_WHATSAPP_PRIVACY_APPROVED") != "true" ||
		get("WHATSAPP_LIVE_ENABLED") != "true" || get("WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED") != "true" ||
		get("WHATSAPP_SENDING_KILL_SWITCH") != "false" {
		return c, errors.New("WhatsApp Cloud requires explicit authorization")
	}
	key, err := hex.DecodeString(get("WHATSAPP_ENCRYPTION_KEY"))
	if err != nil || len(key) != 32 {
		return c, errors.New("WhatsApp Cloud requires a dedicated encryption key")
	}
	c.Key = key
	for _, v := range strings.Split(get("WHATSAPP_GRAPH_VERSIONS"), ",") {
		if !whatsappGraphVersion.MatchString(v) {
			return c, errors.New("WhatsApp Cloud requires approved Graph versions")
		}
		c.Versions = append(c.Versions, v)
	}
	platform, err := strconv.ParseInt(get("WHATSAPP_MONETARY_BUDGET_RUB"), 10, 64)
	if err != nil || platform <= 0 || platform > 1000000000 {
		return c, errors.New("WhatsApp Cloud requires an approved platform budget")
	}
	tenant, err := strconv.ParseInt(get("WHATSAPP_ORG_BUDGET_RUB"), 10, 64)
	if err != nil || tenant <= 0 || tenant > platform {
		return c, errors.New("WhatsApp Cloud requires an approved organization budget")
	}
	c.PlatformBudget, c.OrganizationBudget, c.Authorized = platform, tenant, true
	return c, nil
}
