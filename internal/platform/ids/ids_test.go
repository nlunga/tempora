package ids

import (
	"math"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestNewIsValidAndUnique(t *testing.T) {
	seen := make(map[string]bool, 10000)
	for i := 0; i < 10000; i++ {
		id := New()
		if !Valid(id) {
			t.Fatalf("invalid id %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = true
	}
}

func TestValidRejects(t *testing.T) {
	for _, s := range []string{"", "short", strings.Repeat("a", 25), strings.Repeat("a", 27),
		strings.Repeat("A", 26), strings.Repeat("u", 26), "../../../../../etc/passwd!!", strings.Repeat("1", 25) + "'"} {
		if Valid(s) {
			t.Errorf("Valid(%q) = true", s)
		}
	}
}

func TestTimeOrderedSorts(t *testing.T) {
	base := time.UnixMilli(1_800_000_000_000)
	var got []string
	for i := 0; i < 200; i++ {
		got = append(got, NewTimeOrdered(base.Add(time.Duration(i)*time.Millisecond)))
	}
	if !sort.StringsAreSorted(got) {
		t.Fatal("time-ordered ids do not sort chronologically")
	}
	// Same millisecond: still unique thanks to the 80 random bits.
	a, b := NewTimeOrdered(base), NewTimeOrdered(base)
	if a == b || a[:9] != b[:9] {
		t.Fatalf("unexpected same-ms ids %q %q", a, b)
	}
}

func TestLocalPartAlphabetAndDistribution(t *testing.T) {
	const n, samples = 12, 4000
	counts := map[rune]int{}
	seen := map[string]bool{}
	for i := 0; i < samples; i++ {
		lp := LocalPart(n)
		if len(lp) != n {
			t.Fatalf("length %d", len(lp))
		}
		if seen[lp] {
			t.Fatalf("duplicate local part %q", lp)
		}
		seen[lp] = true
		for _, r := range lp {
			if !strings.ContainsRune(localAlphabet, r) {
				t.Fatalf("unexpected rune %q in %q", r, lp)
			}
			counts[r]++
		}
	}
	// Chi-squared goodness of fit against a uniform distribution over 32
	// symbols. With 31 degrees of freedom the 99.99th percentile is ~66;
	// a biased generator (e.g. modulo bias) would exceed it.
	total := float64(n * samples)
	exp := total / 32
	var chi float64
	for _, r := range localAlphabet {
		d := float64(counts[r]) - exp
		chi += d * d / exp
	}
	if chi > 66 || math.IsNaN(chi) {
		t.Fatalf("local part distribution looks non-uniform: chi2=%.1f", chi)
	}
}

func TestToken(t *testing.T) {
	a, b := Token(), Token()
	if a == b {
		t.Fatal("tokens repeat")
	}
	if !ValidToken(a) || len(a) != TokenLength {
		t.Fatalf("invalid token %q", a)
	}
	for _, s := range []string{"", a[:42], a + "x", strings.Repeat("!", 43), strings.Repeat("=", 43)} {
		if ValidToken(s) {
			t.Errorf("ValidToken(%q) = true", s)
		}
	}
}
