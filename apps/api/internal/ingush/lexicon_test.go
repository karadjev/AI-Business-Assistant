package ingush

import (
	"strings"
	"testing"
)

func TestNormalizationPreservesCommercialNumbers(t *testing.T) {
	if value := NormalizeToken(" КӏАНТ 2990 ₽ "); value != "кӀант 2990 ₽" {
		t.Fatalf("unexpected normalized form %q", value)
	}
	if !NeedsClarification("кӀант 2990 ₽") || NeedsClarification("SKU 1, 2990 ₽") {
		t.Fatal("ambiguous text gate changed a numeric SKU")
	}
	if _, err := Load(strings.NewReader("rank\tlemma\tpos\n")); err == nil {
		t.Fatal("unreviewed dataset accepted")
	}
}

func TestClassVariantLookupPreservesAmbiguity(t *testing.T) {
	l := &Lexicon{variants: make(map[string][]ClassVariant)}
	a := Entry{Lemma: "synthetic-a", POS: "VERB", Rank: 1}
	b := Entry{Lemma: "synthetic-b", POS: "VERB", Rank: 2}
	if err := l.addClassVariants(a, "тӀабаха:2, Ӏоваха:1"); err != nil {
		t.Fatal(err)
	}
	if err := l.addClassVariants(b, "тӀабаха:3"); err != nil {
		t.Fatal(err)
	}
	got := l.LookupClassVariants(" ТӏАБАХА ")
	if len(got) != 2 || got[0].Entry != a || got[1].Entry != b || got[1].Occurrences != 3 {
		t.Fatalf("class variant lost a candidate or its evidence: %+v", got)
	}
	if len(l.Lookup("тӀабаха")) != 0 || len(l.LookupClassVariants("т1абаха")) != 0 {
		t.Fatal("class variant became an exact lemma or rewrote a numeric token")
	}
	if err := l.addClassVariants(a, "malformed"); err == nil {
		t.Fatal("invalid class variant accepted")
	}
}
