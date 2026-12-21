package daemon

import "testing"

func TestOlderDaemon(t *testing.T) {
	for _, tc := range []struct {
		daemon, terminal Build
		want             bool
	}{
		{Build{"v1.9.9", 0}, Build{"1.10.0", 0}, true},
		{Build{"1.10.0-rc.1", 0}, Build{"v1.10.0", 0}, true},
		{Build{"1.10.0", 1}, Build{"1.10.0-rc.2", 2}, false},
		{Build{"v1.0.0+one", 1}, Build{"1.0.0+two", 2}, false},
		{Build{"v2.1.0", 1}, Build{"v1.10.1", 2}, false},
		{Build{"dev-fffffff", 10}, Build{"dev-1111111", 20}, true},
		{Build{"dev-1111111", 20}, Build{"dev-fffffff", 10}, false},
		{Build{"dev-aaaaaaa", 10}, Build{"dev-bbbbbbb", 10}, false},
		{Build{"dev-aaaaaaa", 0}, Build{"dev-bbbbbbb", 20}, false},
		{Build{"dev-aaaaaaa", 10}, Build{"dev-aaaaaaa", 20}, false},
		{Build{"dev-aaaaaaa", 10}, Build{"v1.2.3", 20}, false},
		{Build{"unknown", 1}, Build{"v1.0.0", 2}, false},
		{Build{}, Build{"dev-abcdef0", 20}, true},
		{Build{}, Build{}, false},
	} {
		if got := tc.daemon.OlderThan(tc.terminal); got != tc.want {
			t.Errorf("%+v older than %+v = %v, want %v", tc.daemon, tc.terminal, got, tc.want)
		}
	}
}
