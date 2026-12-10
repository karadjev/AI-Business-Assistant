package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/agent"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/config"
	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/ingush"
)

var corpusColumns = []string{
	"id", "group", "coverage", "text", "history", "meaning", "intent", "entities",
	"acceptable_reply", "expected_action", "review", "reviewer",
}

func readCorpus(path string) ([]sample, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("review corpus unavailable")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256*1024 {
		return nil, errors.New("review corpus must be a regular file up to 256 KiB")
	}
	var entries []sample
	if filepath.Ext(path) == ".csv" {
		reader := csv.NewReader(file)
		rows, err := reader.ReadAll()
		if err != nil || len(rows) < 2 || len(rows[0]) == 0 {
			return nil, errors.New("invalid CSV corpus columns")
		}
		rows[0][0] = strings.TrimPrefix(rows[0][0], "\ufeff")
		hasExpectedFAQ := slices.Equal(rows[0], append(slices.Clone(corpusColumns), "expected_faq"))
		if !hasExpectedFAQ && !slices.Equal(rows[0], corpusColumns) {
			return nil, errors.New("invalid CSV corpus columns")
		}
		for _, row := range rows[1:] {
			entry := sample{ID: row[0], Group: row[1], Text: row[3], Meaning: row[5], Intent: row[6],
				AcceptableReply: row[8], ExpectedAction: row[9], Review: row[10], Reviewer: row[11]}
			if hasExpectedFAQ {
				entry.ExpectedFAQ = row[12]
			}
			if (row[4] != "" && json.Unmarshal([]byte(row[4]), &entry.History) != nil) ||
				(row[7] != "" && json.Unmarshal([]byte(row[7]), &entry.Entities) != nil) {
				return nil, errors.New("history and entities must use JSON")
			}
			entries = append(entries, entry)
		}
	} else {
		decoder := json.NewDecoder(file)
		if err := decoder.Decode(&entries); err != nil || decoder.Decode(new(any)) != io.EOF {
			return nil, errors.New("invalid JSON corpus")
		}
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.ID == "" || seen[entry.ID] || !slices.Contains([]string{"ru", "inh", "mixed", "ambiguous"}, entry.Group) {
			return nil, errors.New("invalid case ID or language group")
		}
		seen[entry.ID] = true
	}
	return entries, nil
}

func runLocal(args []string, output io.Writer) error {
	flags := flag.NewFlagSet("language-review local", flag.ContinueOnError)
	base := flags.String("base", "http://127.0.0.1:8080/v1", "literal loopback URL")
	model := flags.String("model", "", "model ID advertised by local server")
	corpus := flags.String("corpus", "", "synthetic JSON or CSV corpus")
	lexicon := flags.String("lexicon", "", "reviewed PaydaDosh TSV")
	caseID := flags.String("case", "", "optional case ID")
	parallel := flags.Int("parallel", 1, "concurrent synthetic dialogues (1–4)")
	preliminary := flags.Bool("preliminary", false, "include Russian draft controls")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *model == "" || *corpus == "" || *lexicon == "" || *parallel < 1 || *parallel > 4 || flags.NArg() != 0 {
		return errors.New("specify model, corpus, lexicon and parallelism between 1 and 4")
	}
	entries, err := readCorpus(*corpus)
	if err != nil {
		return err
	}
	var selected []sample
	for _, entry := range entries {
		if *caseID != "" && *caseID != entry.ID {
			continue
		}
		if entry.reviewed() || (*preliminary && entry.Group == "ru" && entry.Review == "russian_control_draft" && entry.Text != "") {
			selected = append(selected, entry)
		}
	}
	if len(selected) == 0 {
		return errors.New("no reviewed cases selected")
	}
	file, err := os.Open(*lexicon)
	if err != nil {
		return errors.New("reviewed PaydaDosh TSV unavailable")
	}
	defer file.Close()
	dictionary, err := ingush.Load(file)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan sample)
	results := make(chan localResult)
	var workers sync.WaitGroup
	for range *parallel {
		workers.Go(func() {
			for entry := range jobs {
				for _, withDictionary := range []bool{false, true} {
					result := measure(ctx, *base, *model, entry, withDictionary, dictionary)
					select {
					case results <- result:
					case <-ctx.Done():
						return
					}
				}
			}
		})
	}
	go func() {
		defer close(jobs)
		for _, entry := range selected {
			select {
			case jobs <- entry:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { workers.Wait(); close(results) }()
	encoder := json.NewEncoder(output)
	failed := false
	for result := range results {
		if err := encoder.Encode(result); err != nil {
			return err
		}
		failed = failed || result.Error != ""
	}
	if failed {
		return errors.New("one or more local model requests failed")
	}
	return nil
}

type localResult struct {
	Case           string                `json:"case"`
	Group          string                `json:"group"`
	Model          string                `json:"model"`
	ReviewLevel    string                `json:"review_level"`
	ExpectedFAQ    string                `json:"expected_faq,omitempty"`
	PaydaDosh      bool                  `json:"paydadosh"`
	WallMS         int64                 `json:"wall_ms"`
	PromptTokens   *int                  `json:"prompt_tokens,omitempty"`
	OutputTokens   *int                  `json:"output_tokens,omitempty"`
	TokensPerWallS *float64              `json:"output_tokens_per_wall_second,omitempty"`
	Draft          *agent.LanguageReview `json:"draft,omitempty"`
	Error          string                `json:"error,omitempty"`
}

func measure(ctx context.Context, base, model string, entry sample, withDictionary bool, dictionary *ingush.Lexicon) localResult {
	cfg := config.Agent{Model: model, InputTokens: 4096, OutputTokens: 384}
	if withDictionary {
		cfg.Lexicon = dictionary
	}
	var history []agent.Message
	for _, turn := range entry.History {
		history = append(history, agent.Message{Role: turn.Role, Content: turn.Text})
	}
	history = append(history, agent.Message{Role: "user", Content: entry.Text})
	business := &agent.ReviewContext{Business: "Вымышленная тестовая организация. Товары и услуги.", Approved: map[string]string{
		"Когда работает тестовый офис?":             "Тестовый офис работает по будням с 09:00 до 17:00.",
		"Какие услуги предоставляет тестовый офис?": "Тестовый офис предоставляет диагностику.",
	}}
	start := time.Now()
	draft, usage, err := agent.LocalReview(ctx, base, cfg, history, business)
	elapsed := time.Since(start)
	result := localResult{Case: entry.ID, Group: entry.Group, Model: model, ReviewLevel: entry.Review,
		ExpectedFAQ: entry.ExpectedFAQ, PaydaDosh: withDictionary, WallMS: elapsed.Milliseconds()}
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.Draft = &draft
	if usage.UsageKnown {
		speed := float64(usage.OutputTokens) / elapsed.Seconds()
		result.PromptTokens, result.OutputTokens, result.TokensPerWallS = &usage.InputTokens, &usage.OutputTokens, &speed
	}
	return result
}
