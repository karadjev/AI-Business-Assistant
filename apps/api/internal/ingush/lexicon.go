package ingush

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"io"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const Source = "PaydaDosh Ingush frequency dictionary, version 2026.11, https://paydadosh.ru (CC BY 4.0)"
const checksum = "a652165eb8613ffdbaff7a779ea84d2bf59f4234d31b499dc25ccf146fb45cc8"
const Rows = 27774

type Entry struct {
	Lemma string `json:"lemma"`
	POS   string `json:"part_of_speech"`
	Rank  int    `json:"rank"`
}

type Lexicon map[string][]Entry

func Load(input io.Reader) (Lexicon, error) {
	data, err := io.ReadAll(io.LimitReader(input, 8<<20))
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != checksum {
		return nil, errors.New("PaydaDosh TSV does not match the reviewed release")
	}
	csvReader := csv.NewReader(bytes.NewReader(data))
	csvReader.Comma = '\t'
	header, err := csvReader.Read()
	if err != nil || len(header) < 3 || header[0] != "rank" || header[1] != "lemma" || header[2] != "pos" {
		return nil, errors.New("invalid PaydaDosh header")
	}
	lexicon := make(Lexicon, Rows)
	for count := 0; ; count++ {
		row, err := csvReader.Read()
		if err == io.EOF && count == Rows {
			return lexicon, nil
		}
		if err != nil || count >= Rows {
			return nil, errors.New("invalid PaydaDosh row count or format")
		}
		rank, err := strconv.Atoi(row[0])
		lemma := NormalizeToken(row[1])
		if err != nil || rank != count+1 || lemma == "" || row[2] == "" {
			return nil, errors.New("invalid PaydaDosh rank, lemma or tag")
		}
		lexicon[lemma] = append(lexicon[lemma], Entry{Lemma: row[1], POS: row[2], Rank: rank})
	}
}

func NormalizeToken(text string) string {
	text = norm.NFC.String(strings.ToLower(strings.TrimSpace(text)))
	return strings.Map(func(r rune) rune {
		switch r {
		case 'Ӏ', 'ӏ':
			return 'Ӏ'
		case '\u0301':
			return -1
		default:
			return r
		}
	}, text)
}

// NeedsClarification identifies the Cyrillic palochka. Other languages can use
// it too. Preserve the message and all digits instead of inferring intent.
func NeedsClarification(text string) bool {
	return strings.ContainsAny(text, "Ӏӏ")
}
