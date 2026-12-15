package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteCreatesReplacesAndLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a", "b", "e.json") // directories are created
	if err := Write(p, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Write(p, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "two" {
		t.Fatalf("got %q", b)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestWriteDoesNotReplaceAReadOnlyFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write a read-only file")
	}
	p := filepath.Join(t.TempDir(), "kept.json")
	os.WriteFile(p, []byte("kept"), 0o444)
	if err := Write(p, []byte("new"), 0o644); err == nil {
		t.Fatal("a read-only file was replaced")
	}
	if b, _ := os.ReadFile(p); string(b) != "kept" {
		t.Fatalf("got %q", b)
	}
}
