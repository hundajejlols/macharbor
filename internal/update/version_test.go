package update

import "testing"

func TestNewer(t *testing.T) {
	tests := []struct {
		current, latest string
		want            bool
	}{
		{"v0.1.3", "v0.1.4", true},
		{"v0.1.3", "v0.2.0", true},
		{"v0.9.9", "v1.0.0", true},
		{"v0.1.10", "v0.1.9", false},
		{"v0.1.4", "v0.1.4", false},
		{"v0.2.0", "v0.1.9", false},
		{"v0.2.0-rc.1", "v0.2.0", true},
		{"v0.2.0-rc.1", "v0.1.9", false},
		{"v0.1.3", "v0.1.4-rc.1", false},
		{"dev", "v0.1.4", false},
		{"v0.1.3-4-g1fa1505", "v0.1.4", false},
		{"v0.1.3-4-g1fa1505-dirty", "v0.1.4", false},
		{"v0.1.3-dirty", "v0.1.3", false},
		{"v0.1.3-dirty", "v0.1.4", false},
		{"v0.1.3", "0.1.4", false},
		{"v0.1.3", "v0.1", false},
		{"", "v0.1.4", false},
		{"v0.1.3", "v01.2.3", false},
	}
	for _, tt := range tests {
		if got := Newer(tt.current, tt.latest); got != tt.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", tt.current, tt.latest, got, tt.want)
		}
	}
}
