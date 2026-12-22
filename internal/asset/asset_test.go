package asset

import (
	"os"
	"testing"
)

func TestExtractSub(t *testing.T) {
	if dnscryptSource == nil {
		t.Skip("source not injected")
	}
	target := t.TempDir()
	err := ExtractSub(dnscryptSource, "dnscrypt-proxy", target)
	if err != nil {
		t.Fatalf("extract failed: %v ", err)
	}
	entries, listErr := os.ReadDir(target)
	if listErr != nil {
		t.Fatalf("read failed: %v", listErr)
	}
	if len(entries) == 0 {
		t.Fatal("nothing extracted")
	}
	for _, e := range entries {
		t.Logf("extracted: %s", e.Name())
	}
}
