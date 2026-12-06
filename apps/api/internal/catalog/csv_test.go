package catalog

import (
	"context"
	"strings"
	"testing"
)

func TestReadCSV(t *testing.T) {
	grid, err := ReadCSV(context.Background(), []byte("\ufeffsku;name;price\r\nDEMO;\"Устройство; 30W\";12,30\r\n"))
	if err != nil || len(grid) != 2 || grid[1][1] != "Устройство; 30W" || grid[1][2] != "12,30" {
		t.Fatalf("grid=%v err=%v", grid, err)
	}
	for _, input := range []string{"sku,name\nDEMO", "sku,name\nDEMO,=1", "sku,\nDEMO,Alpha", "sku,name\nA,\x00", "sku\n" + strings.Repeat("X\n", 501)} {
		if _, err := ReadCSV(context.Background(), []byte(input)); err == nil {
			t.Fatalf("accepted invalid CSV %q", input)
		}
	}
}
