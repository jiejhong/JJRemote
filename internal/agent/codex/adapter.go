// Package codex implements the native App Server v2 JSONL protocol, pinned to
// tested CLI 0.179/0.180. The caller selects a dedicated JJRemote profile.
package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jiejhong/JJRemote/internal/agent"
)

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ValidThreadID(s string) bool {
	return uuidRE.MatchString(s) && s != "00000000-0000-0000-0000-000000000000"
}

type Adapter struct {
	bin, profile, version string
	mu                    sync.Mutex
	client                *rpc
	loaded                map[string]string
	fresh                 map[string]bool
	closed                bool
}

func New(bin, profile string) (*Adapter, error) {
	if !filepath.IsAbs(bin) || !filepath.IsAbs(profile) {
		return nil, agent.ErrIdentity
	}
	f, e := os.Stat(bin)
	if e != nil || !f.Mode().IsRegular() {
		return nil, agent.ErrUnavailable
	}
	if e = os.MkdirAll(profile, 0700); e != nil {
		return nil, e
	}
	f, e = os.Lstat(profile)
	if e != nil || !f.IsDir() || (runtime.GOOS != "windows" && f.Mode().Perm()&0077 != 0) {
		return nil, agent.ErrIdentity
	}
	if canonical, e := filepath.EvalSymlinks(profile); e != nil || !samePath(canonical, profile) {
		return nil, agent.ErrIdentity
	}
	a := &Adapter{bin: bin, profile: profile, loaded: map[string]string{}, fresh: map[string]bool{}}
	for _, d := range []string{"home", "tmp", "home/config", "home/data", "home/cache"} {
		if e = privateProfileDir(filepath.Join(profile, filepath.FromSlash(d))); e != nil {
			return nil, e
		}
	}
	if e = checkProfileConfig(profile); e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), rpcTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, bin, "--version")
	c.Env = a.env()
	c.Dir = profile
	out, e := c.Output()
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	v := strings.TrimSpace(string(out))
	if v != "codex-cli 0.179.0" && v != "codex-cli 0.180.0" {
		return nil, agent.ErrUnsupported
	}
	a.version = strings.TrimPrefix(v, "codex-cli ")
	return a, nil
}

const rpcTimeout = 12000000000    // 12s
func (a *Adapter) Engine() string { return "codex" }
func (a *Adapter) env() []string {
	// Do not inherit any model credentials, proxy, personal profile or MCP env.
	var out []string
	for _, k := range []string{"PATH", "SystemRoot", "WINDIR", "SystemDrive", "COMSPEC", "PATHEXT", "LANG", "LC_ALL"} {
		if v, ok := os.LookupEnv(k); ok {
			out = append(out, k+"="+v)
		}
	}
	home := filepath.Join(a.profile, "home")
	tmp := filepath.Join(a.profile, "tmp")
	out = append(out, "HOME="+home, "USERPROFILE="+home, "CODEX_HOME="+a.profile, "XDG_CONFIG_HOME="+filepath.Join(home, "config"), "XDG_DATA_HOME="+filepath.Join(home, "data"), "XDG_CACHE_HOME="+filepath.Join(home, "cache"), "APPDATA="+filepath.Join(home, "config"), "LOCALAPPDATA="+filepath.Join(home, "data"), "TEMP="+tmp, "TMP="+tmp, "TMPDIR="+tmp, "NO_PROXY=127.0.0.1,localhost")
	return out
}
func (a *Adapter) get(ctx context.Context) (*rpc, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return nil, agent.ErrUnavailable
	}
	if a.client != nil {
		select {
		case <-a.client.done:
			a.client = nil
			a.loaded = map[string]string{}
			a.fresh = map[string]bool{}
		default:
			return a.client, nil
		}
	}
	if e := checkProfileConfig(a.profile); e != nil {
		return nil, e
	}
	cmd := exec.Command(a.bin, "app-server", "--stdio", "-c", "approval_policy=\"never\"", "-c", "sandbox_mode=\"read-only\"", "-c", "web_search=\"disabled\"", "-c", "cli_auth_credentials_store=\"file\"", "-c", "check_for_update_on_startup=false", "-c", "analytics.enabled=false")
	cmd.Env = a.env()
	cmd.Dir = a.profile
	r, e := startRPC(cmd)
	if e != nil {
		return nil, agent.ErrUnavailable
	}
	var init json.RawMessage
	if e = r.call(ctx, "initialize", map[string]any{"clientInfo": map[string]string{"name": "jjremote", "version": "0.2.0"}, "capabilities": map[string]bool{"experimentalApi": true}}, &init); e != nil {
		r.close()
		return nil, agent.ErrUnavailable
	}
	if e = r.write(map[string]string{"method": "initialized"}); e != nil {
		r.close()
		return nil, agent.ErrUnavailable
	}
	a.client = r
	return r, nil
}
func (a *Adapter) Close() {
	a.mu.Lock()
	a.closed = true
	r := a.client
	a.mu.Unlock()
	if r != nil {
		r.close()
		select {
		case <-r.exited:
		case <-time.After(5 * time.Second):
		}
	}
}

// CloseVerified reports whether this adapter's own App Server process exited.
func (a *Adapter) CloseVerified() error {
	a.Close()
	a.mu.Lock()
	r := a.client
	a.mu.Unlock()
	if r != nil {
		select {
		case <-r.exited:
			return nil
		default:
			return agent.ErrUncertain
		}
	}
	return nil
}
func samePath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func contained(root, path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	actual, e := filepath.EvalSymlinks(path)
	if e != nil {
		return false
	}
	rel, e := filepath.Rel(root, actual)
	return e == nil && filepath.IsLocal(rel)
}

type nativeThread struct {
	ID           string            `json:"id"`
	Cwd          string            `json:"cwd"`
	HistoryMode  string            `json:"historyMode"`
	Ephemeral    bool              `json:"ephemeral"`
	Environments []json.RawMessage `json:"environments"`
	Status       struct {
		Type string `json:"type"`
	} `json:"status"`
}
type threadResponse struct {
	Thread             nativeThread `json:"thread"`
	Cwd                string       `json:"cwd"`
	ApprovalPolicy     string       `json:"approvalPolicy"`
	InstructionSources []string     `json:"instructionSources"`
	Sandbox            struct {
		Type          string `json:"type"`
		NetworkAccess *bool  `json:"networkAccess"`
	} `json:"sandbox"`
}

func (a *Adapter) validate(t nativeThread, id, cwd string) error {
	if !ValidThreadID(t.ID) || (id != "" && t.ID != id) || !samePath(t.Cwd, cwd) || t.Ephemeral || t.HistoryMode != "paginated" {
		return agent.ErrIdentity
	}
	return nil
}
func (a *Adapter) policy(t threadResponse, id, cwd string) error {
	if e := a.validate(t.Thread, id, cwd); e != nil {
		return e
	}
	for _, source := range t.InstructionSources {
		if !contained(cwd, source) && !contained(a.profile, source) {
			return agent.ErrIdentity
		}
	}
	if !samePath(t.Cwd, cwd) || t.ApprovalPolicy != "never" || t.Sandbox.Type != "readOnly" || t.Sandbox.NetworkAccess == nil || *t.Sandbox.NetworkAccess {
		return agent.ErrIdentity
	}
	return nil
}
func (a *Adapter) binding(t nativeThread) agent.NativeBinding {
	return agent.NativeBinding{Engine: "codex", ThreadID: t.ID, Cwd: t.Cwd, ProfileRef: "jjremote-codex", CLIVersion: a.version}
}
func (a *Adapter) Create(ctx context.Context, cwd string) (agent.NativeBinding, error) {
	r, e := a.get(ctx)
	if e != nil {
		return agent.NativeBinding{}, e
	}
	var x threadResponse
	e = r.call(ctx, "thread/start", map[string]any{"cwd": cwd, "approvalPolicy": "never", "sandbox": "read-only", "ephemeral": false, "historyMode": "paginated", "environments": []any{}}, &x)
	if e != nil {
		return agent.NativeBinding{}, agent.ErrUnavailable
	}
	if e = a.policy(x, "", cwd); e != nil {
		return agent.NativeBinding{}, e
	}
	a.mu.Lock()
	a.loaded[x.Thread.ID] = cwd
	a.fresh[x.Thread.ID] = true
	a.mu.Unlock()
	return a.binding(x.Thread), nil
}
func (a *Adapter) Attach(ctx context.Context, id, cwd string) (agent.NativeBinding, error) {
	if !ValidThreadID(id) {
		return agent.NativeBinding{}, agent.ErrIdentity
	}
	r, e := a.get(ctx)
	if e != nil {
		return agent.NativeBinding{}, e
	}
	// Metadata-only read before resume: never hydrate a foreign workspace.
	var x struct {
		Thread nativeThread `json:"thread"`
	}
	if e = r.call(ctx, "thread/read", map[string]any{"threadId": id, "includeTurns": false}, &x); e != nil {
		return agent.NativeBinding{}, agent.ErrIdentity
	}
	if e = a.validate(x.Thread, id, cwd); e != nil {
		return agent.NativeBinding{}, e
	}
	if x.Thread.Status.Type == "active" {
		return agent.NativeBinding{}, agent.ErrBusy
	}
	var resumed threadResponse
	// No cwd or policy override when resuming; verify the persisted identity.
	if e = r.call(ctx, "thread/resume", map[string]any{"threadId": id, "excludeTurns": true}, &resumed); e != nil {
		return agent.NativeBinding{}, agent.ErrUnavailable
	}
	if e = a.policy(resumed, id, cwd); e != nil {
		return agent.NativeBinding{}, e
	}
	a.mu.Lock()
	a.loaded[id] = cwd
	delete(a.fresh, id)
	a.mu.Unlock()
	return a.binding(resumed.Thread), nil
}
func (a *Adapter) ensure(ctx context.Context, b agent.NativeBinding) (*rpc, error) {
	if b.Engine != "codex" || b.ProfileRef != "jjremote-codex" || b.CLIVersion != a.version || !ValidThreadID(b.ThreadID) {
		return nil, agent.ErrIdentity
	}
	r, e := a.get(ctx)
	if e != nil {
		return nil, e
	}
	a.mu.Lock()
	cwd, ok := a.loaded[b.ThreadID]
	a.mu.Unlock()
	if !ok {
		if _, e = a.Attach(ctx, b.ThreadID, b.Cwd); e != nil {
			return nil, e
		}
		return r, nil
	}
	if !samePath(cwd, b.Cwd) {
		return nil, agent.ErrIdentity
	}
	return r, nil
}
func (a *Adapter) Ready(ctx context.Context, b agent.NativeBinding) error {
	r, e := a.ensure(ctx, b)
	if e != nil {
		return e
	}
	var x struct {
		Thread nativeThread `json:"thread"`
	}
	if e = r.call(ctx, "thread/read", map[string]any{"threadId": b.ThreadID, "includeTurns": false}, &x); e != nil {
		// A newly created loaded empty thread may not have a rollout yet. Fail
		// closed unless this same client can independently list its loaded ID.
		a.mu.Lock()
		fresh := a.fresh[b.ThreadID]
		a.mu.Unlock()
		if !fresh {
			return agent.ErrUnavailable
		}
		var loaded struct {
			Data       []string `json:"data"`
			NextCursor string   `json:"nextCursor"`
		}
		if e = r.call(ctx, "thread/loaded/list", map[string]any{"limit": 100}, &loaded); e != nil {
			return agent.ErrUnavailable
		}
		found := false
		for _, id := range loaded.Data {
			if id == b.ThreadID {
				found = true
			}
		}
		if !found {
			return agent.ErrIdentity
		}
		return nil
	}
	if e = a.validate(x.Thread, b.ThreadID, b.Cwd); e != nil {
		return e
	}
	if x.Thread.Status.Type != "idle" {
		return agent.ErrBusy
	}
	return nil
}
func (a *Adapter) History(ctx context.Context, b agent.NativeBinding, cursor, turnID string) (agent.HistoryPage, error) {
	r, e := a.ensure(ctx, b)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	return a.historyRPC(ctx, r, b, cursor, turnID)
}
func (a *Adapter) ObserveHistory(ctx context.Context, b agent.NativeBinding, cursor string) (agent.HistoryPage, error) {
	n, e := a.Inspect(ctx, b.ThreadID, b.Cwd)
	if e != nil || n.NativeBinding != b {
		return agent.HistoryPage{}, agent.ErrIdentity
	}
	if !n.Materialized {
		return agent.HistoryPage{Items: []agent.Item{}}, nil
	}
	r, e := a.get(ctx)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	return a.historyRPC(ctx, r, b, cursor, "")
}
func (a *Adapter) historyRPC(ctx context.Context, r *rpc, b agent.NativeBinding, cursor, turnID string) (agent.HistoryPage, error) {
	var e error
	if len(cursor) > 2048 {
		return agent.HistoryPage{}, agent.ErrIdentity
	}
	params := map[string]any{"threadId": b.ThreadID, "limit": 50, "sortDirection": "desc", "deferImages": true}
	if cursor != "" {
		params["cursor"] = cursor
	}
	if turnID != "" {
		params["turnId"] = turnID
	}
	var x struct {
		Data []struct {
			TurnID string          `json:"turnId"`
			Item   json.RawMessage `json:"item"`
		} `json:"data"`
		NextCursor string `json:"nextCursor"`
	}
	if e = r.call(ctx, "thread/items/list", params, &x); e != nil {
		return agent.HistoryPage{}, agent.ErrUnavailable
	}
	p := agent.HistoryPage{Items: []agent.Item{}, NextCursor: x.NextCursor}
	for _, row := range x.Data {
		if turnID != "" && row.TurnID != turnID {
			return agent.HistoryPage{}, agent.ErrIdentity
		}
		var y struct {
			ID, Type, Text, ClientID string
			Content                  []struct{ Type, Text string }
		}
		if json.Unmarshal(row.Item, &y) != nil || y.ID == "" {
			continue
		}
		item := agent.Item{ID: y.ID, TurnID: row.TurnID, Type: y.Type}
		switch y.Type {
		case "userMessage":
			item.ClientID = y.ClientID
			for _, v := range y.Content {
				if v.Type == "text" {
					item.Text += v.Text
				}
			}
		case "agentMessage":
			item.Text = y.Text
		case "commandExecution", "fileChange", "mcpToolCall", "dynamicToolCall", "webSearch", "collabAgentToolCall": // whitelisted type only, never raw tool content/reasoning
		default:
			continue
		}
		if len(item.Text) > 65536 {
			item.Text = truncate(item.Text, 65536)
		}
		p.Items = append(p.Items, item)
	}
	return p, nil
}
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xc0 == 0x80 {
		n--
	}
	return s[:n]
}
func (a *Adapter) Turns(ctx context.Context, b agent.NativeBinding) ([]agent.Turn, error) {
	r, e := a.ensure(ctx, b)
	if e != nil {
		return nil, e
	}
	var t struct{ Data []struct{ ID, Status string } }
	if e = r.call(ctx, "thread/turns/list", map[string]any{"threadId": b.ThreadID, "limit": 50, "itemsView": "summary", "sortDirection": "desc"}, &t); e != nil {
		return nil, agent.ErrUnavailable
	}
	out := []agent.Turn{}
	for _, v := range t.Data {
		out = append(out, agent.Turn{ID: v.ID, Status: v.Status})
	}
	return out, nil
}
func (a *Adapter) Start(ctx context.Context, b agent.NativeBinding, request, text string) (string, <-chan agent.Event, func(), error) {
	if e := a.Ready(ctx, b); e != nil {
		return "", nil, nil, e
	}
	r, e := a.ensure(ctx, b)
	if e != nil {
		return "", nil, nil, e
	}
	stream, remove, e := r.subscribe(b.ThreadID)
	if e != nil {
		return "", nil, nil, agent.ErrBusy
	}
	a.mu.Lock()
	delete(a.fresh, b.ThreadID)
	a.mu.Unlock()
	var x struct{ Turn struct{ ID, Status string } }
	if e = r.call(ctx, "turn/start", map[string]any{"threadId": b.ThreadID, "clientUserMessageId": request, "environments": []any{}, "input": []map[string]string{{"type": "text", "text": text}}}, &x); e != nil || x.Turn.ID == "" {
		remove()
		return "", nil, nil, agent.ErrUncertain
	}
	out := make(chan agent.Event, 64)
	stop := make(chan struct{})
	var once sync.Once
	cancel := func() { once.Do(func() { close(stop); remove() }) }
	go func() {
		defer close(out)
		defer cancel()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-r.done:
				return
			case f := <-stream:
				var v struct {
					ThreadID, TurnID, ItemID, Delta string
					Item                            struct{ ID, Type, Text string }
					Turn                            struct{ ID, Status string }
				}
				if json.Unmarshal(f.Params, &v) != nil || v.ThreadID != b.ThreadID {
					continue
				}
				tid := v.TurnID
				if f.Method == "turn/completed" {
					tid = v.Turn.ID
				}
				if tid != x.Turn.ID {
					continue
				}
				ev := agent.Event{ThreadID: b.ThreadID, TurnID: tid}
				switch f.Method {
				case "item/agentMessage/delta":
					ev.Kind = "delta"
					ev.Delta = truncate(v.Delta, 65536)
					ev.ItemID = v.ItemID
				case "item/started", "item/completed":
					if v.Item.Type == "agentMessage" && f.Method == "item/completed" {
						ev.Kind = "item"
						ev.ItemType = v.Item.Type
						ev.ItemID = v.Item.ID
						ev.Reply = truncate(v.Item.Text, 65536)
					} else if v.Item.Type == "commandExecution" || v.Item.Type == "fileChange" || v.Item.Type == "mcpToolCall" || v.Item.Type == "dynamicToolCall" {
						ev.Kind = "item"
						ev.ItemType = v.Item.Type
						ev.ItemID = v.Item.ID
					} else {
						continue
					}
				case "jjremote/approvalDenied":
					ev.Kind = "approval.denied"
				case "turn/completed":
					ev.Kind = "completed"
					ev.Status = v.Turn.Status
				default:
					continue
				}
				select {
				case out <- ev:
				case <-stop:
					return
				case <-ctx.Done():
					return
				}
				if ev.Kind == "completed" {
					return
				}
			}
		}
	}()
	return x.Turn.ID, out, cancel, nil
}
func (a *Adapter) Interrupt(ctx context.Context, b agent.NativeBinding, turn string) error {
	r, e := a.ensure(ctx, b)
	if e != nil {
		return e
	}
	if turn == "" {
		return agent.ErrIdentity
	}
	if e = r.call(ctx, "turn/interrupt", map[string]string{"threadId": b.ThreadID, "turnId": turn}, nil); e != nil {
		return fmt.Errorf("%w: interrupt acknowledgement not confirmed", agent.ErrUncertain)
	}
	return nil
}
