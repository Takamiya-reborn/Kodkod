package accel

import "testing"

func TestSetMatch(t *testing.T) {
	ds := NewSet([]string{"github.com", ".githubusercontent.com", "steampowered.com", ".steampowered.com"})
	cases := []struct {
		host string
		want bool
	}{
		{"github.com", true},
		{"github.com:443", true},
		{"raw.githubusercontent.com", true},
		{"a.b.githubusercontent.com", true},
		{"fakegithubusercontent.com", false},
		{"store.steampowered.com", true},
		{"steampowered.com", true},
		{"example.com", false},
		{"", false},
	}
	for _, c := range cases {
		if got := ds.Match(c.host); got != c.want {
			t.Errorf("Match(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}
