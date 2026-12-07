package ingush

import (
	"regexp"
	"slices"
	"sort"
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

var messageWords = regexp.MustCompile(`[1Il]?[\p{Cyrillic}]+(?:[1Il][\p{Cyrillic}]+)*[1Il]?`)
var alternativePalotchka = strings.NewReplacer("1", "Ӏ", "I", "Ӏ", "l", "Ӏ")

// Prepare keeps dictionary matches as evidence of spelling only. It never
// replaces the original message or interprets a lemma as customer intent.
func (l *Lexicon) Prepare(text string) Prepared {
	normalized := norm.NFC.String(strings.ReplaceAll(text, "ӏ", "Ӏ"))
	result := Prepared{Normalized: normalized, Uncertain: NeedsClarification(normalized)}
	if l == nil {
		return result
	}
	seen := make(map[string]bool)
	type ranked struct {
		hint     Hint
		priority int
	}
	var candidates []ranked
	for _, token := range messageWords.FindAllString(normalized, 50) {
		word := NormalizeToken(token)
		lookup := word
		if len(l.Lookup(word)) == 0 && len(l.LookupClassVariants(word)) == 0 {
			lookup = NormalizeToken(alternativePalotchka.Replace(token))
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
		variants := l.LookupClassVariants(lookup)
		for _, match := range variants {
			add(match.Lemma)
		}
		if len(lemmas) == 0 {
			continue
		}
		priority := 0
		if len(variants) > 0 {
			priority = 1
		}
		if lookup != word {
			result.Uncertain, priority = true, 2
		}
		if NeedsClarification(lookup) {
			priority = 2
		}
		candidates = append(candidates, ranked{Hint{Token: token, Lemmas: lemmas}, priority})
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].priority > candidates[j].priority })
	for _, c := range candidates[:min(5, len(candidates))] {
		result.Hints = append(result.Hints, c.hint)
	}
	return result
}
