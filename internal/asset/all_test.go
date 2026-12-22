package asset

import "testing"

func TestSetSource(t *testing.T) {
	if files == nil {
		t.Skip("source not injected")
	}
	if len(files) == 0 {
		t.Fatal("no embedded files")
	}
}
