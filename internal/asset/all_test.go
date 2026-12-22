package asset

import (
	"path/filepath"
	"testing"
)

func TestExtractAll(t *testing.T) {
	if dnscryptSource == nil {
		t.Skip("source not injected")
	}
	dir, err := ExtractAll(t.TempDir())
	if err != nil {
		t.Fatalf("all failed: %v", err)
	}
	if filepath.Base(dir) != "" {
		t.Logf("extracted to %s", dir)
	}
}
