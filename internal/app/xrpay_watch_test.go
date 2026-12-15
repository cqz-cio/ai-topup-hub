package app

import (
	"fmt"
	"testing"
)

func TestXRPayWatchReports(t *testing.T) {
	const now = 1800000000
	for _, tc := range []struct {
		name, status, incident string
		age, skew, count       int
		ok                     bool
	}{
		{"fresh", "OK", "", 22, 0, 2, true},
		{"boundary", "OK", "", 209, -90, 2, true},
		{"expired", "OK", "", 210, 0, 3, false},
		{"future", "OK", "", -10, 0, 3, false},
		{"clock", "OK", "", 15, 91, 3, false},
		{"unresponsive", "HUNG", "", 15, 0, 1, false},
		{"recovering", "OK", "LOST", 30, 0, 2, false},
		{"single", "OK", "", 22, 0, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := fmt.Sprintf(`{"last":%d,"last_sent":%d,"status":"%s","incident":"%s","consecutive":%d}`, now-tc.age, now-tc.age+tc.skew, tc.status, tc.incident, tc.count)
			if xrpayReportHealthy([]byte(data), now) != tc.ok {
				t.Fatal(tc.name)
			}
		})
	}
	if xrpayReportHealthy([]byte("bad json"), now) || xrpayReportHealthy(nil, now) {
		t.Fatal("corrupted state accepted")
	}
}
