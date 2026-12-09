package app

import "testing"

// Browser connections follow the same "confirm before connecting" setting
// as the desktop and mobile apps.
func TestWebConnectionsFollowTheConfirmSetting(t *testing.T) {
	for _, tc := range []struct {
		autoAccept, web, want bool
	}{
		{autoAccept: false, web: false, want: true},
		{autoAccept: true, web: false, want: false},
		{autoAccept: false, web: true, want: true},
		{autoAccept: true, web: true, want: false},
	} {
		if got := needsConfirmation(tc.autoAccept, tc.web); got != tc.want {
			t.Errorf("needsConfirmation(autoAccept=%v, web=%v) = %v, want %v", tc.autoAccept, tc.web, got, tc.want)
		}
	}
}
