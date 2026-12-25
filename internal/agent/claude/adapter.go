package claude

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/jiejhong/JJRemote/internal/agent"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Version = "2.1.353"
const profileRef = "jjremote-claude"

var uuidRE = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var modelRE = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]{0,100}$")

type Adapter struct {
	bin, profile, provider, model string
	mu                            sync.Mutex
	active                        map[string]*run
	closed                        bool
}
type run struct {
	turn        string
	cancel      context.CancelFunc
	interrupted bool
	stdin       io.WriteCloser
	writeMu     sync.Mutex
}
type meta struct{ ID, Cwd, Provider, Model string }
type receipt struct {
	Client, Turn, Result, Status string
	InterruptAck                 bool
}

func New(bin, profile, provider, model string) (*Adapter, error) {
	u, e := url.Parse(provider)
	if e != nil || u.Scheme != "http" || u.User != nil || !net.ParseIP(u.Hostname()).IsLoopback() || u.Port() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !modelRE.MatchString(model) {
		return nil, agent.ErrUnsupported
	}
	if !filepath.IsAbs(bin) || !filepath.IsAbs(profile) {
		return nil, agent.ErrIdentity
	}
	if f, e := os.Stat(bin); e != nil || !f.Mode().IsRegular() {
		return nil, agent.ErrUnavailable
	}
	if e = privateDir(profile); e != nil {
		return nil, e
	}
	a := &Adapter{bin: bin, profile: profile, provider: provider, model: model, active: map[string]*run{}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Env = cleanEnv(profile, provider)
	cmd.Dir = profile
	out, e := cmd.Output()
	if e != nil || strings.TrimSpace(string(out)) != Version+" (Claude Code)" {
		return nil, agent.ErrUnsupported
	}
	return a, nil
}
func (a *Adapter) Engine() string { return "claude" }
func samePath(x, y string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(x), filepath.Clean(y))
	}
	return filepath.Clean(x) == filepath.Clean(y)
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
func safeFile(p string) error {
	f, e := os.Lstat(p)
	if e != nil {
		return e
	}
	if !f.Mode().IsRegular() || f.Size() > 64<<20 {
		return agent.ErrIdentity
	}
	v, e := filepath.EvalSymlinks(p)
	if e != nil || !samePath(v, p) {
		return agent.ErrIdentity
	}
	return nil
}
func writeNew(p string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	if _, e = f.Write(b); e != nil {
		return e
	}
	return f.Sync()
}
func read(p string, v any) error {
	if e := safeFile(p); e != nil {
		return e
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}
func cleanEnv(p, provider string) []string {
	env := []string{}
	for _, k := range []string{"PATH", "SystemRoot", "WINDIR", "SystemDrive", "COMSPEC", "PATHEXT", "LANG", "LC_ALL"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	home := filepath.Join(p, "home")
	state := filepath.Join(p, "native")
	return append(env, "HOME="+home, "USERPROFILE="+home, "APPDATA="+home, "LOCALAPPDATA="+home, "XDG_CONFIG_HOME="+home, "CLAUDE_CONFIG_DIR="+state, "ANTHROPIC_API_KEY=jjremote-loopback-only", "ANTHROPIC_BASE_URL="+provider, "CLAUDE_CODE_DISABLE_FEATURE_FLAGS=1", "DISABLE_TELEMETRY=1", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "NO_PROXY=127.0.0.1,localhost")
}
func uuid(b []byte) string {
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
func turnID(sid, rid string) string {
	h := sha256.Sum256([]byte(sid + "\x00" + rid))
	return uuid(h[:16])
}
func (a *Adapter) base(id string) string { return filepath.Join(a.profile, id) }
func (a *Adapter) binding(id, cwd string) agent.NativeBinding {
	return agent.NativeBinding{Engine: a.Engine(), ThreadID: id, Cwd: cwd, ProfileRef: profileRef, CLIVersion: Version}
}
func (a *Adapter) Create(_ context.Context, cwd string) (agent.NativeBinding, error) {
	if e := privateDir(cwd); e != nil {
		return agent.NativeBinding{}, e
	}
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return agent.NativeBinding{}, e
	}
	id := uuid(b[:])
	p := a.base(id)
	for _, d := range []string{p, filepath.Join(p, "home"), filepath.Join(p, "native"), filepath.Join(p, "receipts")} {
		if e := privateDir(d); e != nil {
			return agent.NativeBinding{}, e
		}
	}
	if e := writeNew(filepath.Join(p, "binding.json"), meta{id, cwd, a.provider, a.model}); e != nil {
		return agent.NativeBinding{}, e
	}
	return a.binding(id, cwd), nil
}
func (a *Adapter) validate(b agent.NativeBinding) error {
	if !uuidRE.MatchString(b.ThreadID) || b.Engine != a.Engine() || b.ProfileRef != profileRef || b.CLIVersion != Version {
		return agent.ErrIdentity
	}
	p := a.base(b.ThreadID)
	if st, e := os.Lstat(p); e != nil || !st.IsDir() {
		return agent.ErrIdentity
	}
	for _, d := range []string{p, filepath.Join(p, "home"), filepath.Join(p, "native"), filepath.Join(p, "receipts")} {
		if st, e := os.Lstat(d); e != nil || !st.IsDir() {
			return agent.ErrIdentity
		}
		if e := privateDir(d); e != nil {
			return e
		}
	}
	var m meta
	if e := read(filepath.Join(p, "binding.json"), &m); e != nil || m.ID != b.ThreadID || !samePath(m.Cwd, b.Cwd) || m.Provider != a.provider || m.Model != a.model {
		return agent.ErrIdentity
	}
	if e := privateDir(b.Cwd); e != nil {
		return e
	}
	return nil
}
func (a *Adapter) Attach(_ context.Context, id, cwd string) (agent.NativeBinding, error) {
	b := a.binding(id, cwd)
	if e := a.validate(b); e != nil {
		return agent.NativeBinding{}, e
	}
	items, e := a.items(b)
	if e != nil || len(items) == 0 {
		return agent.NativeBinding{}, agent.ErrIdentity
	}
	return b, nil
}
func (a *Adapter) Ready(_ context.Context, b agent.NativeBinding) error {
	if e := a.validate(b); e != nil {
		return e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active[b.ThreadID] != nil {
		return agent.ErrBusy
	}
	_, e := a.items(b)
	return e
}

type message struct {
	Role       string
	Content    json.RawMessage
	StopReason string `json:"stop_reason"`
}
type line struct {
	Type, UUID, SessionID, Cwd string
	Message                    message
}
type part struct{ Type, Text string }

func plain(m message) (string, bool) {
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		return s, true
	}
	var p []part
	if json.Unmarshal(m.Content, &p) != nil {
		return "", false
	}
	for _, v := range p {
		if v.Type != "text" {
			return "", false
		}
		s += v.Text
	}
	return s, true
}
func (a *Adapter) items(b agent.NativeBinding) ([]agent.Item, error) {
	if e := a.validate(b); e != nil {
		return nil, e
	}
	root := filepath.Join(a.base(b.ThreadID), "native", "projects")
	var p string
	// Locate only exact UUID inside this single managed session tree.
	dirs, e := os.ReadDir(root)
	if os.IsNotExist(e) {
		return []agent.Item{}, nil
	}
	if e != nil {
		return nil, e
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		f := filepath.Join(root, d.Name(), b.ThreadID+".jsonl")
		if _, e := os.Lstat(f); e == nil {
			if p != "" || safeFile(f) != nil {
				return nil, agent.ErrIdentity
			}
			p = f
		}
	}
	if p == "" {
		return []agent.Item{}, nil
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	s := bufio.NewScanner(io.LimitReader(f, 64<<20))
	s.Buffer(make([]byte, 65536), 8<<20)
	out := []agent.Item{}
	turn := ""
	seen := map[string]bool{}
	for s.Scan() {
		var l line
		if json.Unmarshal(s.Bytes(), &l) != nil {
			return nil, agent.ErrUncertain
		}
		if l.Type != "user" && l.Type != "assistant" {
			continue
		}
		if l.SessionID != b.ThreadID || !samePath(l.Cwd, b.Cwd) || !uuidRE.MatchString(l.UUID) || seen[l.UUID] {
			return nil, agent.ErrIdentity
		}
		seen[l.UUID] = true
		txt, ok := plain(l.Message)
		if !ok {
			return nil, agent.ErrUncertain
		}
		if l.Type == "user" {
			turn = l.UUID
			var rec receipt
			_ = read(filepath.Join(a.base(b.ThreadID), "receipts", turn+".start"), &rec)
			out = append(out, agent.Item{ID: l.UUID, TurnID: turn, Type: "userMessage", ClientID: rec.Client, Text: txt})
		} else if turn != "" {
			out = append(out, agent.Item{ID: l.UUID, TurnID: turn, Type: "agentMessage", Text: txt})
		} else {
			return nil, agent.ErrIdentity
		}
	}
	return out, s.Err()
}
func (a *Adapter) History(_ context.Context, b agent.NativeBinding, cursor, turn string) (agent.HistoryPage, error) {
	items, e := a.items(b)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	filtered := []agent.Item{}
	for _, i := range items {
		if turn == "" || i.TurnID == turn {
			filtered = append(filtered, i)
		}
	}
	end := len(filtered)
	if cursor != "" {
		end, e = strconv.Atoi(cursor)
		if e != nil || end < 0 || end > len(filtered) {
			return agent.HistoryPage{}, agent.ErrIdentity
		}
	}
	start := end - 80
	if start < 0 {
		start = 0
	}
	p := agent.HistoryPage{Items: filtered[start:end]}
	if start > 0 {
		p.NextCursor = strconv.Itoa(start)
	}
	return p, nil
}
func (a *Adapter) Turns(_ context.Context, b agent.NativeBinding) ([]agent.Turn, error) {
	items, e := a.items(b)
	if e != nil {
		return nil, e
	}
	out := []agent.Turn{}
	for _, i := range items {
		if i.Type == "userMessage" {
			var rec receipt
			status := "uncertain"
			if read(filepath.Join(a.base(b.ThreadID), "receipts", i.TurnID+".done"), &rec) == nil && rec.Turn == i.TurnID {
				status = rec.Status
			}
			out = append(out, agent.Turn{ID: i.TurnID, Status: status})
		}
	}
	return out, nil
}
func (a *Adapter) Start(ctx context.Context, b agent.NativeBinding, rid, input string) (string, <-chan agent.Event, func(), error) {
	if e := a.validate(b); e != nil {
		return "", nil, nil, e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return "", nil, nil, agent.ErrUnavailable
	}
	if a.active[b.ThreadID] != nil {
		return "", nil, nil, agent.ErrBusy
	}
	items, e := a.items(b)
	if e != nil {
		return "", nil, nil, e
	}
	if entries, err := os.ReadDir(filepath.Join(a.base(b.ThreadID), "receipts")); err != nil || (len(items) == 0 && len(entries) != 0) {
		return "", nil, nil, agent.ErrUncertain
	}
	if e = checkProfile(a.base(b.ThreadID)); e != nil {
		return "", nil, nil, e
	}
	p := a.base(b.ThreadID)
	turn := turnID(b.ThreadID, rid)
	rec := receipt{Client: rid, Turn: turn}
	// Preserve a durable dispatch intent before any child can consume input.
	if e = writeNew(filepath.Join(p, "receipts", turn+".start"), rec); e != nil {
		return turn, nil, nil, agent.ErrUncertain
	}
	// Explicit immutable CLI policy constructed by Gateway. Never load workspace or personal settings.
	settings := `{"crossSessionInbound":"refuse","permissions":{"deny":["*"]}}`
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--replay-user-messages", "--model", a.model, "--tools", "", "--setting-sources", "", "--settings", settings, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--permission-mode", "dontAsk", "--disable-slash-commands"}
	if len(items) == 0 {
		args = append(args, "--session-id", b.ThreadID)
	} else {
		args = append(args, "--resume", b.ThreadID)
	}
	cctx, cancel := context.WithCancel(ctx)
	r := &run{turn: turn, cancel: cancel}
	cmd := exec.CommandContext(cctx, a.bin, args...)
	cmd.Dir = b.Cwd
	cmd.Env = cleanEnv(p, a.provider)
	stdin, e := cmd.StdinPipe()
	if e != nil {
		cancel()
		return turn, nil, nil, agent.ErrUncertain
	}
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		cancel()
		return turn, nil, nil, agent.ErrUncertain
	}
	if e = prepareChild(cmd); e != nil {
		cancel()
		return turn, nil, nil, agent.ErrUncertain
	}
	defer abortChild(cmd)
	if e = cmd.Start(); e != nil {
		cancel()
		return turn, nil, nil, agent.ErrUncertain
	}
	release, e := ownChild(cmd)
	if e != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		cancel()
		return turn, nil, nil, agent.ErrUncertain
	}
	r.stdin = stdin
	a.active[b.ThreadID] = r
	events := make(chan agent.Event, 64)
	go func() {
		defer close(events)
		defer cancel()
		defer release()
		defer func() { a.mu.Lock(); delete(a.active, b.ThreadID); a.mu.Unlock() }()
		send := func(k, d, rep, st string) bool {
			select {
			case events <- agent.Event{ThreadID: b.ThreadID, TurnID: turn, Kind: k, Delta: d, Reply: rep, Status: st, ItemType: "agentMessage"}:
				return true
			case <-ctx.Done():
				return false
			}
		}
		frame := map[string]any{"type": "user", "uuid": turn, "session_id": b.ThreadID, "message": map[string]string{"role": "user", "content": input}}
		r.writeMu.Lock()
		e := json.NewEncoder(stdin).Encode(frame)
		r.writeMu.Unlock()
		if e != nil {
			stdin.Close()
			cancel()
			_ = cmd.Wait()
			return
		}
		defer stdin.Close()
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 65536), 8<<20)
		echo, init := false, false
		interruptAck := false
		result := ""
		status := ""
		valid := true
		for scanner.Scan() {
			var v struct {
				Type, Subtype, UUID, SessionID, Result string
				Session                                string `json:"session_id"`
				Tools                                  []json.RawMessage
				MCPServers                             []json.RawMessage `json:"mcp_servers"`
				IsError                                bool              `json:"is_error"`
				Response                               struct {
					Subtype   string
					RequestID string `json:"request_id"`
				}
				Message message
				Event   struct {
					Type  string
					Delta struct{ Type, Text string }
				}
			}
			if json.Unmarshal(scanner.Bytes(), &v) != nil || (v.Session != b.ThreadID && v.Type != "control_response") {
				valid = false
				cancel()
				break
			}
			switch v.Type {
			case "system":
				if v.Subtype == "init" {
					if len(v.Tools) != 0 || len(v.MCPServers) != 0 {
						valid = false
						cancel()
						break
					}
					init = true
				}
			case "user":
				t, ok := plain(v.Message)
				if !init || echo || !ok || v.UUID != turn || t != input {
					valid = false
					cancel()
					break
				}
				echo = true
			case "stream_event":
				if v.Event.Type == "content_block_delta" && v.Event.Delta.Type == "text_delta" && echo {
					if !send("delta", v.Event.Delta.Text, "", "") {
						cancel()
					}
				}
			case "assistant":
				if !echo {
					valid = false
					cancel()
					break
				}
				t, ok := plain(v.Message)
				if !ok {
					valid = false
					cancel()
					break
				}
				send("item", "", t, "")
			case "result":
				if !echo || result != "" || !uuidRE.MatchString(v.UUID) {
					valid = false
					cancel()
					break
				}
				result = v.UUID
				r.writeMu.Lock()
				stdin.Close()
				r.writeMu.Unlock()
				if !v.IsError && v.Subtype == "success" {
					status = "completed"
				} else {
					status = "failed"
				}
			case "control_response":
				if v.Response.Subtype == "success" && v.Response.RequestID == turn {
					interruptAck = true
					r.writeMu.Lock()
					stdin.Close()
					r.writeMu.Unlock()
				} else {
					valid = false
					cancel()
				}
			case "control_request":
				valid = false
				cancel()
			}
		}
		err := cmd.Wait()
		a.mu.Lock()
		interrupted := r.interrupted
		a.mu.Unlock()
		if interrupted && echo && interruptAck && result == "" && valid {
			status = "interrupted"
		} else if !valid || err != nil || scanner.Err() != nil || !echo || result == "" {
			return
		}
		rec.Result = result
		rec.InterruptAck = interruptAck
		rec.Status = status
		if writeNew(filepath.Join(p, "receipts", turn+".done"), rec) != nil {
			return
		}
		send("completed", "", "", status)
	}()
	return turn, events, cancel, nil
}
func (a *Adapter) Interrupt(_ context.Context, b agent.NativeBinding, turn string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.active[b.ThreadID]
	if r == nil || r.turn != turn {
		return agent.ErrIdentity
	}
	if r.interrupted {
		return nil
	}
	r.interrupted = true
	r.writeMu.Lock()
	e := json.NewEncoder(r.stdin).Encode(map[string]any{"type": "control_request", "request_id": turn, "request": map[string]string{"subtype": "interrupt"}})
	r.writeMu.Unlock()
	if e != nil {
		r.cancel()
	}
	go func() { time.Sleep(3 * time.Second); r.cancel() }()
	return nil
}
func (a *Adapter) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	for _, r := range a.active {
		r.cancel()
	}
}

// CloseVerified waits for all owned native CLI subprocesses to finish.
func (a *Adapter) CloseVerified() error {
	a.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		n := len(a.active)
		a.mu.Unlock()
		if n == 0 {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return agent.ErrUncertain
}

// Managed native profile may contain CLI-generated state, but not executable configuration,
// auth or symlinks. This is a capability boundary, not an OS sandbox.
func checkProfile(root string) error {
	return filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return agent.ErrIdentity
		}
		v, e := filepath.EvalSymlinks(p)
		if e != nil || !samePath(v, p) {
			return agent.ErrIdentity
		}
		switch strings.ToLower(d.Name()) {
		case "settings.json", "settings.local.json", ".credentials.json", ".mcp.json", "mcp.json", "hooks", "agents", "skills", "commands":
			return agent.ErrIdentity
		}
		return nil
	})
}
