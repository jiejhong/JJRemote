package host

import (
	"github.com/jiejhong/JJRemote/internal/agenthub"
	"testing"
)

func TestDebugReadinessIsAdvisory(t *testing.T) {
	owner := Principal{Role: "owner"}
	obs := Principal{Role: "observer"}
	cases := []struct {
		name     string
		p        Principal
		n        agenthub.NativeEntry
		occupied bool
		want     string
	}{
		{"external needs handoff", owner, agenthub.NativeEntry{CatalogOnly: true, ObserverAvailable: true}, false, "local_handoff_required"},
		{"registered external remains external", owner, agenthub.NativeEntry{CatalogOnly: true, HandoffReady: true, HandoffManagedScope: "jjremote-opencode"}, false, "handoff_registered"},
		{"observer cannot claim debug", obs, agenthub.NativeEntry{DebugAvailable: true}, false, "observer_only"},
		{"observer external registered", obs, agenthub.NativeEntry{CatalogOnly: true, HandoffReady: true, HandoffManagedScope: "jjremote-opencode"}, false, "observer_only"},
		{"managed no proof", owner, agenthub.NativeEntry{HandoffRequired: true, DebugAvailable: false}, false, "local_handoff_required"},
		{"occupied", owner, agenthub.NativeEntry{Managed: true}, true, "debug_seat_busy"},
		{"ready", owner, agenthub.NativeEntry{Managed: true, DebugAvailable: true}, false, "ready"},
		{"unavailable", owner, agenthub.NativeEntry{}, false, "native_unavailable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := c.n
			if got := debugReadiness(c.p, c.n, c.occupied); got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
			if c.n != before {
				t.Fatal("status projection mutated native row")
			}
		})
	}
}
