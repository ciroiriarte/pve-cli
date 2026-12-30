package output

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestSortByValue(t *testing.T) {
	for _, c := range []struct{ name, in, asc, desc string }{
		{"percentages", "9.0% 80.0% 100.0% 12.5%", "9.0% 12.5% 80.0% 100.0%", "100.0% 80.0% 12.5% 9.0%"},
		{"sizes", "1.5GiB 900.0MiB 2.0TiB 512B 0B 10.0KiB", "0B 512B 10.0KiB 900.0MiB 1.5GiB 2.0TiB", "2.0TiB 1.5GiB 900.0MiB 10.0KiB 512B 0B"},
		{"short sizes", "32G 512M 1T", "512M 32G 1T", "1T 32G 512M"},
		{"ids", "1000 102 99", "99 102 1000", "1000 102 99"},
		{"uptimes", "10d0h 3d4h 2h5m 45m", "45m 2h5m 3d4h 10d0h", "10d0h 3d4h 2h5m 45m"},
		{"ages", "3h 50s 2d 20m", "50s 20m 3h 2d", "2d 3h 20m 50s"},
		{"empty cells last", "- 5 _ 10", "5 10 - _", "10 5 - _"},
		{"numbers before text", "web 102 local 99", "99 102 local web", "web local 102 99"},
		{"text", "pve-10 pve-02 pve-01", "pve-01 pve-02 pve-10", "pve-10 pve-02 pve-01"},
		{"dates and IPs are text", "2026-12-29 10.0.0.1 2026-01-02", "10.0.0.1 2026-01-02 2026-12-29", "2026-12-29 2026-01-02 10.0.0.1"},
	} {
		for dir, want := range map[string]string{"": c.asc, ":asc": c.asc, ":desc": c.desc} {
			tab := Tabular{Columns: []string{"V"}}
			for _, f := range strings.Fields(c.in) {
				tab.Rows = append(tab.Rows, []string{strings.ReplaceAll(f, "_", "")})
			}
			sortRows(&tab, "v"+dir)
			var got []string
			for _, r := range tab.Rows {
				if r[0] == "" {
					r[0] = "_"
				}
				got = append(got, r[0])
			}
			if s := strings.Join(got, " "); s != want {
				t.Errorf("%s%s = %q, want %q", c.name, dir, s, want)
			}
		}
	}
}

func TestSortNodeCPU(t *testing.T) {
	tab := Tabular{Columns: []string{"cpu"}, Rows: [][]string{{"80% of 8"}, {"-"}, {"9% of 16"}, {"100% of 4"}}}
	sortRows(&tab, "cpu:desc")
	want := [][]string{{"100% of 4"}, {"80% of 8"}, {"9% of 16"}, {"-"}}
	if !slices.EqualFunc(tab.Rows, want, slices.Equal[[]string]) {
		t.Errorf("got %q, want %q", tab.Rows, want)
	}
}

func TestSortKeepsOrderOfTies(t *testing.T) {
	for _, spec := range []string{"n:asc", "n:desc"} {
		tab := Tabular{Columns: []string{"n", "id"}, Rows: [][]string{{"1", "a"}, {"1", "b"}, {"1", "c"}}}
		sortRows(&tab, spec)
		if got := []string{tab.Rows[0][1], tab.Rows[1][1], tab.Rows[2][1]}; !slices.Equal(got, []string{"a", "b", "c"}) {
			t.Errorf("%s reordered ties: %v", spec, got)
		}
	}
}

func TestSortLeavesJSONUnchanged(t *testing.T) {
	var plain, sorted bytes.Buffer
	if err := Render(&plain, sample(), Options{Format: JSON}); err != nil {
		t.Fatal(err)
	}
	if err := Render(&sorted, sample(), Options{Format: JSON, SortBy: "vmid"}); err != nil {
		t.Fatal(err)
	}
	if plain.String() != sorted.String() {
		t.Errorf("--sort changed json:\n%s", sorted.String())
	}
}
