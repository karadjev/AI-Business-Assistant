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
