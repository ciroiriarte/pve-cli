package output

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// sortRows orders rows by the column named in spec (NAME[:asc|desc]).
//
// Cells are already formatted, so numbers, sizes, percentages and durations are
// parsed back into quantities. Those sort before text (after it with :desc),
// and empty cells ("" or
// "-") come last in either direction. Ties keep their original order.
func sortRows(t *Tabular, spec string) {
	name, desc := spec, false
	if strings.HasSuffix(strings.ToLower(spec), ":desc") {
		name = spec[:len(spec)-5]
		desc = true
	} else if strings.HasSuffix(strings.ToLower(spec), ":asc") {
		name = spec[:len(spec)-4]
	}
	col := slices.IndexFunc(t.Columns, func(c string) bool { return strings.EqualFold(c, name) })
	if col < 0 {
		return
	}
	slices.SortStableFunc(t.Rows, func(a, b []string) int {
		x, y := newSortKey(a[col]), newSortKey(b[col])
		switch {
		case x.empty && y.empty:
			return 0
		case x.empty:
			return 1
		case y.empty:
			return -1
		}
		c := x.compare(y)
		if desc {
			return -c
		}
		return c
	})
}

type sortKey struct {
	empty, numeric bool
	num            float64
	text           string
}

func newSortKey(cell string) sortKey {
	k := sortKey{empty: cell == "" || cell == "-", text: cell}
	k.num, k.numeric = quantity(cell)
	return k
}

func (k sortKey) compare(o sortKey) int {
	switch {
	case k.numeric && o.numeric:
		return cmp.Compare(k.num, o.num)
	case k.numeric:
		return -1
	case o.numeric:
		return 1
	default:
		return strings.Compare(k.text, o.text)
	}
}

var (
	// A plain number, a percentage (also "9% of 8", as in node CPU), or a size:
	// 42, 9.0%, 512B, 1.5GiB, 32G.
	numberRE = regexp.MustCompile(`^(-?\d+(?:\.\d+)?)(%(?: of \d+)?|B|([KMGTPE])(?:iB)?)?$`)
	// A compact duration, as in uptimes and snapshot ages: 3d4h, 2h5m, 45s.
	durationRE = regexp.MustCompile(`^(?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$`)
)

// quantity parses a formatted cell. Anything it doesn't fully recognize, such
// as a date, a version with two dots or an IP address, is text.
func quantity(s string) (float64, bool) {
	if m := numberRE.FindStringSubmatch(s); m != nil {
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return 0, false
		}
		if m[3] != "" {
			for range strings.Index("KMGTPE", m[3]) + 1 {
				n *= 1024
			}
		}
		return n, true
	}
	m := durationRE.FindStringSubmatch(s)
	if s == "" || m == nil {
		return 0, false
	}
	secs := 0.0
	for i, unit := range []float64{86400, 3600, 60, 1} {
		if m[i+1] == "" {
			continue
		}
		n, err := strconv.ParseFloat(m[i+1], 64)
		if err != nil {
			return 0, false
		}
		secs += n * unit
	}
	return secs, true
}
