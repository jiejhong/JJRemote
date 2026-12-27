// Package portalview projects already-approved display metadata into status rows.
// It is a pure offline model: it does not discover hosts, register nodes, accept
// network heartbeats, grant access, or create links to remote services.
package portalview

import (
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type State string

const (
	Unknown State = "unknown"
	Online  State = "online"
	Offline State = "offline"
	Expired State = "expired"
)

type Sample struct {
	ID       string
	Label    string
	Revision uint64
	SeenAt   time.Time
}

type Row struct {
	ID       string
	Label    string
	Revision uint64
	SeenAt   time.Time
	State    State
}

// StatusAt evaluates a display snapshot against a supplied clock. A future or
// unknown observation is never interpreted as evidence of an online host.
func StatusAt(seenAt, now time.Time, onlineFor, retainFor time.Duration) State {
	if seenAt.IsZero() || now.IsZero() || seenAt.After(now) ||
		onlineFor <= 0 || retainFor <= onlineFor {
		return Unknown
	}
	age := now.Sub(seenAt)
	switch {
	case age < onlineFor:
		return Online
	case age < retainFor:
		return Offline
	default:
		return Expired
	}
}

var (
	ErrInvalid = errors.New("invalid display sample")
	ErrStale   = errors.New("stale display sample")
	ErrID      = errors.New("display sample ID mismatch")
)

func validText(s string, max int) bool {
	if s == "" || len(s) > max || !utf8.ValidString(s) || strings.TrimSpace(s) != s {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func valid(s Sample) bool {
	return validText(s.ID, 128) && validText(s.Label, 256) &&
		(s.Revision == 0) == s.SeenAt.IsZero()
}

// Advance safely reduces a pair of local display snapshots. Reject duplicate
// or out-of-order revisions and time regression. This is not an identity
// verification mechanism; callers must never treat acceptance as authorization.
func Advance(previous *Sample, next Sample) (Sample, error) {
	if !valid(next) {
		return Sample{}, ErrInvalid
	}
	if previous == nil {
		return next, nil
	}
	if !valid(*previous) {
		return Sample{}, ErrInvalid
	}
	if previous.ID != next.ID {
		return Sample{}, ErrID
	}
	if next.Revision <= previous.Revision || next.SeenAt.Before(previous.SeenAt) {
		return Sample{}, ErrStale
	}
	return next, nil
}

// Project returns deterministic read-only presentation rows. Duplicate IDs
// are rejected rather than selected based on input order.
func Project(samples []Sample, now time.Time, onlineFor, retainFor time.Duration) ([]Row, error) {
	rows := make([]Row, 0, len(samples))
	seen := make(map[string]struct{}, len(samples))
	for _, s := range samples {
		if !valid(s) {
			return nil, ErrInvalid
		}
		if _, ok := seen[s.ID]; ok {
			return nil, ErrID
		}
		seen[s.ID] = struct{}{}
		rows = append(rows, Row{ID: s.ID, Label: s.Label, Revision: s.Revision,
			SeenAt: s.SeenAt, State: StatusAt(s.SeenAt, now, onlineFor, retainFor)})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Label == rows[j].Label {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].Label < rows[j].Label
	})
	return rows, nil
}
