package report

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaultEvidencePathNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 14, 19, 59, 5, 0, time.UTC)
	a := &Run{Flow: "login", RunID: "12345678", StartedAt: at}
	b := &Run{Flow: "login", RunID: "87654321", StartedAt: at} // same flow, same second

	pa := DefaultEvidencePath(dir, a)
	if want := filepath.Join(dir, "login-20261214T195905Z-12345678.json"); pa != want {
		t.Fatalf("got %s, want %s", pa, want)
	}
	os.WriteFile(pa, []byte("{}"), 0o644)
	if pb := DefaultEvidencePath(dir, b); pb == pa {
		t.Fatalf("a run with another id must not reuse %s", pa)
	}
	// a pinned run id repeated within the same second still gets its own file
	if again := DefaultEvidencePath(dir, a); again != filepath.Join(dir, "login-20261214T195905Z-12345678-2.json") {
		t.Fatalf("got %s", again)
	}
}
