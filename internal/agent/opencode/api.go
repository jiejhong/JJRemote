package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jiejhong/JJRemote/internal/agent"
)

var idRE = regexp.MustCompile("^[A-Za-z0-9_.-]{1,128}$")
var ridRE = regexp.MustCompile("^[A-Za-z0-9_-]{16,64}$")

func validSession(id string) bool { return strings.HasPrefix(id, "ses_") && idRE.MatchString(id) }
func validMessage(id string) bool { return strings.HasPrefix(id, "msg_") && idRE.MatchString(id) }

type rule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

var denyAll = rule{"*", "*", "deny"}

type model struct {
	Provider string `json:"providerID"`
	ID       string `json:"id"`
	Variant  string `json:"variant"`
}

func (a *Adapter) nativeModel() model { return model{providerName, a.model, "default"} }

type location struct {
	Directory   string `json:"directory"`
	WorkspaceID string `json:"workspaceID"`
}
type nativeSession struct {
	ID, Agent, ParentID string
	Model               model
	Permissions         []rule
	Location            location
}

func (s *server) request(ctx context.Context, method, path string, in any, auth bool) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		v, e := json.Marshal(in)
		if e != nil {
			return nil, e
		}
		body = bytes.NewReader(v)
	}
	req, e := http.NewRequestWithContext(ctx, method, s.origin+path, body)
	if e != nil {
		return nil, e
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if path == "/api/event" {
		req.Header.Set("Accept", "text/event-stream")
	}
	if auth {
		req.SetBasicAuth("opencode", s.password)
	}
	r, e := s.client.Do(req)
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	return r, nil
}
func (s *server) json(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	r, e := s.request(ctx, method, path, in, true)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode == 404 {
		return agent.ErrIdentity
	}
	if r.StatusCode != 200 {
		return fmt.Errorf("%w: OpenCode HTTP %d", agent.ErrUnsupported, r.StatusCode)
	}
	if out != nil {
		d := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
		if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
			return agent.ErrUnsupported
		}
	}
	return nil
}
func (s *server) probe(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, e := s.request(ctx, "GET", "/api/session", nil, false)
	if e != nil {
		return e
	}
	r.Body.Close()
	if r.StatusCode != 401 {
		return agent.ErrIdentity
	}
	var info struct {
		Version string
		URLs    []string
	}
	if e = s.json(ctx, "GET", "/api/info", nil, &info); e != nil {
		return e
	}
	if info.Version != Version || len(info.URLs) == 0 {
		return agent.ErrUnsupported
	}
	for _, v := range info.URLs {
		u, e := url.Parse(v)
		if e != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() {
			return agent.ErrIdentity
		}
	}
	return nil
}
func deniesAll(rules []rule) bool {
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		if r.Effect != "deny" {
			return false
		}
		if r == denyAll {
			return true
		}
	}
	return false
}
func (a *Adapter) probeWorkspace(ctx context.Context, s *server, cwd string) error {
	query := "?" + url.Values{"location[directory]": {cwd}}.Encode()
	// Verify inline provider policy and exact generated URL, then native
	// agent and inventory. Do not trust ambient user/project configuration.
	var docs []struct {
		Type, Path string
		Info       struct {
			Policies  []rule
			Providers map[string]struct {
				Package  string
				Settings struct{ BaseURL string }
				Models   map[string]json.RawMessage
			}
		}
	}
	if e := s.json(ctx, "GET", "/api/config"+query, nil, &docs); e != nil {
		return e
	}
	found := false
	for _, d := range docs {
		if d.Type == "document" && d.Path == "" {
			p := d.Info.Providers[providerName]
			if p.Package == providerPackage && p.Settings.BaseURL == a.provider && p.Models[a.model] != nil && len(d.Info.Policies) == 2 && d.Info.Policies[0] == (rule{"provider.use", "*", "deny"}) && d.Info.Policies[1] == (rule{"provider.use", providerName, "allow"}) {
				found = true
			}
		}
	}
	if !found {
		return agent.ErrIdentity
	}
	var x struct {
		Data struct {
			ID, Mode    string
			Permissions []rule
		}
	}
	if e := s.json(ctx, "GET", "/api/agent/"+agentName+query, nil, &x); e != nil {
		return e
	}
	if x.Data.ID != agentName || x.Data.Mode != "primary" || !deniesAll(x.Data.Permissions) {
		return agent.ErrIdentity
	}
	var mcp struct{ Data []json.RawMessage }
	if e := s.json(ctx, "GET", "/api/mcp"+query, nil, &mcp); e != nil {
		return e
	}
	if mcp.Data == nil || len(mcp.Data) != 0 {
		return agent.ErrIdentity
	}
	var plugins struct {
		Data []struct {
			Source struct{ Type string }
			State  struct{ Status string }
		}
	}
	if e := s.json(ctx, "GET", "/api/plugin"+query, nil, &plugins); e != nil {
		return e
	}
	if plugins.Data == nil {
		return agent.ErrIdentity
	}
	for _, p := range plugins.Data {
		if p.Source.Type != "builtin" {
			return agent.ErrIdentity
		}
	}
	return nil
}
func (a *Adapter) native(ctx context.Context, s *server, id, cwd string) (nativeSession, error) {
	var x struct{ Data nativeSession }
	if !validSession(id) {
		return x.Data, agent.ErrIdentity
	}
	if e := s.json(ctx, "GET", "/api/session/"+id, nil, &x); e != nil {
		return x.Data, e
	}
	n := x.Data
	if n.ID != id || n.ParentID != "" || !samePath(n.Location.Directory, cwd) || n.Location.WorkspaceID != "" || n.Agent != agentName || n.Model != a.nativeModel() || len(n.Permissions) != 1 || n.Permissions[0] != denyAll {
		return n, agent.ErrIdentity
	}
	return n, nil
}
func (a *Adapter) binding(n nativeSession, cwd string) agent.NativeBinding {
	return agent.NativeBinding{Engine: a.Engine(), ThreadID: n.ID, Cwd: cwd, ProfileRef: profileRef, CLIVersion: Version}
}
func (a *Adapter) Create(ctx context.Context, cwd string) (agent.NativeBinding, error) {
	if e := privateDir(cwd); e != nil {
		return agent.NativeBinding{}, e
	}
	s, e := a.get(ctx)
	if e != nil {
		return agent.NativeBinding{}, e
	}
	// Workspace activation can lag server readiness.
	activate, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for {
		e = a.probeWorkspace(activate, s, cwd)
		if e == nil {
			break
		}
		select {
		case <-activate.Done():
			return agent.NativeBinding{}, e
		case <-time.After(150 * time.Millisecond):
		}
	}
	var x struct{ Data nativeSession }
	in := map[string]any{"title": "JJRemote private conversation", "location": map[string]string{"directory": cwd}, "agent": agentName, "model": a.nativeModel(), "permissions": []rule{denyAll}}
	if e = s.json(ctx, "POST", "/api/session", in, &x); e != nil {
		return agent.NativeBinding{}, e
	}
	n, e := a.native(ctx, s, x.Data.ID, cwd)
	if e != nil {
		return agent.NativeBinding{}, e
	}
	return a.binding(n, cwd), nil
}
func (a *Adapter) Attach(ctx context.Context, id, cwd string) (agent.NativeBinding, error) {
	if e := privateDir(cwd); e != nil {
		return agent.NativeBinding{}, e
	}
	s, e := a.get(ctx)
	if e != nil {
		return agent.NativeBinding{}, e
	}
	n, e := a.native(ctx, s, id, cwd)
	if e != nil {
		return agent.NativeBinding{}, e
	}
	if e = a.awaitWorkspace(ctx, s, cwd); e != nil {
		return agent.NativeBinding{}, e
	}
	return a.binding(n, cwd), nil
}
func (a *Adapter) ready(ctx context.Context, b agent.NativeBinding) (*server, error) {
	if b.Engine != a.Engine() || b.ProfileRef != profileRef || b.CLIVersion != Version || !validSession(b.ThreadID) {
		return nil, agent.ErrIdentity
	}
	if e := privateDir(b.Cwd); e != nil {
		return nil, e
	}
	s, e := a.get(ctx)
	if e != nil {
		return nil, e
	}
	if _, e = a.native(ctx, s, b.ThreadID, b.Cwd); e != nil {
		return nil, e
	}
	if e = a.awaitWorkspace(ctx, s, b.Cwd); e != nil {
		return nil, e
	}
	return s, nil
}
func (a *Adapter) Ready(ctx context.Context, b agent.NativeBinding) error {
	_, e := a.ready(ctx, b)
	return e
}

type event struct {
	Kind    string `json:"type"`
	ID      string
	Durable *struct {
		AggregateID string
		Seq         int64
	}
	Location *location
	Data     json.RawMessage
}
type stream struct {
	body   io.ReadCloser
	cancel context.CancelFunc
	scan   *bufio.Scanner
	count  int
}

func (s *stream) close() { s.cancel(); s.body.Close() }
func (s *stream) next() (event, error) {
	var data []byte
	for s.scan.Scan() {
		line := s.scan.Text()
		if k, v, ok := strings.Cut(line, ":"); ok && k == "data" {
			if len(data)+len(v) > 256<<10 {
				return event{}, agent.ErrUnsupported
			}
			data = append(data, strings.TrimPrefix(v, " ")...)
			data = append(data, '\n')
			continue
		}
		if line != "" || len(data) == 0 {
			continue
		}
		s.count++
		var e event
		if s.count > 50000 || json.Unmarshal(data, &e) != nil || e.Kind == "" {
			return e, agent.ErrUnsupported
		}
		return e, nil
	}
	return event{}, io.EOF
}
func (s *server) subscribe(ctx context.Context) (*stream, error) {
	sub, cancel := context.WithCancel(ctx)
	timeout := time.AfterFunc(8*time.Second, cancel)
	r, e := s.request(sub, "GET", "/api/event", nil, true)
	if e != nil {
		timeout.Stop()
		cancel()
		return nil, e
	}
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.StatusCode != 200 || mt != "text/event-stream" {
		timeout.Stop()
		cancel()
		r.Body.Close()
		return nil, agent.ErrUnsupported
	}
	scan := bufio.NewScanner(r.Body)
	scan.Buffer(make([]byte, 16<<10), 256<<10)
	st := &stream{body: r.Body, cancel: cancel, scan: scan}
	first, e := st.next()
	if !timeout.Stop() || e != nil || first.Kind != "server.connected" {
		st.close()
		return nil, errors.New("OpenCode SSE handshake failed")
	}
	return st, nil
}

func (a *Adapter) awaitWorkspace(ctx context.Context, s *server, cwd string) error {
	check, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	for {
		e := a.probeWorkspace(check, s, cwd)
		if e == nil {
			return nil
		}
		select {
		case <-check.Done():
			return e
		case <-time.After(150 * time.Millisecond):
		}
	}
}
