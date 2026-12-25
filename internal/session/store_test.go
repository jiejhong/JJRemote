package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jiejhong/JJRemote/internal/plugin"
)

func TestConcurrentEventSequenceAndPagination(t *testing.T) {
	r, _ := plugin.Builtins()
	s, e := Open(filepath.Join(t.TempDir(), "db"), r)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ctx := context.Background()
	a, e := s.Create(ctx, "Concurrent")
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.AddPanel(ctx, a.ID, "demo.echo", json.RawMessage(`{}`))
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 104)
	for i := 0; i < 104; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Invoke(ctx, a.ID, p.ID, "demo.echo", json.RawMessage(`{"text":"x"}`))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	p1, e := s.Events(ctx, a.ID, 0)
	if e != nil {
		t.Fatal(e)
	}
	p2, e := s.Events(ctx, a.ID, 100)
	if e != nil {
		t.Fatal(e)
	}
	if len(p1.Events) != 100 || !p1.HasMore || len(p2.Events) != 6 || p2.HasMore || p2.LatestSeq != 106 {
		t.Fatal("pagination or latest sequence incorrect")
	}
	rows := append(p1.Events, p2.Events...)
	for i, ev := range rows {
		if ev.Seq != int64(i+1) || ev.SessionID != a.ID {
			t.Fatal("non-contiguous events")
		}
	}
}
