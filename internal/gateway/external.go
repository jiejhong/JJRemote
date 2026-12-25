package gateway

import (
	"github.com/jiejhong/JJRemote/internal/host"
	"net/http"
)

func (g *Gateway) connectExternal(w http.ResponseWriter, r *http.Request) {
	var in host.ConnectInput
	if !readJSON(w, r, &in) {
		return
	}
	c, e := g.hosts.ConnectExternal(r.Context(), principal(r), in)
	if e != nil {
		hostError(w, e)
		return
	}
	writeJSON(w, 201, c)
}
func (g *Gateway) externalHistory(w http.ResponseWriter, r *http.Request) {
	page, e := g.hosts.ExternalHistory(r.Context(), principal(r), r.PathValue("cid"), r.URL.Query().Get("cursor"))
	if e != nil {
		hostError(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, page)
}
func (g *Gateway) releaseExternal(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if !readJSON(w, r, &in) {
		return
	}
	if e := g.hosts.ReleaseExternal(principal(r), r.PathValue("cid")); e != nil {
		hostError(w, e)
		return
	}
	w.WriteHeader(204)
}
