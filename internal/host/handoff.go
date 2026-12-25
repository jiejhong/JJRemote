package host

import (
	"context"
	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/agenthub"
	"github.com/jiejhong/JJRemote/internal/handoff"
	"path/filepath"
	"runtime"
	"strings"
)

func (s *Service) SetHandoffRoot(root string) { s.handoffRoot = root }
func (s *Service) allowedHandoff(ctx context.Context, p Principal, engine, id string) (agent.Binding, handoff.Receipt, bool) {
	scope := Scope{engine, "jjremote-" + engine, id}
	if s.handoffRoot == "" || s.hub == nil || !p.Allows(scope) {
		return agent.Binding{}, handoff.Receipt{}, false
	}
	hasEngine := false
	for _, v := range s.hub.Engines() {
		if v == engine {
			hasEngine = true
		}
	}
	if !hasEngine {
		return agent.Binding{}, handoff.Receipt{}, false
	}
	b, e := s.store.FindNativeBinding(ctx, engine, scope.ProfileScopeID, id)
	if e != nil {
		return agent.Binding{}, handoff.Receipt{}, false
	}
	receipt, ok := handoff.CheckReleased(s.handoffRoot, b)
	return b, receipt, ok
}
func (s *Service) markManagedHandoff(ctx context.Context, p Principal, n *agenthub.NativeEntry) {
	if handoff.NeedsProof(s.handoffRoot, n.Engine, n.ThreadID) {
		n.HandoffRequired = true
		b, _, ok := s.allowedHandoff(ctx, p, n.Engine, n.ThreadID)
		n.HandoffReady = ok && b.NativeBinding == n.NativeBinding
		if !n.HandoffReady {
			n.DebugAvailable = false
		}
	}
}
func (s *Service) markExternalHandoff(ctx context.Context, p Principal, n *agenthub.NativeEntry) {
	path, ok := s.discovery.ProfilePath(n.Engine, n.ProfileRef)
	if !ok {
		return
	}
	b, r, ok := s.allowedHandoff(ctx, p, n.Engine, n.ThreadID)
	if !ok {
		return
	}
	equal := func(a, b string) bool {
		if runtime.GOOS == "windows" {
			return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
		}
		return filepath.Clean(a) == filepath.Clean(b)
	}
	if equal(path, r.ProfilePath) && b.ThreadID == n.ThreadID && (n.Cwd == "" || equal(n.Cwd, b.Cwd)) {
		n.HandoffRequired = true
		n.HandoffReady = true
		n.HandoffManagedScope = b.ProfileRef
	}
}
func (s *Service) allowManagedWrite(ctx context.Context, p Principal, scope Scope) bool {
	if !handoff.NeedsProof(s.handoffRoot, scope.Engine, scope.NativeSessionID) {
		return true
	}
	_, _, ok := s.allowedHandoff(ctx, p, scope.Engine, scope.NativeSessionID)
	return ok
}
