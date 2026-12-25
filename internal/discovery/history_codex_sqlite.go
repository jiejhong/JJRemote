package discovery

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/jiejhong/JJRemote/internal/agent"
)

// Native paginated history is a read-only Codex projection, not the general
// logs database. Never list session IDs from this store or expose tool/other
// records. A caller has already selected a scoped exact existing session.
const codexDBCursorPrefix = "codex-db-v1:"
const codexDBOlderPrefix = "codex-db-older-v1:"
const codexProjectionOrder = "CASE WHEN updated_at_ordinal > rollout_ordinal THEN updated_at_ordinal ELSE rollout_ordinal END"

type codexDBCursor struct {
	Thread  string `json:"thread"`
	Scope   string `json:"scope"`
	Ordinal int64  `json:"ordinal"`
	Turn    string `json:"turn"`
	Item    string `json:"item"`
}

func openCodexProjection(ctx context.Context, p Profile) (*sql.DB, error) {
	db, e := sqliteRO(ctx, filepath.Join(p.Path, "thread_history_1.sqlite"))
	if e != nil {
		return nil, e
	}
	cols, e := columns(ctx, db, "thread_items")
	if e != nil {
		db.Close()
		return nil, e
	}
	for _, k := range []string{"thread_id", "turn_id", "item_id", "rollout_ordinal", "updated_at_ordinal", "item_type", "item_json"} {
		if !cols[k] {
			db.Close()
			return nil, agent.ErrUnsupported
		}
	}
	return db, nil
}
func codexProjectionHas(ctx context.Context, db *sql.DB, id string) bool {
	if db == nil || !validNative("codex", id) {
		return false
	}
	var one int
	return db.QueryRowContext(ctx, "SELECT 1 FROM thread_items WHERE thread_id=? AND item_type IN ('userMessage','agentMessage') LIMIT 1", id).Scan(&one) == nil
}
func hasCodexProjection(ctx context.Context, p Profile, id string) bool {
	db, e := openCodexProjection(ctx, p)
	if e != nil {
		return false
	}
	defer db.Close()
	return codexProjectionHas(ctx, db, id)
}

func codexProjectionHistory(ctx context.Context, p Profile, id, cursor string) (agent.HistoryPage, error) {
	out := agent.HistoryPage{Items: []agent.Item{}}
	if !validNative("codex", id) || len(cursor) > 1024 {
		return out, agent.ErrIdentity
	}
	c := codexDBCursor{Thread: id, Scope: p.ID, Ordinal: -1}
	recent := cursor == "recent"
	older := strings.HasPrefix(cursor, codexDBOlderPrefix)
	descending := recent || older
	if cursor != "" && !recent {
		prefix := codexDBCursorPrefix
		if older {
			prefix = codexDBOlderPrefix
		}
		if !strings.HasPrefix(cursor, prefix) {
			return out, agent.ErrIdentity
		}
		b, e := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(cursor, prefix))
		if e != nil || json.Unmarshal(b, &c) != nil || c.Thread != id || c.Scope != p.ID || c.Ordinal < -1 || len(c.Turn) > 128 || len(c.Item) > 128 {
			return out, agent.ErrIdentity
		}
	}
	db, e := openCodexProjection(ctx, p)
	if e != nil {
		return out, e
	}
	defer db.Close()
	// Restrict by exact native thread, then only visible user/assistant items.
	// The update ordinal allows a projected message to be refreshed without
	// creating a new item ID. Never read unbounded JSON text from the database.
	query := "SELECT ord,turn_id,item_id,item_type,CASE WHEN length(CAST(item_json AS BLOB))<=? THEN item_json ELSE NULL END FROM (SELECT " + codexProjectionOrder + " AS ord,turn_id,item_id,item_type,item_json FROM thread_items WHERE thread_id=? AND item_type IN ('userMessage','agentMessage'))"
	args := []any{historyLineLimit, id}
	if !recent {
		op := ">"
		if older {
			op = "<"
		}
		query += " WHERE (ord" + op + "? OR (ord=? AND (turn_id" + op + "? OR (turn_id=? AND item_id" + op + "?))))"
		args = append(args, c.Ordinal, c.Ordinal, c.Turn, c.Turn, c.Item)
	}
	if descending {
		query += " ORDER BY ord DESC,turn_id DESC,item_id DESC LIMIT ?"
	} else {
		query += " ORDER BY ord,turn_id,item_id LIMIT ?"
	}
	args = append(args, historyPageItems+1)
	rows, e := db.QueryContext(ctx, query, args...)
	if e != nil {
		return out, agent.ErrUnsupported
	}
	defer rows.Close()
	total, count := 0, 0
	more := false
	newest := c
	for rows.Next() {
		if count == historyPageItems {
			more = true
			break
		}
		var ord int64
		var turn, item, typ string
		var raw sql.NullString
		if e = rows.Scan(&ord, &turn, &item, &typ, &raw); e != nil {
			return out, agent.ErrUnsupported
		}
		if ord < 0 || turn == "" || item == "" || len(turn) > 128 || len(item) > 128 {
			return out, agent.ErrIdentity
		}
		kind, text := "", ""
		if typ == "userMessage" {
			kind = "user"
		} else if typ == "agentMessage" {
			kind = "assistant"
		} else {
			return out, agent.ErrIdentity
		}
		if raw.Valid {
			var frame struct {
				Type    string `json:"type"`
				ID      string `json:"id"`
				Text    string `json:"text"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			}
			if json.Unmarshal([]byte(raw.String), &frame) != nil || frame.Type != typ || frame.ID != item {
				return out, agent.ErrIdentity
			}
			if kind == "user" {
				var parts []string
				for _, x := range frame.Content {
					if x.Type == "text" || x.Type == "Text" {
						parts = append(parts, x.Text)
					}
				}
				text = strings.Join(parts, "")
			} else {
				text = frame.Text
			}
		} else {
			text = "[message exceeds supported preview size]"
		}
		if strings.TrimSpace(text) != "" {
			text = safeHistoryText(text, 64<<10)
			if len(out.Items) > 0 && total+len(text) > historyPageBytes {
				more = true
				break
			}
			total += len(text)
			out.Items = append(out.Items, agent.Item{ID: "codex-db:" + turn + ":" + item, TurnID: turn, Type: kind, Text: text})
		}
		c.Ordinal = ord
		c.Turn = turn
		c.Item = item
		if count == 0 {
			newest = c
		}
		count++
	}
	if rows.Err() != nil {
		return out, agent.ErrUnavailable
	}
	encode := func(x codexDBCursor, prefix string) string {
		b, _ := json.Marshal(x)
		return prefix + base64.RawURLEncoding.EncodeToString(b)
	}
	if descending {
		for i, j := 0, len(out.Items)-1; i < j; i, j = i+1, j-1 {
			out.Items[i], out.Items[j] = out.Items[j], out.Items[i]
		}
		if recent {
			out.NextCursor = encode(newest, codexDBCursorPrefix)
		}
		if more && count > 0 {
			out.OlderCursor = encode(c, codexDBOlderPrefix)
		}
	} else {
		out.NextCursor = encode(c, codexDBCursorPrefix)
	}
	return out, nil
}
