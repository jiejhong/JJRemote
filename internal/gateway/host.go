package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/host"
	"github.com/jiejhong/JJRemote/internal/session"
	"net/http"
	"strconv"
	"strings"
)

type principalKey struct{}

func principal(r *http.Request) host.Principal {
	p, _ := r.Context().Value(principalKey{}).(host.Principal)
	return p
}
func (g *Gateway) anyAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if g.hosts == nil {
			writeError(w, 503, "native_agent_unavailable")
			return
		}
		values := r.Header.Values("Authorization")
		if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") {
			writeError(w, 401, "unauthorized")
			return
		}
		p, ok := g.hosts.Authenticate(strings.TrimPrefix(values[0], "Bearer "))
		if !ok {
			writeError(w, 401, "unauthorized")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}
}
func (g *Gateway) ownerPrincipal(r *http.Request) host.Principal {
	if g.hosts == nil {
		return host.Principal{}
	}
	p, _ := g.hosts.Authenticate(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	return p
}
func hostError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, host.ErrForbidden):
		writeError(w, 403, "native_permission_denied")
	case errors.Is(e, host.ErrLease):
		writeError(w, 409, "native_debug_lease")
	default:
		agentError(w, e)
	}
}
func (g *Gateway) hostInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, g.hosts.Info(principal(r)))
}
func (g *Gateway) hostAgents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, g.hosts.Engines(principal(r)))
}
func (g *Gateway) nativeCatalog(w http.ResponseWriter, r *http.Request) {
	p, e := g.hosts.Catalog(r.Context(), principal(r), r.PathValue("engine"), r.URL.Query().Get("scope"), r.URL.Query().Get("cursor"))
	if e != nil {
		hostError(w, e)
		return
	}
	writeJSON(w, 200, p)
}
func scopedSnapshot(s session.Snapshot, b agent.Binding) session.Snapshot {
	s.Session.Title = "Native session"
	s.Session.Columns = 1
	panels := []session.Panel{}
	agents := []agent.Binding{}
	for _, x := range s.Panels {
		if x.ID == b.PanelID {
			x.Position = 0
			panels = append(panels, x)
		}
	}
	for _, x := range s.Agents {
		if x.ID == b.ID {
			agents = append(agents, x)
		}
	}
	s.Panels = panels
	s.Agents = agents
	s.Devices = []session.DeviceState{}
	return s
}
func filterEvents(p session.EventPage, panel string) session.EventPage {
	for i, x := range p.Events {
		if x.InstanceID != panel || !strings.HasPrefix(x.Type, "agent.") {
			p.Events[i] = session.Event{ID: x.ID, Seq: x.Seq, SessionID: x.SessionID, Type: "session.redacted", TS: x.TS, Payload: json.RawMessage(`{"projectionVersion":1}`)}
		}
	}
	return p
}
func (g *Gateway) connection(w http.ResponseWriter, r *http.Request) (host.Connection, bool) {
	c, e := g.hosts.Read(principal(r), r.PathValue("cid"))
	if e != nil {
		hostError(w, e)
		return c, false
	}
	return c, true
}
func (g *Gateway) connectNative(w http.ResponseWriter, r *http.Request) {
	var in host.ConnectInput
	if !readJSON(w, r, &in) {
		return
	}
	c, e := g.hosts.Connect(r.Context(), principal(r), in)
	if e != nil {
		hostError(w, e)
		return
	}
	snap, e := g.store.Snapshot(r.Context(), c.Binding.SessionID)
	if e != nil {
		_ = g.hosts.Release(r.Context(), principal(r), c.ID)
		hostError(w, e)
		return
	}
	writeJSON(w, 201, map[string]any{"connection": c, "snapshot": scopedSnapshot(snap, c.Binding), "watermark": snap.Watermark})
}
func (g *Gateway) connectionSnapshot(w http.ResponseWriter, r *http.Request) {
	c, ok := g.connection(w, r)
	if !ok {
		return
	}
	s, e := g.store.Snapshot(r.Context(), c.Binding.SessionID)
	if e != nil {
		hostError(w, e)
		return
	}
	writeJSON(w, 200, scopedSnapshot(s, c.Binding))
}
func (g *Gateway) connectionEvents(w http.ResponseWriter, r *http.Request) {
	c, ok := g.connection(w, r)
	if !ok {
		return
	}
	after, e := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
	if e != nil || after < 0 {
		writeError(w, 400, "invalid_cursor")
		return
	}
	p, e := g.store.Events(r.Context(), c.Binding.SessionID, after)
	if e != nil {
		hostError(w, e)
		return
	}
	writeJSON(w, 200, filterEvents(p, c.Binding.PanelID))
}
func (g *Gateway) connectionHistory(w http.ResponseWriter, r *http.Request) {
	c, ok := g.connection(w, r)
	if !ok {
		return
	}
	p, e := g.agents.History(r.Context(), c.Binding.SessionID, c.Binding.ID, r.URL.Query().Get("cursor"))
	if e != nil {
		hostError(w, e)
		return
	}
	writeJSON(w, 200, p)
}
func (g *Gateway) connectionReceipt(w http.ResponseWriter, r *http.Request) {
	c, ok := g.connection(w, r)
	if !ok {
		return
	}
	p, e := g.store.AgentRequest(r.Context(), c.Binding.SessionID, c.Binding.ID, r.PathValue("rid"))
	if e != nil {
		hostError(w, e)
		return
	}
	writeJSON(w, 200, p)
}

type leaseInput struct {
	LeaseID string `json:"leaseId"`
	Fence   int64  `json:"fence"`
}

func (g *Gateway) connectionHeartbeat(w http.ResponseWriter, r *http.Request) {
	var in leaseInput
	if !readJSON(w, r, &in) {
		return
	}
	if e := g.hosts.Heartbeat(principal(r), r.PathValue("cid"), in.LeaseID, in.Fence); e != nil {
		hostError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) connectionRelease(w http.ResponseWriter, r *http.Request) {
	var empty struct{}
	if !readJSON(w, r, &empty) {
		return
	}
	if e := g.hosts.Release(r.Context(), principal(r), r.PathValue("cid")); e != nil {
		hostError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) connectionSend(w http.ResponseWriter, r *http.Request) {
	var in struct {
		leaseInput
		RequestID string `json:"requestId"`
		Text      string `json:"text"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var v agent.Request
	var fresh bool
	e := g.hosts.WithWrite(r.Context(), principal(r), r.PathValue("cid"), in.LeaseID, in.Fence, "", "", "send", in.RequestID, func(c host.Connection) error {
		var e error
		v, fresh, e = g.agents.Send(r.Context(), c.Binding.SessionID, c.Binding.ID, in.RequestID, in.Text)
		return e
	})
	if e != nil {
		hostError(w, e)
		return
	}
	status := 200
	if fresh {
		status = 202
	}
	writeJSON(w, status, v)
}
func (g *Gateway) connectionResume(w http.ResponseWriter, r *http.Request) {
	var in leaseInput
	if !readJSON(w, r, &in) {
		return
	}
	e := g.hosts.WithWrite(r.Context(), principal(r), r.PathValue("cid"), in.LeaseID, in.Fence, "", "", "resume", "", func(c host.Connection) error { return g.agents.Resume(r.Context(), c.Binding.SessionID, c.Binding.ID) })
	if e != nil {
		hostError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) connectionInterrupt(w http.ResponseWriter, r *http.Request) {
	var in struct {
		leaseInput
		RequestID string `json:"requestId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	e := g.hosts.WithWrite(r.Context(), principal(r), r.PathValue("cid"), in.LeaseID, in.Fence, "", "", "interrupt", in.RequestID, func(c host.Connection) error {
		return g.agents.Interrupt(r.Context(), c.Binding.SessionID, c.Binding.ID, in.RequestID)
	})
	if e != nil {
		hostError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) ownerWrite(r *http.Request, action, rid string, fn func(host.Connection) error) error {
	if g.hosts == nil {
		return host.ErrForbidden
	}
	f, e := strconv.ParseInt(r.Header.Get("X-JJRemote-Fence"), 10, 64)
	if e != nil {
		return host.ErrLease
	}
	return g.hosts.WithWrite(r.Context(), g.ownerPrincipal(r), r.Header.Get("X-JJRemote-Connection"), r.Header.Get("X-JJRemote-Lease"), f, r.PathValue("sid"), r.PathValue("bid"), action, rid, fn)
}
