package auth

import "testing"

func TestNavidromeAtLeast(t *testing.T) {
	for version, want := range map[string]bool{
		"0.65.0 (b2debbb3)": true, "0.64.0 (x)": true, "v0.64.1": true, "1.0.0": true,
		"0.64.0-rc1 (x)": true, "0.63.2 (x)": false, "0.9.0": false, "dev": false, "": false,
	} {
		if got := navidromeAtLeast(version, MinGuestNavidrome); got != want {
			t.Errorf("navidromeAtLeast(%q) = %v, want %v", version, got, want)
		}
	}
}
