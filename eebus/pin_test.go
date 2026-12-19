package main

import (
	"os"
	"path/filepath"
	"testing"
)

const testSKI = "0123456789abcdef0123456789abcdef01234567"

func TestPinnedSKIRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if got := loadPinnedSKI(dir); got != "" {
		t.Fatalf("empty dir gave %q", got)
	}
	if err := savePinnedSKI(dir, "01 23 45 67 89 AB CD EF 01 23 45 67 89 ab cd ef 01 23 45 67"); err != nil {
		t.Fatal(err)
	}
	if got := loadPinnedSKI(dir); got != testSKI {
		t.Fatalf("got %q", got)
	}
	info, err := os.Stat(filepath.Join(dir, pinnedSKIFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("pin file readable by others: %v", info.Mode())
	}
}

func TestPinnedSKIRejectsGarbage(t *testing.T) {
	dir := t.TempDir()
	if err := savePinnedSKI(dir, "not-a-ski"); err == nil {
		t.Fatal("saved an invalid SKI")
	}
	_ = os.WriteFile(filepath.Join(dir, pinnedSKIFile), []byte("zz"), 0o600)
	if got := loadPinnedSKI(dir); got != "" {
		t.Fatalf("loaded invalid SKI %q", got)
	}
}

func TestParseFinite(t *testing.T) {
	for _, bad := range []string{"NaN", "nan", "Inf", "-Inf", "+Inf", "1e999", "", "abc"} {
		if _, err := parseFinite(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for in, want := range map[string]float64{"1500": 1500, " 0 ": 0, "-5": -5, "2.5": 2.5} {
		got, err := parseFinite(in)
		if err != nil || got != want {
			t.Errorf("%q: got %v, %v", in, got, err)
		}
	}
}
