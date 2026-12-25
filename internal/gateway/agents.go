package gateway

import (
	"errors"
	"net/http"

	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/host"
)

func agentError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, agent.ErrIdentity):
		writeError(w, 404, "native_thread_not_available")
	case errors.Is(e, agent.ErrBusy):
		writeError(w, 409, "native_thread_busy")
	case errors.Is(e, agent.ErrUncertain):
		writeError(w, 409, "native_outcome_uncertain")
	case errors.Is(e, agent.ErrUnsupported):
		writeError(w, 422, "native_protocol_unsupported")
	case errors.Is(e, agent.ErrUnavailable):
		writeError(w, 503, "native_agent_unavailable")
	default:
		resultError(w, e)
	}
}
func (g *Gateway) agentBind(w http.ResponseWriter, r *http.Request) {
	if g.agents == nil {
		writeError(w, 503, "native_agent_unavailable")
		return
	}
	var in struct {
		Engine         string `json:"engine"`
		Mode           string `json:"mode"`
		NativeThreadID string `json:"nativeThreadId"`
		Label          string `json:"label"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	b, e := g.agents.Bind(r.Context(), r.PathValue("sid"), in.Mode, in.NativeThreadID, in.Label, in.Engine)
	if e != nil {
		agentError(w, e)
		return
	}
	writeJSON(w, 201, b)
}
func (g *Gateway) agentHistory(w http.ResponseWriter, r *http.Request) {
	if g.agents == nil {
		writeError(w, 503, "native_agent_unavailable")
		return
	}
	cursor := r.URL.Query().Get("cursor")
	b, e := g.store.Agent(r.Context(), r.PathValue("sid"), r.PathValue("bid"))
	if e != nil {
		agentError(w, e)
		return
	}
	v, e := g.agents.ObserveHistory(r.Context(), b, cursor)
	if e != nil {
		agentError(w, e)
		return
	}
	writeJSON(w, 200, v)
}
func (g *Gateway) agentSend(w http.ResponseWriter, r *http.Request) {
	if g.agents == nil {
		writeError(w, 503, "native_agent_unavailable")
		return
	}
	var in struct {
		RequestID string `json:"requestId"`
		Text      string `json:"text"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var v agent.Request
	var fresh bool
	e := g.ownerWrite(r, "send", in.RequestID, func(c host.Connection) error {
		var e error
		v, fresh, e = g.agents.Send(r.Context(), c.Binding.SessionID, c.Binding.ID, in.RequestID, in.Text)
		return e
	})
	if e != nil {
		hostError(w, e)
		return
	}
	code := 200
	if fresh {
		code = 202
	}
	writeJSON(w, code, v)
}
func (g *Gateway) agentResume(w http.ResponseWriter, r *http.Request) {
	if g.agents == nil {
		writeError(w, 503, "native_agent_unavailable")
		return
	}
	var empty struct{}
	if !readJSON(w, r, &empty) {
		return
	}
	if e := g.ownerWrite(r, "resume", "", func(c host.Connection) error { return g.agents.Resume(r.Context(), c.Binding.SessionID, c.Binding.ID) }); e != nil {
		hostError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) agentInterrupt(w http.ResponseWriter, r *http.Request) {
	if g.agents == nil {
		writeError(w, 503, "native_agent_unavailable")
		return
	}
	var in struct {
		RequestID string `json:"requestId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if e := g.ownerWrite(r, "interrupt", in.RequestID, func(c host.Connection) error {
		return g.agents.Interrupt(r.Context(), c.Binding.SessionID, c.Binding.ID, in.RequestID)
	}); e != nil {
		hostError(w, e)
		return
	}
	w.WriteHeader(204)
}

func (g *Gateway) agentEngines(w http.ResponseWriter, r *http.Request) {
	list := []string{}
	if g.agents != nil {
		list = g.agents.Engines()
	}
	writeJSON(w, 200, list)
}

func (g *Gateway) agentRequestStatus(w http.ResponseWriter, r *http.Request) {
	v, e := g.store.AgentRequest(r.Context(), r.PathValue("sid"), r.PathValue("bid"), r.PathValue("rid"))
	if e != nil {
		agentError(w, e)
		return
	}
	writeJSON(w, 200, v)
}
