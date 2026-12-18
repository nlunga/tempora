//go:build unix

package diskusage

import "testing"

func TestOf(t *testing.T) {
	u, err := Of(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if u.TotalBytes == 0 || u.FreeBytes > u.TotalBytes || u.FreePercent() <= 0 || u.FreePercent() > 100 {
		t.Fatalf("usage = %+v (%.1f%%)", u, u.FreePercent())
	}
	if _, err := Of("/does/not/exist"); err == nil {
		t.Fatal("missing path accepted")
	}
}
