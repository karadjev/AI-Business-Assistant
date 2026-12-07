package main

import (
	"slices"
	"testing"
)

func TestFounderCorpusKeepsUnreviewedSlotsOutOfAcceptance(t *testing.T) {
	entries, err := readCorpus("../../internal/ingush/testdata/acceptance-aba008.csv")
	if err != nil {
		t.Fatal(err)
	}
	groups := map[string]int{}
	for _, entry := range entries {
		groups[entry.Group]++
		if entry.reviewed() {
			t.Fatalf("entry %q claims a review", entry.ID)
		}
		if entry.Group != "ru" && entry.Text != "" {
			t.Fatalf("entry %q gained an unverified example", entry.ID)
		}
	}
	if len(entries) != 40 || !slices.Equal([]int{groups["ru"], groups["inh"], groups["mixed"], groups["ambiguous"]}, []int{10, 15, 10, 5}) {
		t.Fatal(groups)
	}
}
