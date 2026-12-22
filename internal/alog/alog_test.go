package alog

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	logger := New(dir)
	logger.Log("info", "hello test")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir failed: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("no log file created")
	}
	t.Logf("created: %s", entries[0].Name())
}
