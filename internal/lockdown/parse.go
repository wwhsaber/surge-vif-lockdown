package lockdown

import (
	"strings"
	"time"
)

var (
	v4VIFNets    = []string{"0.0.0.0/2", "64.0.0.0/2", "128.0.0.0/2", "192.0.0.0/2"}
	v4RejectNets = []string{"0.0.0.0/1", "128.0.0.0/1"}
	v6RejectNets = []string{"::/1", "8000::/1"}
)

type routeEntry struct {
	dest  string
	gw    string
	flags string
	netif string
}

// normalizeBSDCIDR expands macOS/BSD netstat abbreviated IPv4 CIDRs into canonical A.B.C.D/M form.
// BSD netname() prints Class A with 1 octet ("0/1", "64/2"), Class B with 2 octets ("128.0/1",
// "128.0/2"), and Class C with 3 octets ("192.0.0/2").
func normalizeBSDCIDR(dest string) string {
	ipPart, mask, hasMask := strings.Cut(dest, "/")
	if !hasMask || ipPart == "" || mask == "" {
		return dest
	}
	octets := strings.Split(ipPart, ".")
	if len(octets) < 1 || len(octets) > 4 {
		return dest
	}
	for _, o := range octets {
		if o == "" {
			return dest
		}
		for _, ch := range o {
			if ch < '0' || ch > '9' {
				return dest
			}
		}
	}
	for len(octets) < 4 {
		octets = append(octets, "0")
	}
	return strings.Join(octets, ".") + "/" + mask
}

// ParseSnapshot builds a Snapshot from raw outputs of:
//   - netstat -rn -f inet
//   - netstat -rn -f inet6
//   - route -n get 1.1.1.1
func ParseSnapshot(v4Table, v6Table, probeOut string, helperInstalled bool) Snapshot {
	snap := Snapshot{
		CheckedAt:       time.Now(),
		HelperInstalled: helperInstalled,
	}

	v4Entries := parseNetstat(v4Table)
	v6Entries := parseNetstat(v6Table)

	vifMatched := make(map[string]bool, 4)
	rejectV4Matched := make(map[string]bool, 2)
	seenExempt := make(map[string]bool)

	var surgeFakeIPUtun string

	for _, e := range v4Entries {
		isReject := strings.ContainsAny(e.flags, "RB")
		isUtun := strings.HasPrefix(e.netif, "utun")
		isPhysical := strings.HasPrefix(e.netif, "en")
		normDest := normalizeBSDCIDR(e.dest)

		if e.dest == "default" {
			if isUtun && !isReject {
				snap.VIFDefaultActive = true
				if snap.VIFInterface == "" {
					snap.VIFInterface = e.netif
				}
			}
			if isPhysical && !isReject && snap.PhysicalInterface == "" {
				snap.PhysicalInterface = e.netif
				snap.PhysicalGateway = e.gw
				snap.PhysicalScoped = strings.Contains(e.flags, "I")
			}
		}

		// Surge VIF always owns 198.18.0.1 host route on its utun interface.
		if e.dest == "198.18.0.1" && isUtun && !isReject {
			surgeFakeIPUtun = e.netif
		}

		// Match /2 routes bound to utun* regardless of BSD classful CIDR abbreviation.
		if isUtun && !isReject {
			for _, net := range v4VIFNets {
				if normDest == net {
					vifMatched[net] = true
					if snap.VIFInterface == "" {
						snap.VIFInterface = e.netif
					}
				}
			}
		}

		// Match /1 Reject or Blackhole routes ("0/1" -> "0.0.0.0/1", "128.0/1" -> "128.0.0.0/1").
		if isReject {
			for _, net := range v4RejectNets {
				if normDest == net {
					rejectV4Matched[net] = true
				}
			}
		}

		// Detect exempt LAN, Tailscale, and Container/VM routes.
		if !isReject {
			if kind, ok := classifyExemptRoute(e); ok {
				key := e.dest + "@" + e.netif
				if !seenExempt[key] {
					seenExempt[key] = true
					snap.ExemptRoutes = append(snap.ExemptRoutes, LocalRoute{
						Destination: e.dest,
						Interface:   e.netif,
						Kind:        kind,
					})
				}
			}
		}
	}

	if snap.VIFInterface == "" && surgeFakeIPUtun != "" {
		snap.VIFInterface = surgeFakeIPUtun
	}

	rejectV6Matched := make(map[string]bool, 2)
	for _, e := range v6Entries {
		if strings.ContainsAny(e.flags, "RB") {
			for _, net := range v6RejectNets {
				if e.dest == net {
					rejectV6Matched[net] = true
				}
			}
		}
	}

	snap.VIFRouteCount = len(vifMatched)
	snap.RejectV4Count = len(rejectV4Matched)
	snap.RejectV6Count = len(rejectV6Matched)
	snap.Probe = ParseRouteGet("1.1.1.1", probeOut)

	switch {
	case snap.RejectV4Count == 2 && snap.VIFRouteCount == 4:
		snap.State = StateProtected
	case snap.RejectV4Count == 2 && snap.VIFDefaultActive && snap.VIFInterface != "":
		// Surge came back on a fresh utun, just needs /2 routes rebound to it.
		snap.State = StateRecoverable
	case snap.RejectV4Count == 2:
		snap.State = StateBlocked
	case snap.RejectV4Count > 0 || snap.RejectV6Count > 0:
		snap.State = StatePartial
	default:
		snap.State = StateUnlocked
	}

	return snap
}

func parseNetstat(out string) []routeEntry {
	var entries []routeEntry
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		if fields[0] == "Destination" || fields[0] == "Routing" || strings.HasPrefix(fields[0], "Internet") {
			continue
		}
		entries = append(entries, routeEntry{
			dest:  fields[0],
			gw:    fields[1],
			flags: fields[2],
			netif: fields[3],
		})
	}
	return entries
}

func classifyExemptRoute(e routeEntry) (string, bool) {
	if strings.HasPrefix(e.dest, "100.64") && strings.HasPrefix(e.netif, "utun") {
		return "Tailscale", true
	}
	if !strings.Contains(e.flags, "C") || strings.Contains(e.flags, "H") {
		return "", false
	}
	if e.dest == "default" || strings.HasPrefix(e.dest, "127") ||
		strings.HasPrefix(e.dest, "169.254") || strings.HasPrefix(e.dest, "224.") ||
		strings.HasPrefix(e.dest, "255.") || strings.HasSuffix(e.dest, "/32") {
		return "", false
	}
	if strings.HasPrefix(e.netif, "en") {
		return "LAN", true
	}
	if strings.HasPrefix(e.netif, "bridge") || strings.HasPrefix(e.netif, "feth") {
		return "VM/容器", true
	}
	return "", false
}

// ParseRouteGet parses output from `route -n get <target>`.
func ParseRouteGet(target, out string) ProbeResult {
	res := ProbeResult{Target: target}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "destination":
			res.Destination = v
		case "mask":
			res.Mask = v
		case "gateway":
			res.Gateway = v
		case "interface":
			res.Interface = v
		case "flags":
			res.Flags = v
			if strings.Contains(v, "REJECT") || strings.Contains(v, "BLACKHOLE") {
				res.Rejected = true
			}
		}
	}
	return res
}
