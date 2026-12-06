package ingush

import (
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type Hint struct {
	Token  string   `json:"token"`
	Lemmas []string `json:"lemmas"`
}

type Prepared struct {
	Normalized string
	Hints      []Hint
	Uncertain  bool
}

var messageWords = regexp.MustCompile(`[\p{Cyrillic}]+(?:(?:[1Il][\p{Cyrillic}]+)+)?`)

// Prepare keeps dictionary matches as evidence of spelling only. It never
// replaces the original message or interprets a lemma as customer intent.
func (l *Lexicon) Prepare(text string) Prepared {
	normalized := norm.NFC.String(strings.ReplaceAll(text, "ӏ", "Ӏ"))
	result := Prepared{Normalized: normalized, Uncertain: NeedsClarification(normalized)}
	if l == nil {
		return result
	}
	seen := make(map[string]bool)
	for _, token := range messageWords.FindAllString(normalized, 50) {
		word := NormalizeToken(token)
		lookup := word
		if len(l.Lookup(word)) == 0 && len(l.LookupClassVariants(word)) == 0 {
			lookup = NormalizeToken(strings.NewReplacer("1", "Ӏ", "I", "Ӏ", "l", "Ӏ").Replace(token))
		}
		if seen[lookup] {
			continue
		}
		seen[lookup] = true
		var lemmas []string
		add := func(lemma string) {
			if len(lemmas) < 3 && !slices.Contains(lemmas, lemma) {
				lemmas = append(lemmas, lemma)
			}
		}
		for _, match := range l.Lookup(lookup) {
			add(match.Lemma)
		}
		for _, match := range l.LookupClassVariants(lookup) {
			add(match.Lemma)
		}
		if len(lemmas) != 0 {
			if lookup != word {
				result.Uncertain = true
			}
			result.Hints = append(result.Hints, Hint{Token: token, Lemmas: lemmas})
			if len(result.Hints) == 5 {
				break
			}
		}
	}
	return result
}
