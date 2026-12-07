package ingush

import "testing"

func TestPrepareKeepsMeaningUnverified(t *testing.T) {
	l := &Lexicon{
		lemmas:   map[string][]Entry{"кӀант": {{Lemma: "кӀант", POS: "NOUN"}}},
		variants: map[string][]ClassVariant{"вала": {{Entry: Entry{Lemma: "дала"}}}},
	}
	for _, test := range []struct {
		input     string
		uncertain bool
		hints     int
	}{
		{"цена 2990 ₽", false, 0},
		{"SKU A1", false, 0},
		{"КӏАНТ 2990 ₽", true, 1},
		{"к1ант 2990 ₽", true, 1},
		{"вала 2990 ₽", false, 1},
	} {
		got := l.Prepare(test.input)
		if got.Uncertain != test.uncertain || len(got.Hints) != test.hints {
			t.Errorf("%s: %+v", test.input, got)
		}
	}
	got := (*Lexicon)(nil).Prepare("КӏАНТ 2990 ₽")
	if !got.Uncertain || got.Normalized != "КӀАНТ 2990 ₽" {
		t.Fatal(got)
	}
}

func TestPreparePrioritizesVerifiedSpellingHints(t *testing.T) {
	lexicon := &Lexicon{lemmas: map[string][]Entry{
		"один": {{Lemma: "один"}}, "два": {{Lemma: "два"}}, "три": {{Lemma: "три"}},
		"четыре": {{Lemma: "четыре"}}, "пять": {{Lemma: "пять"}}, "Ӏала": {{Lemma: "Ӏала"}},
	}}
	prepared := lexicon.Prepare("один два три четыре пять 1ала")
	if !prepared.Uncertain || len(prepared.Hints) != 5 || prepared.Hints[0].Token != "1ала" {
		t.Fatalf("spelling hint lost after common tokens: %+v", prepared)
	}
}
