//go:build integration

package integration

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Existing fixtures construct requests with relative URLs. Send them over
// loopback to exercise cookies, headers and the real HTTP transport.
func httpOverLoopback(t *testing.T, server *httptest.Server, fixture *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	r, err := http.NewRequestWithContext(fixture.Context(), fixture.Method, server.URL+fixture.URL.RequestURI(), fixture.Body)
	if err != nil {
		t.Fatal(err)
	}
	r.Header = fixture.Header.Clone()
	res, err := server.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out := httptest.NewRecorder()
	out.HeaderMap = res.Header.Clone()
	out.WriteHeader(res.StatusCode)
	if _, err = io.Copy(out, res.Body); err != nil {
		t.Fatal(err)
	}
	return out
}
