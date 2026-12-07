package agent

import (
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
)

func localReviewProvider(base, model string) (Compatible, error) {
	if err := config.ValidateLoopbackLLM(base); err != nil {
		return Compatible{}, err
	}
	if model == "" || len(model) > 128 {
		return Compatible{}, errors.New("invalid local model")
	}
	// The loopback transport takes no external credentials.
	// Dialing a literal address and rejecting redirects keeps the request on this host.
	client := &http.Client{
		Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext},
		Timeout:       90 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return Compatible{Model: model, Endpoint: base + "/chat/completions", Client: client, loopback: true}, nil
}
