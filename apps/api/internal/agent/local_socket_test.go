package agent

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
)

func TestPrivateSocketAuthenticationAndAdmission(t *testing.T) {
	dir, err := os.MkdirTemp("", "aba-llm-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "model.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("a", 64)
	entered := make(chan struct{})
	release := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key || r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(401)
			return
		}
		close(entered)
		select {
		case <-release:
			fmt.Fprint(w, `{"choices":[{"message":{}}]}`)
		case <-r.Context().Done():
		}
	})}
	go server.Serve(listener)
	defer server.Close()
	if err := os.WriteFile(filepath.Join(dir, "inference.lock"), nil, 0400); err != nil {
		t.Fatal(err)
	}
	cfg := config.Agent{
		Provider: "openai_compatible", Model: "qwen3-1.7b-q8-0",
		LocalBaseURL: "http://127.0.0.1:18081/v1", LocalSocket: socket, LocalKey: key,
	}
	p, worker := NewProvider(cfg), NewProvider(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req := Request{InputTokens: 4096, OutputTokens: 88}
	done := make(chan error, 1)
	go func() { _, err := p.Generate(ctx, req); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("authenticated request failed: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, busy := worker.Generate(ctx, req)
	close(release)
	if busy == nil || !strings.Contains(busy.Error(), "busy") {
		t.Fatalf("concurrent request was not rejected: %v", busy)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
