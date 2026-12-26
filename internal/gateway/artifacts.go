package gateway

import (
	"errors"
	"fmt"
	"github.com/jiejhong/JJRemote/internal/artifact"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// At most four 16 MiB response buffers across requests; no unbounded buffering.
var artifactBuffers = make(chan struct{}, 4)

func (g *Gateway) artifactView(w http.ResponseWriter, r *http.Request) (artifact.View, bool) {
	if g.artifacts == nil {
		writeError(w, 503, "artifact_unavailable")
		return artifact.View{}, false
	}
	w.Header().Set("Cache-Control", "no-store")
	if id := r.PathValue("eid"); id != "" {
		c, e := g.hosts.ReadExternal(principal(r), id)
		if e != nil {
			hostError(w, e)
			return artifact.View{}, false
		}
		return artifact.View{External: true, Engine: c.Scope.Engine, ProfileScopeID: c.Scope.ProfileScopeID, NativeSessionID: c.Scope.NativeSessionID}, true
	}
	if r.PathValue("cid") != "" {
		c, ok := g.connection(w, r)
		if !ok {
			return artifact.View{}, false
		}
		return artifact.View{SessionID: c.Binding.SessionID, Engine: c.Scope.Engine, ProfileScopeID: c.Scope.ProfileScopeID, NativeSessionID: c.Scope.NativeSessionID}, true
	}
	sid := r.PathValue("sid")
	if _, e := g.store.Snapshot(r.Context(), sid); e != nil {
		resultError(w, e)
		return artifact.View{}, false
	}
	return artifact.View{SessionID: sid, Owner: true}, true
}
func artifactError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, artifact.ErrDenied):
		writeError(w, 404, "artifact_not_found")
	case errors.Is(e, artifact.ErrChanged):
		writeError(w, 409, "artifact_changed")
	case errors.Is(e, artifact.ErrInvalid):
		writeError(w, 400, "invalid_artifact_request")
	default:
		writeError(w, 503, "artifact_unavailable")
	}
}
func (g *Gateway) artifactList(w http.ResponseWriter, r *http.Request) {
	v, ok := g.artifactView(w, r)
	if !ok {
		return
	}
	cursor := 0
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil {
			artifactError(w, artifact.ErrInvalid)
			return
		}
		cursor = n
	}
	p, e := g.artifacts.List(v, r.URL.Query().Get("dir"), cursor)
	if e != nil {
		artifactError(w, e)
		return
	}
	if _, ok = g.artifactView(w, r); !ok {
		return
	}
	writeJSON(w, 200, p)
}
func (g *Gateway) artifactMetadata(w http.ResponseWriter, r *http.Request) {
	v, ok := g.artifactView(w, r)
	if !ok {
		return
	}
	f, item, e := g.artifacts.Open(v, r.PathValue("aid"))
	if e != nil {
		artifactError(w, e)
		return
	}
	defer f.Close()
	if _, ok = g.artifactView(w, r); !ok {
		return
	}
	writeJSON(w, 200, item)
}
func (g *Gateway) artifactText(w http.ResponseWriter, r *http.Request) {
	v, ok := g.artifactView(w, r)
	if !ok {
		return
	}
	t, e := g.artifacts.Text(v, r.PathValue("aid"))
	if e != nil {
		artifactError(w, e)
		return
	}
	if _, ok = g.artifactView(w, r); !ok {
		return
	}
	writeJSON(w, 200, t)
}
func artifactRange(raw string, size int64) (start, count int64, partial bool, err error) {
	if size < 0 {
		return 0, 0, false, artifact.ErrInvalid
	}
	if raw == "" {
		if size > artifact.MaxChunk {
			return 0, 0, false, artifact.ErrInvalid
		}
		return 0, size, false, nil
	}
	if !strings.HasPrefix(raw, "bytes=") || strings.Contains(raw, ",") {
		return 0, 0, false, artifact.ErrInvalid
	}
	pair := strings.Split(strings.TrimPrefix(raw, "bytes="), "-")
	if len(pair) != 2 || pair[0] == "" || size == 0 {
		return 0, 0, false, artifact.ErrInvalid
	}
	start, e := strconv.ParseInt(pair[0], 10, 64)
	if e != nil || start < 0 || start >= size {
		return 0, 0, false, artifact.ErrInvalid
	}
	end := size - 1
	if pair[1] != "" {
		end, e = strconv.ParseInt(pair[1], 10, 64)
		if e != nil || end < start || end >= size {
			return 0, 0, false, artifact.ErrInvalid
		}
	}
	count = end - start + 1
	if count > artifact.MaxChunk {
		return 0, 0, false, artifact.ErrInvalid
	}
	return start, count, true, nil
}
func (g *Gateway) artifactContent(w http.ResponseWriter, r *http.Request) {
	v, ok := g.artifactView(w, r)
	if !ok {
		return
	}
	select {
	case artifactBuffers <- struct{}{}:
		defer func() { <-artifactBuffers }()
	default:
		writeError(w, 429, "artifact_busy")
		return
	}
	f, item, e := g.artifacts.Open(v, r.PathValue("aid"))
	if e != nil {
		artifactError(w, e)
		return
	}
	defer f.Close()
	start, count, partial, e := artifactRange(r.Header.Get("Range"), item.Size)
	w.Header().Set("Accept-Ranges", "bytes")
	if e != nil {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", item.Size))
		writeError(w, 416, "artifact_range_required")
		return
	}
	if _, e = f.Seek(start, io.SeekStart); e != nil {
		artifactError(w, artifact.ErrChanged)
		return
	}
	var raw []byte
	if r.Method != "HEAD" && count > 0 {
		raw = make([]byte, count)
		if _, e = io.ReadFull(f, raw); e != nil {
			artifactError(w, artifact.ErrChanged)
			return
		}
	}
	if e = g.artifacts.VerifyHandle(v, r.PathValue("aid"), f); e != nil {
		artifactError(w, e)
		return
	}
	// The connection is checked again before delivery so a revoked/expired
	// observer cannot finish a pending read just by holding a file handle.
	if _, ok = g.artifactView(w, r); !ok {
		return
	}
	// Always attachment + octet stream: no active content hosted by the Gateway.
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": item.Name}))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Content-Length", strconv.FormatInt(count, 10))
	w.Header().Set("Cache-Control", "no-store")
	if partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+count-1, item.Size))
		w.WriteHeader(206)
	} else {
		w.WriteHeader(200)
	}
	if r.Method != "HEAD" && count > 0 {
		_, _ = w.Write(raw)
	}
}
