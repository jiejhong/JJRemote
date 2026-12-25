// Package gateway hosts the local authenticated workbench API.
package gateway

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jiejhong/JJRemote/internal/agenthub"
	"github.com/jiejhong/JJRemote/internal/artifact"
	"github.com/jiejhong/JJRemote/internal/device"
	"github.com/jiejhong/JJRemote/internal/host"
	"github.com/jiejhong/JJRemote/internal/plugin"
	"github.com/jiejhong/JJRemote/internal/session"
)

type Gateway struct {
	store        *session.Store
	registry     *plugin.Registry
	token        string
	web          string
	agents       *agenthub.Hub
	devices      *device.Manager
	hosts        *host.Service
	artifacts    *artifact.Service
	remoteHost   string
	peerCIDR     *net.IPNet
	overlayCheck func() error
	devTSHTTP    bool
	socket       socketState
	handler      http.Handler
}

func New(s *session.Store, r *plugin.Registry, token, web string, hubs ...*agenthub.Hub) (http.Handler, error) {
	var hub *agenthub.Hub
	if len(hubs) > 0 {
		hub = hubs[0]
	}
	return NewWithDevices(s, r, token, web, hub, nil)
}
func NewWithDevices(s *session.Store, r *plugin.Registry, token, web string, hub *agenthub.Hub, devices *device.Manager) (http.Handler, error) {
	return NewWithHost(s, r, token, web, hub, devices, nil, "")
}
func NewWithHost(s *session.Store, r *plugin.Registry, token, web string, hub *agenthub.Hub, devices *device.Manager, hosts *host.Service, remoteHost string) (http.Handler, error) {
	return NewWithOverlay(s, r, token, web, hub, devices, hosts, remoteHost, nil, nil)
}

// peerCIDR is only set for an explicitly validated N2N overlay. HTTP requests
// and WSS upgrades use the direct transport peer, never proxy headers.
func NewWithOverlay(s *session.Store, r *plugin.Registry, token, web string, hub *agenthub.Hub, devices *device.Manager, hosts *host.Service, remoteHost string, peerCIDR *net.IPNet, overlayCheck func() error) (http.Handler, error) {
	return NewWithOverlayMode(s, r, token, web, hub, devices, hosts, remoteHost, peerCIDR, overlayCheck, false)
}

func NewWithOverlayMode(s *session.Store, r *plugin.Registry, token, web string, hub *agenthub.Hub, devices *device.Manager, hosts *host.Service, remoteHost string, peerCIDR *net.IPNet, overlayCheck func() error, devTSHTTP bool) (http.Handler, error) {
	return NewWithArtifacts(s, r, token, web, hub, devices, hosts, remoteHost, peerCIDR, overlayCheck, devTSHTTP, nil)
}
func NewWithArtifacts(s *session.Store, r *plugin.Registry, token, web string, hub *agenthub.Hub, devices *device.Manager, hosts *host.Service, remoteHost string, peerCIDR *net.IPNet, overlayCheck func() error, devTSHTTP bool, artifacts *artifact.Service) (http.Handler, error) {

	if devTSHTTP {
		h, _, e := net.SplitHostPort(remoteHost)
		if e != nil || !isTailnetIP(net.ParseIP(h)) || peerCIDR != nil || overlayCheck == nil {
			return nil, errors.New("dev-ts-http requires verified exact Tailnet interface and literal Host")
		}
	}
	if peerCIDR != nil && remoteHost == "" {
		return nil, errors.New("overlay peer policy requires exact remote Host")
	}
	if len(token) < 32 || len(token) > 256 || strings.ContainsAny(token, "\r\n\t ") {
		return nil, errors.New("owner token must contain 32–256 non-whitespace characters")
	}
	g := &Gateway{store: s, registry: r, token: token, web: web, agents: hub, devices: devices, hosts: hosts, remoteHost: remoteHost, peerCIDR: peerCIDR, overlayCheck: overlayCheck, devTSHTTP: devTSHTTP, artifacts: artifacts}
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", g.health)
	m.HandleFunc("GET /api/v1/host", g.anyAuth(g.hostInfo))
	m.HandleFunc("GET /api/v1/sessions/{sid}/artifacts", g.authorize(g.artifactList))
	m.HandleFunc("GET /api/v1/sessions/{sid}/artifacts/{aid}/metadata", g.authorize(g.artifactMetadata))
	m.HandleFunc("GET /api/v1/sessions/{sid}/artifacts/{aid}/text", g.authorize(g.artifactText))
	m.HandleFunc("GET /api/v1/sessions/{sid}/artifacts/{aid}/content", g.authorize(g.artifactContent))
	m.HandleFunc("GET /api/v1/session-connections/{cid}/artifacts", g.anyAuth(g.artifactList))
	m.HandleFunc("GET /api/v1/session-connections/{cid}/artifacts/{aid}/metadata", g.anyAuth(g.artifactMetadata))
	m.HandleFunc("GET /api/v1/session-connections/{cid}/artifacts/{aid}/text", g.anyAuth(g.artifactText))
	m.HandleFunc("GET /api/v1/session-connections/{cid}/artifacts/{aid}/content", g.anyAuth(g.artifactContent))
	m.HandleFunc("GET /api/v1/external-session-connections/{eid}/artifacts", g.anyAuth(g.artifactList))
	m.HandleFunc("GET /api/v1/external-session-connections/{eid}/artifacts/{aid}/metadata", g.anyAuth(g.artifactMetadata))
	m.HandleFunc("GET /api/v1/external-session-connections/{eid}/artifacts/{aid}/text", g.anyAuth(g.artifactText))
	m.HandleFunc("GET /api/v1/external-session-connections/{eid}/artifacts/{aid}/content", g.anyAuth(g.artifactContent))

	m.HandleFunc("GET /api/v1/agents", g.anyAuth(g.hostAgents))
	m.HandleFunc("GET /api/v1/agents/{engine}/sessions", g.anyAuth(g.nativeCatalog))
	m.HandleFunc("POST /api/v1/external-session-connections", g.anyAuth(g.connectExternal))
	m.HandleFunc("GET /api/v1/external-session-connections/{cid}/history", g.anyAuth(g.externalHistory))
	m.HandleFunc("POST /api/v1/external-session-connections/{cid}/release", g.anyAuth(g.releaseExternal))
	m.HandleFunc("POST /api/v1/session-connections", g.anyAuth(g.connectNative))
	m.HandleFunc("GET /api/v1/session-connections/{cid}/snapshot", g.anyAuth(g.connectionSnapshot))
	m.HandleFunc("GET /api/v1/session-connections/{cid}/events", g.anyAuth(g.connectionEvents))
	m.HandleFunc("GET /api/v1/session-connections/{cid}/history", g.anyAuth(g.connectionHistory))
	m.HandleFunc("GET /api/v1/session-connections/{cid}/requests/{rid}", g.anyAuth(g.connectionReceipt))
	m.HandleFunc("POST /api/v1/session-connections/{cid}/heartbeat", g.anyAuth(g.connectionHeartbeat))
	m.HandleFunc("POST /api/v1/session-connections/{cid}/release", g.anyAuth(g.connectionRelease))
	m.HandleFunc("POST /api/v1/session-connections/{cid}/messages", g.anyAuth(g.connectionSend))
	m.HandleFunc("POST /api/v1/session-connections/{cid}/resume", g.anyAuth(g.connectionResume))
	m.HandleFunc("POST /api/v1/session-connections/{cid}/interrupt", g.anyAuth(g.connectionInterrupt))
	m.HandleFunc("POST /api/v1/session-connections/{cid}/stream-ticket", g.anyAuth(g.socketTicket))
	m.HandleFunc("GET /api/v1/session-connections/{cid}/stream", g.socketEvents)

	m.HandleFunc("GET /api/v1/device-targets", g.authorize(g.deviceTargets))
	m.HandleFunc("POST /api/v1/sessions/{sid}/panels/{pid}/device/connect", g.authorize(g.deviceConnect))
	m.HandleFunc("POST /api/v1/sessions/{sid}/panels/{pid}/device/heartbeat", g.authorize(g.deviceHeartbeat))
	m.HandleFunc("POST /api/v1/sessions/{sid}/panels/{pid}/device/disconnect", g.authorize(g.deviceDisconnect))
	m.HandleFunc("POST /api/v1/sessions/{sid}/panels/{pid}/device/write", g.authorize(g.deviceWrite))
	m.HandleFunc("GET /api/v1/sessions/{sid}/panels/{pid}/device/logs", g.authorize(g.deviceLogs))
	m.HandleFunc("GET /api/v1/sessions/{sid}/panels/{pid}/device/requests/{rid}", g.authorize(g.deviceReceipt))

	m.HandleFunc("GET /api/v1/plugins", g.authorize(g.plugins))
	m.HandleFunc("GET /api/v1/sessions", g.authorize(g.sessions))
	m.HandleFunc("POST /api/v1/sessions", g.authorize(g.createSession))
	m.HandleFunc("GET /api/v1/sessions/{sid}/snapshot", g.authorize(g.snapshot))
	m.HandleFunc("GET /api/v1/sessions/{sid}/events", g.authorize(g.events))
	m.HandleFunc("POST /api/v1/sessions/{sid}/stream-ticket", g.authorize(g.socketTicket))
	m.HandleFunc("GET /api/v1/sessions/{sid}/stream", g.socketEvents)
	m.HandleFunc("POST /api/v1/sessions/{sid}/panels", g.authorize(g.addPanel))
	m.HandleFunc("POST /api/v1/sessions/{sid}/panels/{pid}/close", g.authorize(g.closePanel))
	m.HandleFunc("POST /api/v1/sessions/{sid}/panels/{pid}/reopen", g.authorize(g.reopenPanel))
	m.HandleFunc("POST /api/v1/sessions/{sid}/panels/{pid}/invoke", g.authorize(g.invoke))
	m.HandleFunc("PUT /api/v1/sessions/{sid}/layout", g.authorize(g.layout))
	m.HandleFunc("GET /api/v1/agent-engines", g.authorize(g.agentEngines))
	m.HandleFunc("POST /api/v1/sessions/{sid}/agents", g.authorize(g.agentBind))
	m.HandleFunc("GET /api/v1/sessions/{sid}/agents/{bid}/history", g.authorize(g.agentHistory))
	m.HandleFunc("POST /api/v1/sessions/{sid}/agents/{bid}/messages", g.authorize(g.agentSend))
	m.HandleFunc("GET /api/v1/sessions/{sid}/agents/{bid}/requests/{rid}", g.authorize(g.agentRequestStatus))
	m.HandleFunc("POST /api/v1/sessions/{sid}/agents/{bid}/resume", g.authorize(g.agentResume))
	m.HandleFunc("POST /api/v1/sessions/{sid}/agents/{bid}/interrupt", g.authorize(g.agentInterrupt))
	m.HandleFunc("/", g.static)
	g.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if (g.remoteHost == "" && !loopbackHost(r.Host)) || (g.remoteHost != "" && (r.Host != g.remoteHost || (!g.devTSHTTP && r.TLS == nil) || (g.devTSHTTP && r.TLS != nil))) {
			writeError(w, 403, "invalid_host")
			return
		}
		if g.devTSHTTP {
			peer, _, e := net.SplitHostPort(r.RemoteAddr)
			if e != nil || !isTailnetIP(net.ParseIP(peer)) || r.URL.IsAbs() || hasProxyHeaders(r) {
				writeError(w, 403, "invalid_dev_tailnet_peer")
				return
			}
			w.Header().Set("X-JJRemote-Transport", "dev-ts-http")
		}
		if g.peerCIDR != nil {
			peer, _, e := net.SplitHostPort(r.RemoteAddr)
			if e != nil || !validPeerIP(net.ParseIP(peer), g.peerCIDR) {
				writeError(w, 403, "invalid_overlay_peer")
				return
			}
		}
		// Revalidate N2N identity on every new HTTP request / WSS handshake.
		// A removed, renamed or reassigned interface is never silently accepted.
		if g.overlayCheck != nil && g.overlayCheck() != nil {
			writeError(w, 503, "overlay_interface_unavailable")
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; object-src 'none'; connect-src 'self' "+strings.Replace(requestOrigin(r), "http", "ws", 1)+"; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if origin := r.Header.Get("Origin"); origin != "" {
			u, e := url.Parse(origin)
			if e != nil || u.Scheme != strings.Split(requestOrigin(r), ":")[0] || u.Host != r.Host || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
				writeError(w, 403, "invalid_origin")
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		m.ServeHTTP(w, r)
	})
	return g, nil
}

func loopbackHost(raw string) bool {
	host := raw
	if h, _, e := net.SplitHostPort(raw); e == nil {
		if _, port, x := net.SplitHostPort(raw); x != nil {
			return false
		} else if n, x := strconv.Atoi(port); x != nil || n < 1 || n > 65535 {
			return false
		}
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	p := net.ParseIP(host)
	return p != nil && p.IsLoopback()
}

// ValidateAddr rejects non-loopback listeners unless explicit overlay mode is selected.
func ValidateAddr(addr string) error {
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host == "" || port == "" {
		return errors.New("listen address must be a literal loopback IP and port")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("PR1 only permits literal loopback listeners")
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 0 || n > 65535 {
		return errors.New("invalid port")
	}
	return nil
}
func (g *Gateway) authorize(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		values := r.Header.Values("Authorization")
		if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") || subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(values[0], "Bearer ")), []byte(g.token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, 401, "unauthorized")
			return
		}
		next(w, r)
	}
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}
func resultError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, session.ErrNotFound):
		writeError(w, 404, "not_found")
	case errors.Is(e, session.ErrInvalid):
		writeError(w, 400, "invalid_input")
	case errors.Is(e, session.ErrConflict):
		writeError(w, 409, "state_conflict")
	case errors.Is(e, session.ErrUnsupported):
		writeError(w, 422, "unsupported")
	default:
		writeError(w, 500, "internal_error")
	}
}
func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	typ, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || typ != "application/json" {
		writeError(w, 415, "expected_json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	wire := json.NewDecoder(r.Body)
	var raw json.RawMessage
	if wire.Decode(&raw) != nil || wire.Decode(new(any)) != io.EOF || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		writeError(w, 400, "invalid_json")
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		writeError(w, 400, "invalid_json")
		return false
	}
	return true
}
func (g *Gateway) health(w http.ResponseWriter, r *http.Request) {
	if g.store.Ping(r.Context()) != nil {
		writeError(w, 503, "unavailable")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
func (g *Gateway) plugins(w http.ResponseWriter, r *http.Request) {
	list := g.registry.List()
	list = slices.DeleteFunc(list, func(m plugin.Manifest) bool {
		if plugin.IsDevice(m.ID) {
			return g.devices == nil || !g.devices.HasKind(plugin.DeviceKind(m.ID))
		}
		return m.ID == "agent.chat" && g.agents == nil
	})
	writeJSON(w, 200, list)
}
func (g *Gateway) sessions(w http.ResponseWriter, r *http.Request) {
	x, e := g.store.List(r.Context())
	if e != nil {
		resultError(w, e)
		return
	}
	writeJSON(w, 200, x)
}
func (g *Gateway) createSession(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title string `json:"title"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	x, e := g.store.Create(r.Context(), in.Title)
	if e != nil {
		resultError(w, e)
		return
	}
	writeJSON(w, 201, x)
}
func (g *Gateway) snapshot(w http.ResponseWriter, r *http.Request) {
	x, e := g.store.Snapshot(r.Context(), r.PathValue("sid"))
	if e != nil {
		resultError(w, e)
		return
	}
	writeJSON(w, 200, x)
}
func (g *Gateway) events(w http.ResponseWriter, r *http.Request) {
	after := int64(0)
	q := r.URL.Query()
	if v, ok := q["after_seq"]; ok {
		if len(v) != 1 {
			writeError(w, 400, "invalid_cursor")
			return
		}
		var e error
		after, e = strconv.ParseInt(v[0], 10, 64)
		if e != nil || after < 0 {
			writeError(w, 400, "invalid_cursor")
			return
		}
	}
	x, e := g.store.Events(r.Context(), r.PathValue("sid"), after)
	if e != nil {
		resultError(w, e)
		return
	}
	writeJSON(w, 200, x)
}
func (g *Gateway) addPanel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PluginID string          `json:"pluginId"`
		Config   json.RawMessage `json:"config"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if plugin.IsDevice(in.PluginID) {
		if g.devices == nil {
			writeError(w, 422, "unsupported")
			return
		}
		if e := g.devices.ValidatePanel(in.PluginID, in.Config); e != nil {
			deviceError(w, e)
			return
		}
	}
	x, e := g.store.AddPanel(r.Context(), r.PathValue("sid"), in.PluginID, in.Config)
	if e != nil {
		resultError(w, e)
		return
	}
	writeJSON(w, 201, x)
}
func (g *Gateway) closePanel(w http.ResponseWriter, r *http.Request)  { g.changeClosed(w, r, true) }
func (g *Gateway) reopenPanel(w http.ResponseWriter, r *http.Request) { g.changeClosed(w, r, false) }
func (g *Gateway) changeClosed(w http.ResponseWriter, r *http.Request, closed bool) {
	var empty struct{}
	if !readJSON(w, r, &empty) {
		return
	}
	var e error
	if closed && g.devices != nil {
		e = g.devices.ClosePanel(r.Context(), r.PathValue("sid"), r.PathValue("pid"))
	} else {
		e = g.store.SetClosed(r.Context(), r.PathValue("sid"), r.PathValue("pid"), closed)
	}
	if e != nil {
		resultError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) layout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ExpectedSeq int64    `json:"expectedSeq"`
		Columns     int      `json:"columns"`
		Order       []string `json:"order"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	e := g.store.Layout(r.Context(), r.PathValue("sid"), in.ExpectedSeq, in.Columns, in.Order)
	if e != nil {
		resultError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (g *Gateway) invoke(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	x, e := g.store.Invoke(r.Context(), r.PathValue("sid"), r.PathValue("pid"), in.Method, in.Params)
	if e != nil {
		resultError(w, e)
		return
	}
	writeJSON(w, 200, map[string]string{"reply": x})
}
func (g *Gateway) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		writeError(w, 405, "method_not_allowed")
		return
	}
	if g.web == "" || strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, 404, "not_found")
		return
	}
	name := "index.html"
	if r.URL.Path != "/" {
		if !strings.HasPrefix(r.URL.Path, "/assets/") {
			writeError(w, 404, "not_found")
			return
		}
		name = strings.TrimPrefix(r.URL.Path, "/")
		if !filepath.IsLocal(name) || strings.Contains(name, "\\") {
			writeError(w, 404, "not_found")
			return
		}
	}
	path := filepath.Join(g.web, filepath.FromSlash(name))
	fi, e := os.Stat(path)
	if e != nil || !fi.Mode().IsRegular() {
		writeError(w, 404, "not_found")
		return
	}
	if name == "index.html" {
		w.Header().Set("Cache-Control", "no-store")
	}
	http.ServeFile(w, r, path)
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) { g.handler.ServeHTTP(w, r) }

// Dev HTTP has no reverse-proxy mode. Use only the direct TS transport peer.
func hasProxyHeaders(r *http.Request) bool {
	for key := range r.Header {
		k := strings.ToLower(key)
		if k == "forwarded" || k == "via" || k == "x-real-ip" || strings.HasPrefix(k, "x-forwarded-") {
			return true
		}
	}
	return false
}
