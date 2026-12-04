package lockdown

import (
	"strings"
	"testing"
)

const sampleSurgeDefaultV4 = `Routing tables

Internet:
Destination        Gateway            Flags               Netif Expire
default            link#29            UCSg                utun8
default            192.168.1.1        UGScIg                en0
10.0.0/16          link#19            UC                feth467
127                127.0.0.1          UCS                   lo0
169.254            link#14            UCS                   en0
192.168.1/24       link#14            UCS                   en0
192.168.64/24      link#31            UC              bridge100
198.18.0.1         198.18.0.1         UH                  utun8
224.0.0/4          link#29            UmCS                utun8
`

const sampleSurgeProtectedV4 = `Routing tables

Internet:
Destination        Gateway            Flags               Netif Expire
default            link#29            UCSg                utun8
default            192.168.1.1        UGScIg                en0
0/1                127.0.0.1          UGSR                  lo0
0/2                link#29            UCSg                utun8
64/2               link#29            UCSg                utun8
100.64/10          link#22            UCS                 utun5
128.0/1            127.0.0.1          UGSR                  lo0
128.0/2            link#29            UCSg                utun8
192.168.1/24       link#14            UCS                   en0
192.0.0/2          link#29            UCSg                utun8
`

const sampleBlockedV4 = `Routing tables

Internet:
Destination        Gateway            Flags               Netif Expire
default            192.168.1.1        UGScg                 en0
0/1                127.0.0.1          UGSR                  lo0
128.0/1            127.0.0.1          UGSR                  lo0
192.168.1/24       link#14            UCS                   en0
`

const sampleRecoverableV4 = `Routing tables

Internet:
Destination        Gateway            Flags               Netif Expire
default            link#30            UCSg                utun9
default            192.168.1.1        UGScIg                en0
0/1                127.0.0.1          UGSR                  lo0
128.0/1            127.0.0.1          UGSR                  lo0
192.168.1/24       link#14            UCS                   en0
198.18.0.1         198.18.0.1         UH                  utun9
`

const sampleV6WithReject = `Routing tables

Internet6:
Destination                             Gateway                                 Flags               Netif Expire
::/1                                    ::1                                     UGSR                  lo0
8000::/1                                ::1                                     UGSR                  lo0
::1                                     ::1                                     UHL                   lo0
`

const sampleProbeUtun = `   route to: 1.1.1.1
destination: 0.0.0.0
       mask: 192.0.0.0
  interface: utun8
      flags: <UP,DONE,CLONING,STATIC,GLOBAL>
`

const sampleProbeReject = `   route to: 1.1.1.1
destination: 0.0.0.0
       mask: 128.0.0.0
    gateway: 127.0.0.1
  interface: lo0
      flags: <UP,GATEWAY,REJECT,DONE,STATIC>
`

func TestParseSnapshotUnlockedReadyWithoutModule(t *testing.T) {
	snap := ParseSnapshot(sampleSurgeDefaultV4, "", sampleProbeUtun, false)
	if snap.State != StateUnlocked {
		t.Fatalf("state = %q, want %q", snap.State, StateUnlocked)
	}
	if !snap.VIFDefaultActive || snap.VIFInterface != "utun8" {
		t.Errorf("VIFDefaultActive=%v VIFInterface=%q, want true/utun8", snap.VIFDefaultActive, snap.VIFInterface)
	}
	if !snap.ReadyToLock() {
		t.Errorf("ReadyToLock should be true directly when Surge default utun8 is active")
	}
	if snap.PhysicalInterface != "en0" || snap.PhysicalGateway != "192.168.1.1" || !snap.PhysicalScoped {
		t.Errorf("physical = (%q, %q, scoped=%v)", snap.PhysicalInterface, snap.PhysicalGateway, snap.PhysicalScoped)
	}
	if len(snap.ExemptRoutes) < 3 {
		t.Errorf("expected >=3 exempt routes (LAN + VM/Container), got %+v", snap.ExemptRoutes)
	}
}

func TestParseSnapshotProtected(t *testing.T) {
	snap := ParseSnapshot(sampleSurgeProtectedV4, sampleV6WithReject, sampleProbeUtun, true)
	if snap.State != StateProtected {
		t.Fatalf("state = %q, want %q", snap.State, StateProtected)
	}
	if snap.VIFRouteCount != 4 || snap.RejectV4Count != 2 || snap.RejectV6Count != 2 {
		t.Errorf("counts = vif:%d v4:%d v6:%d, want 4/2/2", snap.VIFRouteCount, snap.RejectV4Count, snap.RejectV6Count)
	}
	if !snap.ReadyToLock() || !snap.Locked() || !snap.HelperInstalled {
		t.Errorf("unexpected flags: ready=%v locked=%v helper=%v", snap.ReadyToLock(), snap.Locked(), snap.HelperInstalled)
	}
	hasTailscale := false
	for _, r := range snap.ExemptRoutes {
		if r.Kind == "Tailscale" && r.Interface == "utun5" {
			hasTailscale = true
		}
	}
	if !hasTailscale {
		t.Errorf("expected Tailscale route in ExemptRoutes, got %+v", snap.ExemptRoutes)
	}
}

func TestParseSnapshotBlocked(t *testing.T) {
	snap := ParseSnapshot(sampleBlockedV4, "", sampleProbeReject, false)
	if snap.State != StateBlocked {
		t.Fatalf("state = %q, want %q", snap.State, StateBlocked)
	}
	if !snap.Probe.Rejected || snap.Probe.Interface != "lo0" {
		t.Errorf("probe = %+v, want Rejected on lo0", snap.Probe)
	}
}

func TestParseSnapshotRecoverable(t *testing.T) {
	snap := ParseSnapshot(sampleRecoverableV4, "", sampleProbeReject, false)
	if snap.State != StateRecoverable {
		t.Fatalf("state = %q, want %q", snap.State, StateRecoverable)
	}
	if snap.VIFInterface != "utun9" {
		t.Errorf("VIFInterface = %q, want utun9", snap.VIFInterface)
	}
}

func TestNormalizeBSDCIDR(t *testing.T) {
	cases := map[string]string{
		"0/1":         "0.0.0.0/1",
		"128.0/1":     "128.0.0.0/1",
		"128/1":       "128.0.0.0/1",
		"64/2":        "64.0.0.0/2",
		"128.0/2":     "128.0.0.0/2",
		"192.0.0/2":   "192.0.0.0/2",
		"192.0.0.0/2": "192.0.0.0/2",
		"default":     "default",
		"::/1":        "::/1",
	}
	for in, want := range cases {
		if got := normalizeBSDCIDR(in); got != want {
			t.Errorf("normalizeBSDCIDR(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderHelperPlist(t *testing.T) {
	plist := RenderHelperPlist("/Applications/Surge VIF Lockdown.app/Contents/MacOS/Surge VIF Lockdown", true)
	for _, want := range []string{
		HelperLabel,
		"/Applications/Surge VIF Lockdown.app/Contents/MacOS/Surge VIF Lockdown",
		"<string>watch</string>",
		"<string>--ipv6</string>",
		"<key>KeepAlive</key>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist missing %q", want)
		}
	}
}
