// OpenCode's checkpointed SQLite stores are native data, not a live protocol.
// Only an already authorized exact session ID may reach this adapter. We never
// start OpenCode, copy its DB, access account/credential/instruction/tool tables,
// or open its mutable WAL/SHM files.
package discovery

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jiejhong/JJRemote/internal/agent"
)

const ocHistoryPage = 64
const ocOlderPrefix = "oc-older-v1:"
const ocHistoryPageBytes = 240 << 10
const ocHistoryItemBytes = 32 << 10

var ocMessageRE = regexp.MustCompile(`^msg_[A-Za-z0-9_-]{1,120}$`)
var ocPartRE = regexp.MustCompile(`^prt_[A-Za-z0-9_-]{1,120}$`)

// Position tracks the native update ordering, including updates to existing
// messages as the native assistant accumulates text. The cursor is scoped to
// this profile and session, not an authority or a bearer credential.
// Re-reading its exact boundary also catches updates at the same millisecond
// for the last record. As with polling a checkpoint, updates that were never
// checkpointed or later reverted cannot be observed.
type ocHistoryPosition struct {
	Scope   string `json:"scope"`
	Schema  string `json:"schema"`
	Updated int64  `json:"updated"`
	Seq     int64  `json:"seq"`
	ID      string `json:"id"`
	Digest  string `json:"digest"`
}

func ocChecksum(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func ocHistoryEncode(pos ocHistoryPosition) string {
	b, _ := json.Marshal(pos)
	return base64.RawURLEncoding.EncodeToString(b)
}

func ocHistoryDecode(p Profile, id, schema, cursor string) (ocHistoryPosition, error) {
	scope := ocChecksum(p.ID + "\x00" + filepath.Clean(p.Path) + "\x00" + id)
	init := ocHistoryPosition{Scope: scope, Schema: schema, Updated: -1, Seq: -1}
	if cursor == "" {
		return init, nil
	}
	if len(cursor) > 1024 {
		return init, agent.ErrIdentity
	}
	b, e := base64.RawURLEncoding.DecodeString(cursor)
	var pos ocHistoryPosition
	if e != nil || json.Unmarshal(b, &pos) != nil || pos.Scope != scope || pos.Schema != schema || pos.Updated < -1 || pos.Seq < -1 {
		return init, agent.ErrIdentity
	}
	if pos.ID == "" {
		if pos.Updated != -1 || pos.Seq != -1 || pos.Digest != "" {
			return init, agent.ErrIdentity
		}
	} else {
		if pos.Updated < 0 || pos.Seq < 0 || len(pos.Digest) != 64 || (schema == "v2" && !ocMessageRE.MatchString(pos.ID)) || (schema == "legacy" && !ocPartRE.MatchString(pos.ID)) {
			return init, agent.ErrIdentity
		}
		if _, e := hex.DecodeString(pos.Digest); e != nil {
			return init, agent.ErrIdentity
		}
	}
	return pos, nil
}

func ocHas(c map[string]bool, fields ...string) bool {
	for _, k := range fields {
		if !c[k] {
			return false
		}
	}
	return true
}

// Only the fixed native table names are queried, always with the exact
// session ID predicate. Never discover message ownership from client-supplied
// message IDs or cursor values.
func ocHistorySchema(ctx context.Context, db *sql.DB, id string) (string, error) {
	anySchema := false
	for _, t := range []string{"session_v2", "session"} {
		c, e := columns(ctx, db, t)
		if e != nil {
			return "", agent.ErrUnavailable
		}
		if !c["id"] {
			continue
		}
		anySchema = true
		var exact string
		e = db.QueryRowContext(ctx, "SELECT id FROM "+t+" WHERE id = ? COLLATE BINARY LIMIT 1", id).Scan(&exact)
		if errors.Is(e, sql.ErrNoRows) {
			continue
		}
		if e != nil || exact != id {
			return "", agent.ErrIdentity
		}
		if t == "session_v2" {
			m, e := columns(ctx, db, "session_message")
			if e != nil || !ocHas(m, "id", "session_id", "type", "seq", "time_updated", "data") {
				return "", agent.ErrUnsupported
			}
			return "v2", nil
		}
		m, e := columns(ctx, db, "message")
		if e != nil || !ocHas(m, "id", "session_id", "data") {
			return "", agent.ErrUnsupported
		}
		part, e := columns(ctx, db, "part")
		if e != nil || !ocHas(part, "id", "message_id", "session_id", "time_updated", "data") {
			return "", agent.ErrUnsupported
		}
		return "legacy", nil
	}
	if !anySchema {
		return "", agent.ErrUnsupported
	}
	return "", agent.ErrIdentity
}

// The JSON expression is deliberately confined to user-visible, plain text
// fields. All metadata, system prompts, reasoning, files, tool calls/results,
// credentials and provider/account configuration remain unprojected. Limit
// JSON input size before parsing, text size before moving it into Go, rows
// per read, and total response bytes. Unrecognized/oversized content is not
// interpreted as text. Both schema predicates are session-bound.
const ocV2HistorySQL = `
WITH page AS (
 SELECT id, type AS role, seq, time_updated AS updated,
  CASE WHEN length(data)<=1048576 AND json_valid(data) THEN data ELSE '{}' END AS safe
 FROM session_message
 WHERE session_id=? COLLATE BINARY AND type IN ('user','assistant')
  AND (time_updated,seq,id) >= (?,?,?)
 ORDER BY time_updated,seq,id LIMIT 65
)
SELECT id,id,role,updated,seq,
 CASE role
 WHEN 'user' THEN CASE WHEN json_type(safe,'$.text')='text'
  THEN substr(json_extract(safe,'$.text'),1,32769) ELSE '' END
 WHEN 'assistant' THEN COALESCE(substr((
  SELECT group_concat(substr(json_extract(value,'$.text'),1,32769),'')
  FROM (SELECT value FROM json_each(page.safe,'$.content')
    WHERE type='object' AND json_extract(value,'$.type')='text' AND json_type(value,'$.text')='text'
    ORDER BY CAST(key AS INTEGER))
 ),1,32769),'')
 ELSE '' END
FROM page ORDER BY updated,seq,id
`

// Legacy schema: each text part has its own stable native part ID. Constrain
// BOTH the message and part session_id; a corrupt cross-session join is excluded.
const ocLegacyHistorySQL = `
WITH page AS (
 SELECT p.id AS id,p.message_id AS message_id,p.time_updated AS updated,
  CASE WHEN length(p.data)<=1048576 AND json_valid(p.data) THEN p.data ELSE '{}' END AS safe,
  CASE WHEN length(m.data)<=1048576 AND json_valid(m.data) THEN m.data ELSE '{}' END AS msg
 FROM part p JOIN message m ON m.id=p.message_id
 WHERE p.session_id=? COLLATE BINARY AND m.session_id=? COLLATE BINARY
  AND (p.time_updated,0,p.id) >= (?,?,?)
 ORDER BY p.time_updated,p.id LIMIT 65
)
SELECT id,message_id,COALESCE(json_extract(msg,'$.role'),''),
 updated,0,
 CASE WHEN json_extract(safe,'$.type')='text' AND json_type(safe,'$.text')='text'
  AND COALESCE(json_extract(safe,'$.synthetic'),0)=0 AND COALESCE(json_extract(safe,'$.ignored'),0)=0
 THEN substr(json_extract(safe,'$.text'),1,32769) ELSE '' END
FROM page ORDER BY updated,id
`

// Reverse windows keep the same native ownership and text-only projection.
// Legacy parts additionally filter visible text before taking a recent window,
// so a run of tool records does not hide older conversation messages.
func ocRecentSQL(schema string) string {
	if schema == "v2" {
		return strings.NewReplacer(" >= (?,?,?)", " < (?,?,?)", "ORDER BY time_updated,seq,id LIMIT 65", "ORDER BY time_updated DESC,seq DESC,id DESC LIMIT 65", "FROM page ORDER BY updated,seq,id", "FROM page ORDER BY updated DESC,seq DESC,id DESC").Replace(ocV2HistorySQL)
	}
	filter := ` AND CASE WHEN length(p.data)<=1048576 AND json_valid(p.data) THEN json_extract(p.data,'$.type')='text' AND COALESCE(json_extract(p.data,'$.synthetic'),0)=0 AND COALESCE(json_extract(p.data,'$.ignored'),0)=0 ELSE 0 END
 AND CASE WHEN length(m.data)<=1048576 AND json_valid(m.data) THEN json_extract(m.data,'$.role') IN ('user','assistant') ELSE 0 END
 AND (p.time_updated,0,p.id) < (?,?,?)`
	return strings.NewReplacer(" AND (p.time_updated,0,p.id) >= (?,?,?)", filter, "ORDER BY p.time_updated,p.id LIMIT 65", "ORDER BY p.time_updated DESC,p.id DESC LIMIT 65", "FROM page ORDER BY updated,id", "FROM page ORDER BY updated DESC,id DESC").Replace(ocLegacyHistorySQL)
}

func ocBoundText(text string) string {
	text = strings.ToValidUTF8(text, "\ufffd")
	if len(text) <= ocHistoryItemBytes {
		return text
	}
	n := ocHistoryItemBytes - 64
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n] + "\n[… text truncated by history preview limit]"
}

// openCodeHistory returns persisted user-visible text only. Calls reopen the
// immutable checkpoint for an opt-in exact session; NextCursor remains stable
// even after the last page. This is not an event or token stream. An active
// OpenCode WAL may contain newer revisions that are not yet visible.
func openCodeHistory(ctx context.Context, p Profile, nativeID, cursor string) (agent.HistoryPage, error) {
	empty := agent.HistoryPage{Items: []agent.Item{}}
	if p.Engine != "opencode" || !validNative("opencode", nativeID) || !filepath.IsAbs(p.Path) {
		return empty, agent.ErrIdentity
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	db, e := sqliteRO(ctx, filepath.Join(p.Path, "opencode.db"))
	if e != nil {
		return empty, e
	}
	defer db.Close()
	schema, e := ocHistorySchema(ctx, db, nativeID)
	if e != nil {
		return empty, e
	}
	recent := cursor == "recent"
	older := strings.HasPrefix(cursor, ocOlderPrefix)
	descending := recent || older
	decode := cursor
	if recent {
		decode = ""
	} else if older {
		decode = strings.TrimPrefix(cursor, ocOlderPrefix)
	}
	pos, e := ocHistoryDecode(p, nativeID, schema, decode)
	if e != nil {
		return empty, e
	}
	next, newest := pos, pos
	queryPos := pos
	if recent {
		queryPos.Updated = math.MaxInt64
		queryPos.Seq = math.MaxInt64
		queryPos.ID = "~"
	}
	query := ocV2HistorySQL
	if schema == "legacy" {
		query = ocLegacyHistorySQL
	}
	if descending {
		query = ocRecentSQL(schema)
	}
	var rows *sql.Rows
	if schema == "v2" {
		rows, e = db.QueryContext(ctx, query, nativeID, queryPos.Updated, queryPos.Seq, queryPos.ID)
	} else {
		rows, e = db.QueryContext(ctx, query, nativeID, nativeID, queryPos.Updated, queryPos.Seq, queryPos.ID)
	}
	if e != nil {
		return empty, agent.ErrUnavailable
	}
	defer rows.Close()
	count, total := 0, 0
	more := false
	out := agent.HistoryPage{Items: []agent.Item{}}
	for rows.Next() {
		var id, turn, role, body string
		var updated, seq int64
		if rows.Scan(&id, &turn, &role, &updated, &seq, &body) != nil {
			return empty, agent.ErrUnsupported
		}
		if updated < 0 || seq < 0 || !ocMessageRE.MatchString(turn) || (schema == "v2" && !ocMessageRE.MatchString(id)) || (schema == "legacy" && !ocPartRE.MatchString(id)) {
			return empty, agent.ErrIdentity
		}
		body = ocBoundText(body)
		kind := ""
		if role == "user" {
			kind = "userMessage"
		} else if role == "assistant" {
			kind = "agentMessage"
		}
		digest := ocChecksum(kind + "\x00" + body)
		exact := updated == pos.Updated && seq == pos.Seq && id == pos.ID
		if exact && digest == pos.Digest {
			continue
		}
		// Even skipped non-text records advance so a page of tool events cannot
		// starve subsequent text. Never advance beyond a row that doesn't fit.
		item := agent.Item{ID: id, TurnID: turn, Type: kind, Text: body}
		encoded, _ := json.Marshal(item)
		if count == ocHistoryPage || (kind != "" && body != "" && total+len(encoded)+1 > ocHistoryPageBytes) {
			more = true
			break
		}
		count++
		if kind != "" && body != "" {
			out.Items = append(out.Items, item)
			total += len(encoded) + 1
		}
		next.Updated, next.Seq, next.ID, next.Digest = updated, seq, id, digest
		if count == 1 {
			newest = next
		}
	}
	if rows.Err() != nil {
		return empty, agent.ErrUnavailable
	}
	if descending {
		for i, j := 0, len(out.Items)-1; i < j; i, j = i+1, j-1 {
			out.Items[i], out.Items[j] = out.Items[j], out.Items[i]
		}
		if recent {
			out.NextCursor = ocHistoryEncode(newest)
		}
		if more && count > 0 {
			out.OlderCursor = ocOlderPrefix + ocHistoryEncode(next)
		}
	} else {
		out.NextCursor = ocHistoryEncode(next)
	}
	return out, nil
}
