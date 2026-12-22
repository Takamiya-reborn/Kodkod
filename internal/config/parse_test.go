package config

import (
	"testing"
)

func TestEmbeddedParse(t *testing.T) {
	sub := AppFS()
	if sub == nil {
		t.Fatal("nil")
	}
	options, err := Load(sub, "")
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if len(options.DomainConfigs) == 0 {
		t.Fatal("no domains loaded")
	}
	t.Logf("loaded %d domains", len(options.DomainConfigs))
}
