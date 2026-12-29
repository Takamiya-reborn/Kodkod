package uu

import "testing"

func TestIsUUProcessName(t *testing.T) {
	positive := []string{
		"uu.exe", "UU.exe", "UU.EXE",
		"uu_service.exe", "uu_ball.exe", "uu_neths_helper.exe", "UU_CLOUDSYN.EXE",
	}
	for _, name := range positive {
		if !isUUProcessName(name) {
			t.Errorf("isUUProcessName(%q) = false, want true", name)
		}
	}
	negative := []string{
		"", "uu", "uuboost.exe", "guu.exe", "steam.exe", "explorer.exe",
	}
	for _, name := range negative {
		if isUUProcessName(name) {
			t.Errorf("isUUProcessName(%q) = true, want false", name)
		}
	}
}

func TestIsResidentService(t *testing.T) {
	positive := []string{"uu_service.exe", "UU_SERVICE.EXE"}
	for _, name := range positive {
		if !isResidentService(name) {
			t.Errorf("isResidentService(%q) = false, want true", name)
		}
	}
	negative := []string{"uu.exe", "uu_ball.exe", "uu_service.dll", "service.exe", ""}
	for _, name := range negative {
		if isResidentService(name) {
			t.Errorf("isResidentService(%q) = true, want false", name)
		}
	}
}

func TestMarkedIn(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    bool
	}{
		{"active", "151.101.192.204 ocsp.buypass.com #uu_acc\n", true},
		{"disabled", "# 151.101.192.204 ocsp.buypass.com #uu_acc\n", true},
		{"kodkod block only", "# >>> Kodkod accelerator (auto) >>>\n127.0.0.1 store.steampowered.com\n# <<< Kodkod accelerator (auto) <<<\n", false},
		{"empty", "", false},
		{"other comment", "# some tool entry\n", false},
	}
	for _, tc := range cases {
		if got := markedIn(tc.content); got != tc.want {
			t.Errorf("markedIn(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
