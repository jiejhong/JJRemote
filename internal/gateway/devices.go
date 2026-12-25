package gateway

import (
	"encoding/base64"
	"errors"
	"github.com/jiejhong/JJRemote/internal/device"
	"net/http"
	"strconv"
)

func deviceError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, device.ErrLease):
		writeError(w, 409, "device_lease")
	case errors.Is(e, device.ErrUnavailable):
		writeError(w, 503, "device_unavailable")
	default:
		resultError(w, e)
	}
}
func (g *Gateway) deviceTargets(w http.ResponseWriter, r *http.Request) {
	if g.devices == nil {
		writeJSON(w, 200, []device.PublicTarget{})
		return
	}
	writeJSON(w, 200, g.devices.Targets())
}
func (g *Gateway) deviceConnect(w http.ResponseWriter, r *http.Request) {
	if g.devices == nil {
		deviceError(w, device.ErrUnavailable)
		return
	}
	var in struct {
		Mode string `json:"mode"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	v, e := g.devices.Connect(r.Context(), r.PathValue("sid"), r.PathValue("pid"), in.Mode)
	if e != nil {
		deviceError(w, e)
		return
	}
	writeJSON(w, 201, v)
}
func (g *Gateway) deviceHeartbeat(w http.ResponseWriter, r *http.Request) {
	if g.devices == nil {
		deviceError(w, device.ErrUnavailable)
		return
	}
	var in struct {
		Lease string `json:"leaseToken"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if e := g.devices.Heartbeat(r.PathValue("sid"), r.PathValue("pid"), in.Lease); e != nil {
		deviceError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) deviceDisconnect(w http.ResponseWriter, r *http.Request) {
	if g.devices == nil {
		deviceError(w, device.ErrUnavailable)
		return
	}
	var in struct {
		Lease string `json:"leaseToken"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if e := g.devices.Disconnect(r.PathValue("sid"), r.PathValue("pid"), in.Lease); e != nil {
		deviceError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) deviceWrite(w http.ResponseWriter, r *http.Request) {
	if g.devices == nil {
		deviceError(w, device.ErrUnavailable)
		return
	}
	var in struct {
		Lease string `json:"leaseToken"`
		ID    string `json:"requestId"`
		Data  string `json:"data"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	b, e := base64.StdEncoding.Strict().DecodeString(in.Data)
	if e != nil || len(b) == 0 || len(b) > 1024 {
		writeError(w, 400, "invalid_input")
		return
	}
	v, e := g.devices.Write(r.Context(), r.PathValue("sid"), r.PathValue("pid"), in.Lease, in.ID, b)
	if e != nil {
		deviceError(w, e)
		return
	}
	writeJSON(w, 200, v)
}
func (g *Gateway) deviceLogs(w http.ResponseWriter, r *http.Request) {
	after := int64(0)
	if q := r.URL.Query().Get("after_seq"); q != "" {
		v, e := strconv.ParseInt(q, 10, 64)
		if e != nil || v < 0 {
			writeError(w, 400, "invalid_cursor")
			return
		}
		after = v
	}
	p, e := g.store.DeviceLogs(r.Context(), r.PathValue("sid"), r.PathValue("pid"), after)
	if e != nil {
		deviceError(w, e)
		return
	}
	writeJSON(w, 200, p)
}
func (g *Gateway) deviceReceipt(w http.ResponseWriter, r *http.Request) {
	v, e := g.store.DeviceReceipt(r.Context(), r.PathValue("sid"), r.PathValue("pid"), r.PathValue("rid"))
	if e != nil {
		deviceError(w, e)
		return
	}
	writeJSON(w, 200, v)
}
