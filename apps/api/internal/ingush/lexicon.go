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

type ClassVariant struct {
	Entry
	Form        string `json:"form"`
	Occurrences int    `json:"occurrences"`
}

type Lexicon struct {
	lemmas   map[string][]Entry
	variants map[string][]ClassVariant
}

func (l *Lexicon) Lookup(token string) []Entry {
	return l.lemmas[NormalizeToken(token)]
}

func (l *Lexicon) LookupClassVariants(token string) []ClassVariant {
	return l.variants[NormalizeToken(token)]
}

func Load(input io.Reader) (*Lexicon, error) {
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
	const classVariantsColumn = 14
	if err != nil || len(header) != classVariantsColumn+1 || header[0] != "rank" || header[1] != "lemma" ||
		header[2] != "pos" || header[classVariantsColumn] != "class_variants" {
		return nil, errors.New("invalid PaydaDosh header")
	}
	lexicon := &Lexicon{lemmas: make(map[string][]Entry, Rows), variants: make(map[string][]ClassVariant)}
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
		entry := Entry{Lemma: row[1], POS: row[2], Rank: rank}
		lexicon.lemmas[lemma] = append(lexicon.lemmas[lemma], entry)
		if err = lexicon.addClassVariants(entry, row[classVariantsColumn]); err != nil {
			return nil, err
		}
	}
}

func (l *Lexicon) addClassVariants(entry Entry, field string) error {
	if field == "" {
		return nil
	}
	for _, value := range strings.Split(field, ", ") {
		form, rawCount, found := strings.Cut(value, ":")
		token := NormalizeToken(form)
		count, err := strconv.Atoi(rawCount)
		if !found || token == "" || err != nil || count <= 0 {
			return errors.New("invalid PaydaDosh class variant")
		}
		l.variants[token] = append(l.variants[token], ClassVariant{Entry: entry, Form: form, Occurrences: count})
	}
	return nil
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
