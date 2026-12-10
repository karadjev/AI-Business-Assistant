package config

import (
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

type WhatsApp struct {
	Key      []byte
	Mode     string
	Versions []string
}

var whatsappGraphVersion = regexp.MustCompile(`^v[1-9][0-9]{0,2}\.[0-9]{1,2}$`)

func LoadWhatsApp(get func(string) string, environment string) (WhatsApp, error) {
	c := WhatsApp{Mode: value(get, "WHATSAPP_TRANSPORT", "mock")}
	if c.Mode != "mock" && c.Mode != "live" {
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
