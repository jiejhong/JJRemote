package discovery

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jiejhong/JJRemote/internal/agent"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const historyLineLimit = 2 << 20
const historyPageItems = 100
const historyPageBytes = 256 << 10

type fileCursor struct {
	Offset   int64  `json:"o"`
	Header   string `json:"h"`
	Previous string `json:"p"`
}

func hashBytes(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func relativeNativePath(root, path string) bool {
	if !filepath.IsAbs(path) || !regular(path) {
		return false
	}
	rel, e := filepath.Rel(root, path)
	return e == nil && filepath.IsLocal(rel) && rel != "."
}

// A native rollout may contain an additional UUID suffix on newer Codex builds.
// Only an exact trusted SQLite row may disambiguate such a filename. The
// filename-only fallback still accepts the old single-ID form.
var rolloutUUID = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func rolloutNameIDs(path string) []string {
	name := filepath.Base(path)
	if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(strings.ToLower(name), ".jsonl") {
		return nil
	}
	return rolloutUUID.FindAllString(name, -1)
}
func allowedCodexRollout(p Profile, path, id string, mapped bool) bool {
	ids := rolloutNameIDs(path)
	if !mapped && (len(ids) != 1 || !strings.EqualFold(ids[0], id) || !strings.HasSuffix(strings.ToLower(filepath.Base(path)), strings.ToLower(id)+".jsonl")) {
		return false
	}
	match := false
	for _, v := range ids {
		if strings.EqualFold(v, id) {
			match = true
		}
	}
	if !match {
		return false
	}
	for _, d := range []string{"sessions", "archived_sessions"} {
		root := filepath.Join(p.Path, d)
		if canonical, e := filepath.EvalSymlinks(root); e == nil && same(canonical, root) && relativeNativePath(root, path) {
			return true
		}
	}
	return false
}

// Validate identity from the first complete record of the selected rollout.
// Never use a different session's transcript and never project header content.
func verifyCodexRolloutHeader(path, id string) error {
	before, e := os.Lstat(path)
	if e != nil || !before.Mode().IsRegular() {
		return agent.ErrUnavailable
	}
	f, e := os.Open(path)
	if e != nil {
		return agent.ErrUnavailable
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !os.SameFile(before, st) {
		return agent.ErrIdentity
	}
	first, e := bufio.NewReaderSize(f, historyLineLimit).ReadSlice('\n')
	if e != nil {
		return agent.ErrUnsupported
	}
	var head struct {
		Type    string
		Payload struct{ ID string }
	}
	if json.Unmarshal(first, &head) != nil || head.Type != "session_meta" || head.Payload.ID != id {
		return agent.ErrIdentity
	}
	return nil
}

func codexRollout(ctx context.Context, p Profile, id string) (string, error) {
	// Only the exact requested ID. Never load a complete rollout index or transcript.
	entries, e := os.ReadDir(p.Path)
	if e != nil {
		return "", agent.ErrUnavailable
	}
	best := ""
	max := -1
	for _, ent := range entries {
		m := stateDBRE.FindStringSubmatch(ent.Name())
		if len(m) != 2 {
			continue
		}
		var n int
		fmt.Sscanf(m[1], "%d", &n)
		if n > max && regular(filepath.Join(p.Path, ent.Name())) {
			best = filepath.Join(p.Path, ent.Name())
			max = n
		}
	}

	if best != "" {
		db, e := sqliteRO(ctx, best)
		if e == nil {
			defer db.Close()
			cols, e := columns(ctx, db, "threads")
			if e == nil && cols["id"] && cols["rollout_path"] {
				var f string
				if e = db.QueryRowContext(ctx, "SELECT rollout_path FROM threads WHERE id = ?", id).Scan(&f); e == nil && allowedCodexRollout(p, f, id, true) {
					if e := verifyCodexRolloutHeader(f, id); e != nil {
						return "", e
					}
					return f, nil
				}
			}
		}
	}
	// Session index may be ahead of the SQLite checkpoint. Exact filename-only
	// discovery is bounded and never opens a different session's transcript.
	var matches []string
	count := 0
	for _, d := range []string{"sessions", "archived_sessions"} {
		root := filepath.Join(p.Path, d)
		canonical, e := filepath.EvalSymlinks(root)
		if e != nil || !same(canonical, root) {
			continue
		}
		e = filepath.WalkDir(root, func(path string, ent os.DirEntry, e error) error {
			if e != nil {
				return agent.ErrUnavailable
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			count++
			if count > 100000 {
				return agent.ErrUnsupported
			}
			if ent.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if !ent.IsDir() && allowedCodexRollout(p, path, id, false) {
				matches = append(matches, path)
				if len(matches) > 1 {
					return agent.ErrIdentity
				}
			}
			return nil
		})
		if e != nil {
			return "", e
		}
	}
	if len(matches) != 1 {
		return "", agent.ErrUnavailable
	}
	if e := verifyCodexRolloutHeader(matches[0], id); e != nil {
		return "", e
	}
	return matches[0], nil
}
func previousBlock(f *os.File, off int64) (string, error) {
	n := int64(4096)
	if off < n {
		n = off
	}
	b := make([]byte, n)
	if n > 0 {
		if _, e := f.ReadAt(b, off-n); e != nil {
			return "", e
		}
	}
	return hashBytes(b), nil
}
func toFileCursor(f *os.File, off int64, header string) (string, error) {
	previous, e := previousBlock(f, off)
	if e != nil {
		return "", agent.ErrIdentity
	}
	b, _ := json.Marshal(fileCursor{off, header, previous})
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func codexHistory(ctx context.Context, p Profile, id, cursor string) (agent.HistoryPage, error) {
	out := agent.HistoryPage{Items: []agent.Item{}}
	if !validNative("codex", id) || len(cursor) > 512 {
		return out, agent.ErrIdentity
	}
	path, e := codexRollout(ctx, p, id)
	if e != nil {
		return out, e
	}
	before, e := os.Lstat(path)
	if e != nil || !before.Mode().IsRegular() {
		return out, agent.ErrIdentity
	}
	f, e := os.Open(path)
	if e != nil {
		return out, agent.ErrUnavailable
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !os.SameFile(before, st) {
		return out, agent.ErrIdentity
	}
	// Every page validates native header identity; no replacement/new thread.
	reader := bufio.NewReaderSize(f, historyLineLimit)
	first, e := reader.ReadSlice('\n')
	if e != nil {
		return out, agent.ErrUnsupported
	}
	var head struct {
		Type    string
		Payload struct{ ID string }
	}
	if json.Unmarshal(first, &head) != nil || head.Type != "session_meta" || head.Payload.ID != id {
		return out, agent.ErrIdentity
	}
	off := int64(len(first))
	header := hashBytes(first)
	if cursor != "" {
		b, e := base64.RawURLEncoding.DecodeString(cursor)
		if e != nil {
			return out, agent.ErrIdentity
		}
		var c fileCursor
		if json.Unmarshal(b, &c) != nil || c.Header != header || c.Offset < off || c.Offset > st.Size() {
			return out, agent.ErrIdentity
		}
		prior, e := previousBlock(f, c.Offset)
		if e != nil || prior != c.Previous {
			return out, agent.ErrIdentity
		}
		off = c.Offset
	}
	if _, e = f.Seek(off, io.SeekStart); e != nil {
		return out, agent.ErrIdentity
	}
	reader.Reset(f)
	consumed, total := 0, 0
	records := 0
	for records < 1000 && consumed < historyLineLimit*2 && len(out.Items) < historyPageItems {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		line, e := reader.ReadSlice('\n')
		if e != nil {
			if errors.Is(e, io.EOF) {
				break
			} // do not consume partially appended record
			return out, agent.ErrUnsupported
		}
		n := len(line)
		records++
		consumed += n
		var frame struct {
			Type    string
			Payload struct {
				Type     string
				Message  string
				Text     string
				ThreadID string `json:"thread_id"`
				TurnID   string `json:"turn_id"`
				Item     struct {
					ID      string
					Type    string
					Content []struct {
						Type string
						Text string
					}
				}
			}
		}
		if json.Unmarshal(line, &frame) != nil {
			return out, agent.ErrUnsupported
		}
		// Current native Codex rollout emits item_completed with authoritative thread,
		// turn and UserMessage/AgentMessage item identity. Legacy event_msg entries
		// can also project the two conversation-only message types. response_item
		// contains environment/instruction records and is never included.
		var kind, text string
		itemID, turnID := fmt.Sprintf("codex:%d", off), fmt.Sprintf("codex:%d", off)
		if frame.Type == "event_msg" {
			switch frame.Payload.Type {
			case "item_completed":
				x := frame.Payload
				if x.ThreadID != id {
					return out, agent.ErrIdentity
				}
				if x.Item.Type == "UserMessage" || x.Item.Type == "AgentMessage" {
					if x.Item.ID == "" || x.TurnID == "" {
						return out, agent.ErrIdentity
					}
					kind = "user"
					if x.Item.Type == "AgentMessage" {
						kind = "assistant"
					}
					itemID = x.Item.ID
					turnID = x.TurnID
					parts := []string{}
					for _, v := range x.Item.Content {
						if v.Type == "text" || v.Type == "Text" {
							parts = append(parts, v.Text)
						}
					}
					text = strings.Join(parts, "")
				}
			case "user_message":
				kind = "user"
				text = frame.Payload.Message
			case "agent_message":
				kind = "assistant"
				text = frame.Payload.Message
				if text == "" {
					text = frame.Payload.Text
				}
			}
		}
		if kind != "" && strings.TrimSpace(text) != "" {
			text = safeHistoryText(text, 64<<10)
			if len(out.Items) > 0 && total+len(text) > historyPageBytes {
				break
			}
			total += len(text)
			out.Items = append(out.Items, agent.Item{ID: itemID, TurnID: turnID, Type: kind, Text: text})
		}
		off += int64(n)
	}
	out.NextCursor, e = toFileCursor(f, off, header)
	if e != nil {
		return agent.HistoryPage{}, e
	}
	return out, nil
}
func safeHistoryText(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= n {
		return s
	}
	b := []byte(s)[:n]
	s = strings.ToValidUTF8(string(b), "")
	return s + "\n[truncated]"
}
