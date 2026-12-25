package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt-in integration test only; all credentials and paths below are disposable
// fixture values, with the provider strictly on loopback.
func TestClaudeHistoryNativeFixture(t *testing.T) {
	bin := os.Getenv("JJREMOTE_TEST_CLAUDE_BIN")
	if bin == "" {
		t.Skip("set JJREMOTE_TEST_CLAUDE_BIN to absolute pinned native CLI")
	}
	if !filepath.IsAbs(bin) {
		t.Fatal("absolute fixture CLI required")
	}
	root := fixtureRoot(t)
	profile := filepath.Join(root, "native")
	home := filepath.Join(root, "home")
	cwd := filepath.Join(root, "workspace")
	for _, p := range []string{profile, home, cwd} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	calls := make(chan string, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/messages" {
			http.Error(w, "fixture endpoint", 404)
			return
		}
		var body struct {
			Model    string
			Stream   bool
			Tools    []json.RawMessage
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body) != nil || !body.Stream || len(body.Tools) > 0 {
			http.Error(w, "fixture input", 400)
			return
		}
		text := ""
		for _, m := range body.Messages {
			if m.Role == "user" {
				text = claudeConversationText(m.Content)
			}
		}
		if text != "JJ-EXTERNAL-ALPHA" && text != "JJ-EXTERNAL-BETA" {
			http.Error(w, "unexpected fixture input", 400)
			return
		}
		select {
		case calls <- text:
		default:
			http.Error(w, "fixture call limit", 429)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		msg := map[string]any{"id": "msg_fixture_" + strings.ToLower(text), "type": "message", "role": "assistant", "model": body.Model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": map[string]int{"input_tokens": 10, "output_tokens": 1}}
		event := func(n string, p map[string]any) {
			p["type"] = n
			b, _ := json.Marshal(p)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", n, b)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		event("message_start", map[string]any{"message": msg})
		event("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
		event("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "text_delta", "text": text + "-PONG"}})
		event("content_block_stop", map[string]any{"index": 0})
		event("message_delta", map[string]any{"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": map[string]int{"output_tokens": 5}})
		event("message_stop", map[string]any{})
	}))
	defer server.Close()
	run := func(id, uuid, text string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--replay-user-messages", "--model", "claude-sonnet-4-6", "--tools", "", "--setting-sources", "", "--settings", `{"crossSessionInbound":"refuse","permissions":{"deny":["*"]}}`, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--permission-mode", "dontAsk", "--disable-slash-commands", "--session-id", id}
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = cwd
		for _, key := range []string{"PATH", "SystemRoot", "WINDIR", "SystemDrive", "COMSPEC", "PATHEXT", "LANG", "LC_ALL"} {
			if v, ok := os.LookupEnv(key); ok {
				cmd.Env = append(cmd.Env, key+"="+v)
			}
		}
		cmd.Env = append(cmd.Env, "HOME="+home, "USERPROFILE="+home, "APPDATA="+home, "LOCALAPPDATA="+home, "XDG_CONFIG_HOME="+home, "CLAUDE_CONFIG_DIR="+profile, "ANTHROPIC_API_KEY=jjremote-loopback-only", "ANTHROPIC_BASE_URL="+server.URL, "CLAUDE_CODE_DISABLE_FEATURE_FLAGS=1", "DISABLE_TELEMETRY=1", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "NO_PROXY=127.0.0.1,localhost")
		msg, _ := json.Marshal(map[string]any{"type": "user", "uuid": uuid, "session_id": id, "message": map[string]any{"role": "user", "content": text}})
		cmd.Stdin = strings.NewReader(string(msg) + "\n")
		raw, e := cmd.Output()
		if e != nil {
			t.Fatalf("isolated fixture CLI failed (%T)", e)
		}
		found := false
		for _, line := range strings.Split(string(raw), "\n") {
			var r struct {
				Type, Result string
				Session      string `json:"session_id"`
			}
			if json.Unmarshal([]byte(line), &r) == nil && r.Type == "result" && r.Session == id && r.Result == text+"-PONG" {
				found = true
			}
		}
		if !found {
			t.Fatal("fixture exact UUID and reply not confirmed")
		}
	}
	a, b := "10000000-0000-4000-8000-000000000001", "10000000-0000-4000-8000-000000000002"
	run(a, "20000000-0000-4000-8000-000000000001", "JJ-EXTERNAL-ALPHA")
	run(b, "20000000-0000-4000-8000-000000000002", "JJ-EXTERNAL-BETA")
	p := Profile{ID: "existing-fixture", Engine: "claude", Label: "isolated", Path: profile}
	for _, tt := range []struct{ id, text, neighbor string }{{a, "JJ-EXTERNAL-ALPHA", "JJ-EXTERNAL-BETA"}, {b, "JJ-EXTERNAL-BETA", "JJ-EXTERNAL-ALPHA"}} {
		page, e := claudeHistory(context.Background(), p, tt.id, "")
		if e != nil {
			t.Fatalf("native transcript read: %v", e)
		}
		data, _ := json.Marshal(page.Items)
		if !strings.Contains(string(data), tt.text+"-PONG") || strings.Contains(string(data), tt.neighbor) {
			t.Fatal("fixture exact identity/history mismatch")
		}
		next, e := claudeHistory(context.Background(), p, tt.id, page.NextCursor)
		if e != nil || len(next.Items) != 0 || next.NextCursor != page.NextCursor {
			t.Fatal("native cursor did not settle")
		}
	}
	if len(calls) != 2 {
		t.Fatal("unexpected fixture provider calls")
	}
}
