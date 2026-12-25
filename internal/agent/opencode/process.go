package opencode

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jiejhong/JJRemote/internal/agent"
)

const Version = "2.0.29"
const profileRef = "jjremote-opencode"
const agentName = "jjremote-chat"
const providerName = "jjremote-local"
const providerPackage = "@opencode/ai/providers/openai-compatible"

type Adapter struct {
	bin, profile, provider, model string
	mu                            sync.Mutex
	server                        *server
	closed                        bool
	active                        map[string]string
}
type server struct {
	origin, password string
	client           *http.Client
	done             chan struct{}
	release          func()
}

func New(bin, profile, provider, model string) (*Adapter, error) {
	u, e := url.Parse(provider)
	if e != nil || u.Scheme != "http" || u.User != nil || !net.ParseIP(u.Hostname()).IsLoopback() || u.Port() == "" || u.Path != "/v1" || u.RawQuery != "" || u.Fragment != "" || !idRE.MatchString(model) {
		return nil, agent.ErrUnsupported
	}
	if !filepath.IsAbs(bin) || !filepath.IsAbs(profile) {
		return nil, agent.ErrIdentity
	}
	if f, e := os.Stat(bin); e != nil || !f.Mode().IsRegular() {
		return nil, agent.ErrUnavailable
	}
	a := &Adapter{bin: bin, profile: profile, provider: provider, model: model, active: map[string]string{}}
	for _, d := range []string{"", "home", "home/config", "home/data", "home/state", "home/cache", "tmp"} {
		if e := privateDir(filepath.Join(profile, filepath.FromSlash(d))); e != nil {
			return nil, e
		}
	}
	if e := checkProfile(profile); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Env = a.env("", "")
	cmd.Dir = profile
	out, e := cmd.Output()
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	if strings.TrimSpace(string(out)) != "opencode v"+Version {
		return nil, agent.ErrUnsupported
	}
	return a, nil
}
func (a *Adapter) Engine() string { return "opencode" }
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
func privateDir(p string) error {
	if e := os.MkdirAll(p, 0700); e != nil {
		return e
	}
	f, e := os.Lstat(p)
	if e != nil || !f.IsDir() || (runtime.GOOS != "windows" && f.Mode().Perm()&0077 != 0) {
		return agent.ErrIdentity
	}
	v, e := filepath.EvalSymlinks(p)
	if e != nil || !samePath(v, p) {
		return agent.ErrIdentity
	}
	return nil
}
func (a *Adapter) env(password, config string) []string {
	var env []string
	for _, k := range []string{"PATH", "SystemRoot", "WINDIR", "SystemDrive", "COMSPEC", "PATHEXT", "LANG", "LC_ALL"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	home := filepath.Join(a.profile, "home")
	tmp := filepath.Join(a.profile, "tmp")
	return append(env, "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+filepath.Join(home, "config"), "XDG_DATA_HOME="+filepath.Join(home, "data"), "XDG_STATE_HOME="+filepath.Join(home, "state"), "XDG_CACHE_HOME="+filepath.Join(home, "cache"), "APPDATA="+filepath.Join(home, "config"), "LOCALAPPDATA="+filepath.Join(home, "data"), "TEMP="+tmp, "TMP="+tmp, "TMPDIR="+tmp, "NO_PROXY=127.0.0.1,localhost", "OPENCODE_PASSWORD="+password, "OPENCODE_CONFIG_CONTENT="+config, "OPENCODE_DISABLE_MODELS_FETCH=1", "OPENCODE_CONFIG_PROJECT_DISABLE=1", "OPENCODE_DISABLE_FFF=1", "OPENCODE_FILEWATCHER_DISABLE=1")
}
func (a *Adapter) config() string {
	config := map[string]any{
		"model": providerName + "/" + a.model, "default_agent": agentName, "snapshots": false,
		"policies":  []rule{{"provider.use", "*", "deny"}, {"provider.use", providerName, "allow"}},
		"agents":    map[string]any{agentName: map[string]any{"mode": "primary", "system": "Reply in plain text only. Do not use tools.", "permissions": []rule{denyAll}}},
		"providers": map[string]any{providerName: map[string]any{"name": "JJRemote explicit local provider", "package": providerPackage, "settings": map[string]string{"baseURL": a.provider}, "models": map[string]any{a.model: map[string]any{"name": a.model, "capabilities": map[string]any{"tools": true, "input": []string{"text"}, "output": []string{"text"}}, "limit": map[string]int{"context": 32768, "output": 1024}}}}},
	}
	v, _ := json.Marshal(config)
	return string(v)
}

// This profile is managed by JJRemote. The pinned native process creates an
// empty home/config/opencode directory. Do not let supplied configuration or
// plugin code execute during server activation. Native state stays in data.
func checkProfile(profile string) error {
	return filepath.WalkDir(profile, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return agent.ErrIdentity
		}
		rel, e := filepath.Rel(profile, p)
		if e != nil {
			return agent.ErrIdentity
		}
		rel = filepath.ToSlash(rel)
		if rel == "." || rel == "home" || rel == "tmp" || rel == "home/config" || rel == "home/config/opencode" {
			if !d.IsDir() {
				return agent.ErrIdentity
			}
			return nil
		}
		if !strings.Contains(rel, "/") {
			return agent.ErrIdentity
		}
		if strings.HasPrefix(rel, "home/config/") {
			return agent.ErrIdentity
		}
		if strings.HasPrefix(rel, "home/") && rel != "home/data" && !strings.HasPrefix(rel, "home/data/") && rel != "home/state" && !strings.HasPrefix(rel, "home/state/") && rel != "home/cache" && !strings.HasPrefix(rel, "home/cache/") {
			return agent.ErrIdentity
		}
		return nil
	})
}
func (a *Adapter) get(ctx context.Context) (*server, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil, agent.ErrUnavailable
	}
	if a.server != nil {
		select {
		case <-a.server.done:
			a.server.release()
			a.server.client.CloseIdleConnections()
			a.server = nil
		default:
			return a.server, nil
		}
	}
	if e := checkProfile(a.profile); e != nil {
		return nil, e
	}
	var random [32]byte
	if _, e := rand.Read(random[:]); e != nil {
		return nil, e
	}
	password := base64.RawURLEncoding.EncodeToString(random[:])
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	s := &server{origin: fmt.Sprintf("http://127.0.0.1:%d", port), password: password, done: make(chan struct{}), client: &http.Client{Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, ResponseHeaderTimeout: 8 * time.Second}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	cmd := exec.Command(a.bin, "serve", "--hostname", "127.0.0.1", "--port", fmt.Sprint(port))
	cmd.Dir = a.profile
	cmd.Env = a.env(password, a.config())
	if e = prepareChild(cmd); e != nil {
		return nil, e
	}
	defer abortChild(cmd)
	if e = cmd.Start(); e != nil {
		return nil, agent.ErrUnavailable
	}
	s.release, e = ownChild(cmd)
	if e != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, e
	}
	go func() { _ = cmd.Wait(); close(s.done) }()
	ready, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			s.release()
			return nil, agent.ErrUnavailable
		case <-ready.Done():
			s.release()
			<-s.done
			return nil, agent.ErrUnavailable
		case <-tick.C:
			if s.probe(ready) == nil {
				a.server = s
				return s, nil
			}
		}
	}
}
func (a *Adapter) Close() {
	a.mu.Lock()
	a.closed = true
	s := a.server
	a.server = nil
	a.mu.Unlock()
	if s != nil {
		s.client.CloseIdleConnections()
		s.release()
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
		}
	}
}

// CloseVerified confirms the owned server process, not any external client.
func (a *Adapter) CloseVerified() error {
	a.mu.Lock()
	s := a.server
	a.mu.Unlock()
	a.Close()
	if s != nil {
		select {
		case <-s.done:
			return nil
		default:
			return agent.ErrUncertain
		}
	}
	return nil
}
