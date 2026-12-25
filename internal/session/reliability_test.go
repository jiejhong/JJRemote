package session

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jiejhong/JJRemote/internal/plugin"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestSharedProjectionFixture(t *testing.T) {
	raw, e := os.ReadFile("../../contracts/projection-v1.fixture.json")
	if e != nil {
		t.Fatal(e)
	}
	var v struct {
		Snapshot Snapshot
		Page     EventPage
		Expected struct {
			Watermark                 int64
			Closed                    bool
			Output, Status, RequestID string
		}
	}
	if e = json.Unmarshal(raw, &v); e != nil {
		t.Fatal(e)
	}
	if v.Snapshot.SchemaVersion != 1 || v.Snapshot.Watermark != v.Snapshot.Session.Seq || v.Page.SchemaVersion != 1 || v.Page.AfterSeq != v.Snapshot.Watermark || v.Page.SessionID != v.Snapshot.Session.ID {
		t.Fatal("wire contract")
	}
	for i, x := range v.Page.Events {
		if x.Seq != v.Page.AfterSeq+int64(i)+1 || x.ID != fmt.Sprintf("%s:%d", x.SessionID, x.Seq) {
			t.Fatal(x)
		}
		var p map[string]any
		_ = json.Unmarshal(x.Payload, &p)
		if p["projectionVersion"] != float64(1) {
			t.Fatal(p)
		}
	}
	if v.Page.LatestSeq != v.Expected.Watermark {
		t.Fatal(v)
	}
}
func TestSnapshotEventFenceConcurrent(t *testing.T) {
	ctx := context.Background()
	r, _ := plugin.Builtins()
	s, e := Open(filepath.Join(t.TempDir(), "db"), r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	x, _ := s.Create(ctx, "fixture")
	p, _ := s.AddPanel(ctx, x.ID, "demo.echo", json.RawMessage("{}"))
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 150; i++ {
			if e := s.SetClosed(ctx, x.ID, p.ID, i%2 == 0); e != nil {
				errs <- e
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			snap, e := s.Snapshot(ctx, x.ID)
			if e != nil {
				errs <- e
				return
			}
			if snap.Watermark != snap.Session.Seq || snap.Panels[0].Closed != (snap.Watermark%2 == 1) {
				errs <- fmt.Errorf("inconsistent snapshot %d %v", snap.Watermark, snap.Panels[0].Closed)
				return
			}
		}
	}()
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
	cursor := int64(0)
	total := 0
	for {
		page, e := s.Events(ctx, x.ID, cursor)
		if e != nil {
			t.Fatal(e)
		}
		for _, ev := range page.Events {
			cursor++
			if ev.Seq != cursor || ev.ID != fmt.Sprintf("%s:%d", x.ID, cursor) {
				t.Fatal(ev)
			}
			total++
		}
		if !page.HasMore {
			break
		}
	}
	if total != 152 {
		t.Fatal(total)
	}
}
