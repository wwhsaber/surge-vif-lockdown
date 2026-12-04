package lockdown

import "time"

// State represents the overall VIF Lockdown protection state.
type State string

const (
	// StateUnlocked means Reject Routes are not installed.
	StateUnlocked State = "unlocked"
	// StateProtected means Reject Routes are installed AND /2 routes are bound to active Surge VIF.
	StateProtected State = "protected"
	// StateBlocked means Reject Routes are installed while Surge VIF is absent (traffic blocked).
	StateBlocked State = "blocked"
	// StateRecoverable means Reject Routes are active AND Surge VIF has returned (default -> utun*),
	// waiting for /2 routes to be rebound to the new utun interface.
	StateRecoverable State = "recoverable"
	// StatePartial means only part of the Reject Routes are present (inconsistent state).
	StatePartial State = "partial"
)

// ProbeResult captures the kernel's route lookup for a test public IP (1.1.1.1).
type ProbeResult struct {
	Target      string
	Destination string
	Mask        string
	Gateway     string
	Interface   string
	Flags       string
	Rejected    bool
}

// LocalRoute describes an exempt local/VPN subnet detected in the routing table.
type LocalRoute struct {
	Destination string
	Interface   string
	Kind        string // "LAN", "Tailscale", "VM/容器"
}

// Snapshot is an immutable point-in-time view of the macOS routing table & helper state.
type Snapshot struct {
	CheckedAt         time.Time
	State             State
	VIFRouteCount     int    // 0..4 (/2 routes pointing to utun*)
	VIFInterface      string // active Surge utun interface, e.g. "utun8"
	VIFDefaultActive  bool   // default route points to utun*
	RejectV4Count     int    // 0..2 (0.0.0.0/1, 128.0.0.0/1)
	RejectV6Count     int    // 0..2 (::/1, 8000::/1)
	PhysicalInterface string // e.g. "en0"
	PhysicalGateway   string // e.g. "192.168.1.1"
	PhysicalScoped    bool   // whether en0 default route has I (interface-scoped) flag
	Probe             ProbeResult
	ExemptRoutes      []LocalRoute
	HelperInstalled   bool
	Err               string
}

// ReadyToLock reports whether an active Surge VIF interface is detected (no Surge module required).
func (s Snapshot) ReadyToLock() bool {
	return s.VIFInterface != "" && (s.VIFDefaultActive || s.VIFRouteCount == 4)
}

// Locked reports whether any IPv4 or IPv6 Reject Route is currently active.
func (s Snapshot) Locked() bool {
	return s.RejectV4Count > 0 || s.RejectV6Count > 0
}

// Equal checks whether two snapshots represent the same observable state (ignoring CheckedAt).
func (s Snapshot) Equal(other Snapshot) bool {
	if s.State != other.State ||
		s.VIFRouteCount != other.VIFRouteCount ||
		s.VIFInterface != other.VIFInterface ||
		s.VIFDefaultActive != other.VIFDefaultActive ||
		s.RejectV4Count != other.RejectV4Count ||
		s.RejectV6Count != other.RejectV6Count ||
		s.PhysicalInterface != other.PhysicalInterface ||
		s.PhysicalGateway != other.PhysicalGateway ||
		s.PhysicalScoped != other.PhysicalScoped ||
		s.Probe != other.Probe ||
		s.HelperInstalled != other.HelperInstalled ||
		s.Err != other.Err ||
		len(s.ExemptRoutes) != len(other.ExemptRoutes) {
		return false
	}
	for i := range s.ExemptRoutes {
		if s.ExemptRoutes[i] != other.ExemptRoutes[i] {
			return false
		}
	}
	return true
}
