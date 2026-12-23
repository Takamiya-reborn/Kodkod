package hosts

import (
	"strings"
	"testing"
)

// TestStripBlock: block entries are removed, third-party comment lines survive.
func TestStripBlock(t *testing.T) {
	content := `# >>> Kodkod accelerator (auto) >>>
127.0.0.1 a.example.com
#uu_acc127.0.0.1 b.example.com
# <<< Kodkod accelerator (auto) <<<`
	out := stripBlock(content)
	if strings.Contains(out, "a.example.com") {
		t.Fatal("plain entries inside block must be removed")
	}
	if !strings.Contains(out, "#uu_acc127.0.0.1 b.example.com") {
		t.Fatal("third-party comment lines must be preserved")
	}
}

// TestBlockDomainsIgnoresComments: comment lines are ignored when comparing.
func TestBlockDomainsIgnoresComments(t *testing.T) {
	block := `# >>> Kodkod accelerator (auto) >>>
127.0.0.1 a.example.com
#uu_acc127.0.0.1 b.example.com
# <<< Kodkod accelerator (auto) <<<`
	got := blockDomains(block)
	if len(got) != 1 || got[0] != "a.example.com" {
		t.Fatalf("blockDomains = %v, want [a.example.com]", got)
	}
}
