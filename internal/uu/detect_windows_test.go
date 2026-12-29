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

// hosts标记检测已删除: UU退出后停用条目与残留活动条目永久留在hosts, 按标记判定永远误报,
// 在场判定只认进程(见detect_windows.go文件头注释)
