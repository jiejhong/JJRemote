package host

import "github.com/jiejhong/JJRemote/internal/agenthub"

// debugReadiness explains an already authorized catalog row. It is an advisory
// projection only; it never grants a lease, attaches a native client, or changes
// any connection authorization. A fresh connection must still pass all gates.
func debugReadiness(p Principal, n agenthub.NativeEntry, occupied bool) string {
	if !p.Debug() {
		return "observer_only"
	}
	if n.CatalogOnly {
		if n.HandoffReady && n.HandoffManagedScope != "" {
			return "handoff_registered"
		}
		return "local_handoff_required"
	}
	if n.HandoffRequired && !n.HandoffReady {
		return "local_handoff_required"
	}
	if occupied {
		return "debug_seat_busy"
	}
	if n.DebugAvailable {
		return "ready"
	}
	return "native_unavailable"
}
