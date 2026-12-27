package portalview

import (
	"errors"
	"testing"
	"time"
)

func TestStatusAtBoundaries(t *testing.T) {
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	onlineFor, retainFor := 30*time.Second, 2*time.Minute
	for _, tc := range []struct {
		name string
		seen time.Time
		want State
	}{
		{"unknown", time.Time{}, Unknown},
		{"future", now.Add(time.Second), Unknown},
		{"fresh", now, Online},
		{"before boundary", now.Add(-onlineFor + time.Nanosecond), Online},
		{"offline", now.Add(-onlineFor), Offline},
		{"before expiry", now.Add(-retainFor + time.Nanosecond), Offline},
		{"expired", now.Add(-retainFor), Expired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := StatusAt(tc.seen, now, onlineFor, retainFor); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
	if got := StatusAt(now, now, 0, retainFor); got != Unknown {
		t.Fatalf("invalid online TTL: %s", got)
	}
	if got := StatusAt(now, now, onlineFor, onlineFor); got != Unknown {
		t.Fatalf("invalid retention: %s", got)
	}
}

func TestAdvance(t *testing.T) {
	now := time.Unix(100, 0)
	previous := Sample{ID: "fixture-a", Label: "Fixture", Revision: 7, SeenAt: now}
	next := Sample{ID: previous.ID, Label: "Renamed", Revision: 8, SeenAt: now.Add(time.Second)}
	if got, err := Advance(&previous, next); err != nil || got != next {
		t.Fatalf("advance: %v %v", got, err)
	}
	for _, tc := range []struct {
		name string
		next Sample
		want error
	}{
		{"duplicate", previous, ErrStale},
		{"old revision", Sample{previous.ID, previous.Label, 6, now.Add(time.Second)}, ErrStale},
		{"clock regression", Sample{previous.ID, previous.Label, 8, now.Add(-time.Second)}, ErrStale},
		{"wrong ID", Sample{"fixture-b", previous.Label, 8, now}, ErrID},
		{"blank label", Sample{previous.ID, "", 8, now}, ErrInvalid},
		{"control character", Sample{previous.ID, "bad\nlabel", 8, now}, ErrInvalid},
		{"missing timestamp", Sample{previous.ID, previous.Label, 8, time.Time{}}, ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Advance(&previous, tc.next); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	unknown := Sample{ID: "fixture-a", Label: "Fixture"}
	if _, err := Advance(nil, unknown); err != nil {
		t.Fatal(err)
	}
	if _, err := Advance(&unknown, previous); err != nil {
		t.Fatal(err)
	}
}

func TestProject(t *testing.T) {
	now := time.Unix(500, 0)
	samples := []Sample{
		{"b", "Same label", 4, now.Add(-time.Minute)},
		{"c", "Another label", 0, time.Time{}},
		{"a", "Same label", 9, now},
	}
	rows, err := Project(samples, now, 30*time.Second, 2*time.Minute)
	if err != nil || len(rows) != 3 {
		t.Fatalf("project: %v %v", rows, err)
	}
	for i, want := range []struct {
		id    string
		state State
	}{{"c", Unknown}, {"a", Online}, {"b", Offline}} {
		if rows[i].ID != want.id || rows[i].State != want.state {
			t.Fatalf("row %d: %+v", i, rows[i])
		}
	}
	if samples[0].ID != "b" {
		t.Fatal("projection mutated caller input")
	}
	if _, err := Project(append(samples, samples[0]), now, time.Second, time.Minute); !errors.Is(err, ErrID) {
		t.Fatalf("duplicate ID: %v", err)
	}
	if rows, err := Project(nil, now, time.Second, time.Minute); err != nil || len(rows) != 0 {
		t.Fatalf("empty projection: %v %v", rows, err)
	}
}
