package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agent"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/auth"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/catalog"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/costcontrol"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/organizations"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/platform/db"
)

type sample struct {
	ID, Group, Review, Reviewer, Text, Meaning, Intent string
	Entities                                           map[string]string
	AcceptableReply                                    string `json:"acceptable_reply"`
	ExpectedAction                                     string `json:"expected_action"`
	History                                            []struct{ Role, Text string }
}

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, get func(string) string, output io.Writer) error {
	if len(args) != 4 {
		return errors.New("usage: language-review corpus.json case-id organization-uuid conversation-uuid")
	}
	if get("APP_ENV") != "test" || get("ABA_LANGUAGE_REVIEW_AUTHORIZED") != "true" {
		return errors.New("review requires explicit approval in a test environment")
	}
	if !organizations.ValidID(args[2]) || !organizations.ValidID(args[3]) {
		return errors.New("invalid test organization or conversation ID")
	}
	dsn, err := url.Parse(get("DATABASE_URL"))
	if err != nil || dsn.User == nil || dsn.User.Username() != "aba_app" || dsn.Path != "/aba_test" ||
		dsn.Scheme != "postgresql" || dsn.Hostname() != "postgres" {
		return errors.New("isolated Unix-socket aba_test database required")
	}
	query := dsn.Query()
	if len(query) != 2 || len(query["host"]) != 1 || len(query["sslmode"]) != 1 || query.Get("sslmode") != "disable" ||
		!strings.HasPrefix(filepath.Clean(query.Get("host")), "/tmp/aba007-") {
		return errors.New("isolated Unix-socket aba_test database required")
	}
	entry, err := findSample(args[0], args[1])
	if err != nil {
		return err
	}
	c, err := config.LoadAgent(get)
	if err != nil || c.Provider != "openai_compatible" || !c.Live.Ready() || c.Lexicon == nil {
		return errors.New("approved model, budget and reviewed PaydaDosh TSV required")
	}
	email := get("ABA_LANGUAGE_REVIEW_EMAIL")
	if !strings.HasSuffix(email, "@example.test") {
		return errors.New("synthetic reviewer account required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	database, err := db.Open(ctx, dsn.String(), 2, time.Second)
	if err != nil {
		return errors.New("test database unavailable")
	}
	defer database.Close()
	var marker string
	if err := database.Pool.QueryRow(ctx, "SELECT marker FROM platform.test_safety WHERE singleton").Scan(&marker); err != nil || marker != "aba-synthetic-isolated" {
		return errors.New("test database safety marker required")
	}
	authConfig, err := config.LoadAuth(get, "test")
	if err != nil {
		return errors.New("test identity configuration invalid")
	}
	identity := auth.New(database.Pool, authConfig)
	_, token, _, err := identity.Login(ctx, email, get("ABA_LANGUAGE_REVIEW_PASSWORD"), "")
	if err != nil {
		return errors.New("test account authentication failed")
	}
	session, err := identity.Authenticate(ctx, token)
	if err != nil {
		return errors.New("test session unavailable")
	}
	defer func() {
		cleanup, finish := context.WithTimeout(context.Background(), time.Second)
		defer finish()
		_ = identity.Logout(cleanup, session)
	}()
	provider := agent.Metered{Provider: agent.NewProvider(c),
		Ledger: costcontrol.Service{Pool: database.Pool, Config: c},
		Tenant: catalog.Tenant{Session: session, OrganizationID: args[2]}, ConversationID: args[3]}
	history := make([]agent.Message, 0, len(entry.History)+1)
	for _, turn := range entry.History {
		history = append(history, agent.Message{Role: turn.Role, Content: turn.Text})
	}
	history = append(history, agent.Message{Role: "user", Content: entry.Text})
	review, err := agent.ReviewLanguage(ctx, provider, c, history)
	if err != nil {
		return errors.New("language review unavailable or budget denied")
	}
	return json.NewEncoder(output).Encode(map[string]any{"case": entry.ID, "model": c.Model, "review_draft": review})
}

func findSample(path, id string) (sample, error) {
	file, err := os.Open(path)
	if err != nil {
		return sample{}, errors.New("review corpus unavailable")
	}
	defer file.Close()
	var entries []sample
	decoder := json.NewDecoder(io.LimitReader(file, 256*1024))
	if err := decoder.Decode(&entries); err != nil || decoder.Decode(new(any)) != io.EOF {
		return sample{}, errors.New("invalid review corpus")
	}
	for _, entry := range entries {
		if entry.ID != id {
			continue
		}
		reviewed := entry.Review == "native_verified" || (entry.Group == "ru" && entry.Review == "reviewed_russian")
		if reviewed && entry.Reviewer != "" && entry.Text != "" && entry.Meaning != "" &&
			entry.Intent != "" && entry.Entities != nil && entry.AcceptableReply != "" &&
			(entry.ExpectedAction == "answer" || entry.ExpectedAction == "clarify" || entry.ExpectedAction == "handoff") {
			return entry, nil
		}
	}
	return sample{}, errors.New("reviewed and fully annotated corpus entry required")
}
