package lockdown

import "testing"

func TestIsRelevantRouteEvent(t *testing.T) {
	wantTrue := []string{
		"RTM_ADD: Add Route: len 120, pid: 123",
		"RTM_DELETE: Delete Route: len 120, pid: 123",
		"RTM_CHANGE: Change Metrics or flags: len 120",
		"RTM_IFINFO: iface status change: len 112",
		"RTM_NEWADDR: address being added to iface: len 96",
		"RTM_DELADDR: address being removed from iface: len 96",
	}
	for _, line := range wantTrue {
		if !isRelevantRouteEvent(line) {
			t.Errorf("isRelevantRouteEvent(%q) = false, want true", line)
		}
	}

	wantFalse := []string{
		"",
		"got message of size 120 on Tue Dec 8 18:11:47 2026",
		"RTM_GET: Report Metrics: len 164",
		"RTM_MISS: Lookup failed on this address: len 120",
		"sockaddrs: <DST,GATEWAY>",
	}
	for _, line := range wantFalse {
		if isRelevantRouteEvent(line) {
			t.Errorf("isRelevantRouteEvent(%q) = true, want false", line)
		}
	}
}
