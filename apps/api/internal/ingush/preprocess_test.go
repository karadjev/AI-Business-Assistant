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
