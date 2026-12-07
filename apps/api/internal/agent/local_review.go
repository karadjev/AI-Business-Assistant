package agent

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func localReviewProvider(base, model string) (Compatible, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil ||
		u.Path != "/v1" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return Compatible{}, errors.New("evaluation requires http://127.0.0.1:<port>/v1")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1024 || port > 65535 || model == "" || len(model) > 128 {
		return Compatible{}, errors.New("invalid local evaluation port or model")
	}
	// The separate evaluator has no business tools, secrets, or production wiring.
	// Dialing a literal address and rejecting redirects keeps the request on this host.
	client := &http.Client{
		Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext},
		Timeout:       90 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return Compatible{Model: model, Endpoint: u.String() + "/chat/completions", Client: client}, nil
}
