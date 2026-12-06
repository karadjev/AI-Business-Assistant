package catalog

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

var ErrCSV = errors.New("CSV отклонён: нужны заголовки и строки в UTF-8, до 1 MiB, 500 строк и 24 колонок")

func ReadCSV(ctx context.Context, data []byte) (Grid, error) {
	if len(data) > MaxXLSXBytes || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, ErrCSV
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	reader := csv.NewReader(bytes.NewReader(data))
	headers, err := reader.Read()
	// Excel installations using decimal commas commonly export semicolons.
	if (err != nil || len(headers) == 1) && bytes.Contains(data[:reader.InputOffset()], []byte(";")) {
		reader = csv.NewReader(bytes.NewReader(data))
		reader.Comma = ';'
		headers, err = reader.Read()
	}
	if err != nil || len(headers) > MaxImportColumns {
		return nil, ErrCSV
	}
	for i, value := range headers {
		headers[i] = strings.TrimSpace(value)
		if headers[i] == "" || len(headers[i]) > 120 || strings.HasPrefix(headers[i], "=") {
			return nil, ErrCSV
		}
	}
	grid := Grid{headers}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(grid) > MaxImportRows {
			return nil, ErrCSV
		}
		for i, value := range record {
			record[i] = strings.TrimSpace(value)
			if len(value) > 16384 || strings.HasPrefix(record[i], "=") {
				return nil, ErrCSV
			}
		}
		grid = append(grid, record)
	}
	encoded, err := json.Marshal(grid)
	if err != nil || len(encoded) > 2<<20 || len(grid) < 2 {
		return nil, ErrCSV
	}
	return grid, nil
}
