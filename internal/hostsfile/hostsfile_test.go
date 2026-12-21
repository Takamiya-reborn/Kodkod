package hostsfile

import (
	"strings"
	"testing"
)

func TestApplyHostsBlock(t *testing.T) {
	entries := map[string]string{"github.com": "140.82.112.3", "api.github.com": "140.82.112.6"}

	out := applyHostsBlock("", entries)
	if !strings.Contains(out, "140.82.112.3 github.com") || !strings.Contains(out, hostsBegin) {
		t.Fatalf("append failed:\n%s", out)
	}

	out2 := applyHostsBlock(out, map[string]string{"github.com": "140.82.113.4"})
	if strings.Contains(out2, "140.82.112.3") {
		t.Errorf("old entry not replaced:\n%s", out2)
	}
	if strings.Count(out2, hostsBegin) != 1 {
		t.Errorf("duplicated block:\n%s", out2)
	}

	in := "# my hosts\n127.0.0.1 localhost\n" + out2
	clean := applyHostsBlock(in, nil)
	if strings.Contains(clean, "kodkod") || strings.Contains(clean, "github.com") {
		t.Errorf("block not removed:\n%s", clean)
	}
	if !strings.Contains(clean, "127.0.0.1 localhost") {
		t.Errorf("user content lost:\n%s", clean)
	}
}

func TestApplyHostsBlockUnterminated(t *testing.T) {
	// hostsEnd 丢失（手动改坏）：kodkod 块内容按普通行保留，不吞掉
	in := "# user\n" + hostsBegin + "\n140.82.112.3 github.com\n"
	out := applyHostsBlock(in, nil)
	if !strings.Contains(out, "github.com") {
		t.Errorf("unterminated block content lost:\n%s", out)
	}
	// 两个旧块只应替换出一个新块
	two := out + "\n" + hostsBegin + "\n1.2.3.4 a.com\n" + hostsEnd + "\n"
	fixed := applyHostsBlock(two, map[string]string{"b.com": "5.6.7.8"})
	if n := strings.Count(fixed, hostsBegin); n != 1 {
		t.Errorf("want 1 block, got %d:\n%s", n, fixed)
	}
	if !strings.Contains(fixed, "5.6.7.8 b.com") || !strings.Contains(fixed, "140.82.112.3 github.com") {
		t.Errorf("content lost:\n%s", fixed)
	}
}
