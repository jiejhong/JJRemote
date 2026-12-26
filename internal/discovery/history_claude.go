package discovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jiejhong/JJRemote/internal/agent"
)

const claudeHistoryMax = 64 << 20
const claudeHistoryLine = 2 << 20
const claudeHistoryItems = 100
const claudeHistoryBytes = 256 << 10
const claudeHistoryText = 32 << 10
const claudeJSONLOlderPrefix = "claude-jsonl-older:"

type claudeCursor struct {
	Offset int    `json:"o"`
	Sum    string `json:"s"`
}

type claudeHistoryRecord struct {
	Type        string `json:"type"`
	UUID        string `json:"uuid"`
	SessionID   string `json:"sessionId"`
	Cwd         string `json:"cwd"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// Only direct project children can own a UUID transcript. Do not walk other
// profile trees, open sibling transcripts, or follow symlinks.
func claudeHistoryFile(p Profile, nativeID string) (string, string, error) {
	if p.Engine != "claude" || !validNative("claude", nativeID) || !filepath.IsAbs(p.Path) {
		return "", "", agent.ErrIdentity
	}
	projects := filepath.Join(p.Path, "projects")
	dirs, e := boundedDirs(projects, 257)
	if e != nil {
		return "", "", agent.ErrUnavailable
	}
	if len(dirs) > 256 {
		return "", "", agent.ErrUnsupported
	}
	path := ""
	for _, d := range dirs {
		if !d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			continue
		}
		project := filepath.Join(projects, d.Name())
		real, er := filepath.EvalSymlinks(project)
		if er != nil || !same(real, project) {
			return "", "", agent.ErrIdentity
		}
		candidate := filepath.Join(project, nativeID+".jsonl")
		info, er := os.Lstat(candidate)
		if errors.Is(er, os.ErrNotExist) {
			continue
		}
		if er != nil || !info.Mode().IsRegular() || !regular(candidate) || path != "" {
			return "", "", agent.ErrIdentity
		}
		path = candidate
	}
	if path == "" {
		return "", "", agent.ErrIdentity
	}
	// Claude's optional native index links project directory to the exact ID.
	// Read only this directory's metadata, never a second transcript.
	cwd := ""
	index := filepath.Join(filepath.Dir(path), "sessions-index.json")
	if _, er := os.Lstat(index); er == nil {
		raw, er := readMetadata(index, maxIndex)
		if er != nil {
			return "", "", agent.ErrIdentity
		}
		var rows struct {
			Entries []struct {
				ID  string `json:"sessionId"`
				Cwd string `json:"projectPath"`
			} `json:"entries"`
		}
		if json.Unmarshal(raw, &rows) != nil {
			return "", "", agent.ErrUnsupported
		}
		for _, r := range rows.Entries {
			if r.ID != nativeID {
				continue
			}
			if !filepath.IsAbs(r.Cwd) || (cwd != "" && !same(cwd, r.Cwd)) {
				return "", "", agent.ErrIdentity
			}
			cwd = r.Cwd
		}
	} else if !errors.Is(er, os.ErrNotExist) {
		return "", "", agent.ErrIdentity
	}
	return path, cwd, nil
}

func claudeProjectName(cwd string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, filepath.Clean(cwd))
}

func claudeHistoryDigest(p Profile, nativeID, path string, prefix []byte) string {
	h := sha256.New()
	for _, s := range []string{"claude-history-v1", p.ID, nativeID, filepath.Clean(path)} {
		_, _ = io.WriteString(h, s)
		_, _ = h.Write([]byte{0})
	}
	_, _ = h.Write(prefix)
	return hex.EncodeToString(h.Sum(nil))
}
func claudeHistoryCursor(p Profile, nativeID, path string, prefix []byte) string {
	b, _ := json.Marshal(claudeCursor{len(prefix), claudeHistoryDigest(p, nativeID, path, prefix)})
	return base64.RawURLEncoding.EncodeToString(b)
}

// Only text from user/assistant records; never tool inputs/results, thinking,
// system reminders or meta records. Multi-block responses may include text and
// tool calls; return the text blocks only.
func claudeConversationText(raw json.RawMessage) string {
	var asString string
	if json.Unmarshal(raw, &asString) != nil {
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &parts) != nil {
			return ""
		}
		for _, v := range parts {
			if v.Type == "text" && !claudeInternalText(v.Text) {
				asString += v.Text
			}
		}
	}
	if claudeInternalText(asString) {
		return ""
	}
	asString = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(asString, ""))
	if len(asString) > claudeHistoryText {
		n := claudeHistoryText
		for n > 0 && !utf8.RuneStart(asString[n]) {
			n--
		}
		asString = asString[:n] + "\n[message truncated]"
	}
	return asString
}
func claudeInternalText(s string) bool {
	// Built-in CLI-generated messages are sometimes represented as user text.
	s = strings.TrimSpace(s)
	for _, tag := range []string{"<system-reminder", "<local-command-", "<command-name>", "<command-message>", "<command-args>"} {
		if strings.Contains(s, tag) {
			return true
		}
	}
	return false
}

// claudeHistory projects an authorized exact transcript as forward or recent
// pages. Older pages preserve the forward cursor and the original user turn.
// Cursor binds the already consumed newline-terminated prefix. Appends preserve
// it; a replaced/truncated/rewritten prefix fails closed. Polling the final
// cursor returns the same cursor until a complete new record arrives.
func claudeHistory(ctx context.Context, p Profile, nativeID string, cursor string) (agent.HistoryPage, error) {
	out := agent.HistoryPage{Items: []agent.Item{}}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if len(cursor) > 512 {
		return out, agent.ErrIdentity
	}
	path, cwd, e := claudeHistoryFile(p, nativeID)
	if e != nil {
		return out, e
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() {
		return out, agent.ErrIdentity
	}
	f, e := os.Open(path)
	if e != nil {
		return out, agent.ErrUnavailable
	}
	defer f.Close()
	cur, e := f.Stat()
	if e != nil || !os.SameFile(info, cur) || !regular(path) {
		return out, agent.ErrIdentity
	}
	if cur.Size() > claudeHistoryMax {
		return out, agent.ErrUnsupported
	}
	data, e := io.ReadAll(io.LimitReader(f, cur.Size()))
	if e != nil || int64(len(data)) != cur.Size() {
		return out, agent.ErrUncertain
	}
	// This snapshot may end during an append; do not consume a partial line.
	complete := bytes.LastIndexByte(data, '\n') + 1
	data = data[:complete]
	offset := 0
	recent, older := cursor == "recent", strings.HasPrefix(cursor, claudeJSONLOlderPrefix)
	descending := recent || older
	limit := len(data)
	if cursor != "" && !recent {
		decode := cursor
		if older {
			decode = strings.TrimPrefix(cursor, claudeJSONLOlderPrefix)
		}
		b, e := base64.RawURLEncoding.DecodeString(decode)
		var c claudeCursor
		if e != nil || json.Unmarshal(b, &c) != nil || c.Offset < 0 || c.Offset > len(data) || (c.Offset > 0 && data[c.Offset-1] != '\n') || c.Sum != claudeHistoryDigest(p, nativeID, path, data[:c.Offset]) {
			return out, agent.ErrIdentity
		}
		offset = c.Offset
		if older {
			limit = offset
		}
	}
	turn := ""
	seen := map[string]bool{}
	scanned, used := 0, 0
	// A bounded rolling window avoids holding the entire projected history. We
	// still validate the original prefix and reconstruct turn identity exactly
	// as the existing forward path does, within its unchanged 64 MiB cap.
	type tailItem struct {
		item         agent.Item
		offset, size int
	}
	window := make([]tailItem, 0, claudeHistoryItems+1)
	more := false
	for scanned < limit {
		if e := ctx.Err(); e != nil {
			return agent.HistoryPage{}, e
		}
		end := scanned + bytes.IndexByte(data[scanned:], '\n') + 1
		if end-scanned > claudeHistoryLine {
			return agent.HistoryPage{}, agent.ErrUnsupported
		}
		line := bytes.TrimSpace(data[scanned:end])
		var row claudeHistoryRecord
		if len(line) > 0 && json.Unmarshal(line, &row) != nil {
			return agent.HistoryPage{}, agent.ErrUncertain
		}
		if (row.Type == "user" || row.Type == "assistant") && !row.IsMeta && !row.IsSidechain {
			if row.SessionID != nativeID || !filepath.IsAbs(row.Cwd) || !validNative("claude", row.UUID) || row.Message.Role != row.Type {
				return agent.HistoryPage{}, agent.ErrIdentity
			}
			if cwd == "" {
				// In releases without an index derive only when the native project
				// directory equals the known encoding of the record's absolute cwd.
				if !same(claudeProjectName(row.Cwd), filepath.Base(filepath.Dir(path))) {
					return agent.HistoryPage{}, agent.ErrIdentity
				}
				cwd = row.Cwd
			}
			if !same(cwd, row.Cwd) {
				return agent.HistoryPage{}, agent.ErrIdentity
			}
			text := claudeConversationText(row.Message.Content)
			if text != "" {
				if seen[row.UUID] {
					return agent.HistoryPage{}, agent.ErrIdentity
				}
				seen[row.UUID] = true
				if row.Type == "user" {
					turn = row.UUID
				}
				if turn == "" {
					return agent.HistoryPage{}, agent.ErrIdentity
				}
				kind := "agentMessage"
				if row.Type == "user" {
					kind = "userMessage"
				}
				item := agent.Item{ID: row.UUID, TurnID: turn, Type: kind, Text: text}
				encoded, _ := json.Marshal(item)
				if descending {
					size := len(encoded) + 1
					window = append(window, tailItem{item, scanned, size})
					used += size
					for len(window) > claudeHistoryItems || used > claudeHistoryBytes-1024 {
						used -= window[0].size
						window[0] = tailItem{}
						window = window[1:]
						more = true
					}
				} else if scanned >= offset {
					if len(out.Items) >= claudeHistoryItems || used+len(encoded)+1 > claudeHistoryBytes-1024 {
						break
					}
					out.Items = append(out.Items, item)
					used += len(encoded) + 1
				}
			}
		}
		scanned = end
	}
	// Require that the transcript still points at the originally opened file.
	after, e := os.Lstat(path)
	if e != nil || !os.SameFile(info, after) || !regular(path) || after.Size() < int64(complete) {
		return agent.HistoryPage{}, agent.ErrIdentity
	}
	if descending {
		for _, v := range window {
			out.Items = append(out.Items, v.item)
		}
		if recent {
			out.NextCursor = claudeHistoryCursor(p, nativeID, path, data[:scanned])
		}
		if more && len(window) > 0 {
			out.OlderCursor = claudeJSONLOlderPrefix + claudeHistoryCursor(p, nativeID, path, data[:window[0].offset])
		}
	} else {
		out.NextCursor = claudeHistoryCursor(p, nativeID, path, data[:scanned])
	}
	return out, nil
}
