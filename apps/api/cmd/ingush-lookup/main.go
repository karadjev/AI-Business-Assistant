package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/karadjev/AI-Business-Assistant/apps/api/internal/ingush"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 3 {
		return fmt.Errorf("usage: ingush-lookup <reviewed TSV file> <word>")
	}
	file, err := os.Open(os.Args[1])
	if err != nil {
		return err
	}
	defer file.Close()
	lexicon, err := ingush.Load(file)
	if err != nil {
		return err
	}
	items := lexicon.Lookup(os.Args[2])
	if items == nil {
		items = []ingush.Entry{}
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Source   string                `json:"source"`
		Rows     int                   `json:"dataset_rows"`
		Items    []ingush.Entry        `json:"matches"`
		Variants []ingush.ClassVariant `json:"class_variant_matches,omitempty"`
	}{ingush.Source, ingush.Rows, items, lexicon.LookupClassVariants(os.Args[2])})
}
