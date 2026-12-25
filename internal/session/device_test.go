package session

import (
	"context"
	"encoding/json"
	"github.com/jiejhong/JJRemote/internal/plugin"
	"path/filepath"
	"testing"
)

func TestDeviceReceiptRestartAndJournal(t *testing.T) {
	ctx := context.Background()
	reg, _ := plugin.BuiltinsDevices()
	db := filepath.Join(t.TempDir(), "db")
	s, e := Open(db, reg)
	if e != nil {
		t.Fatal(e)
	}
	a, _ := s.Create(ctx, "A")
	p, e := s.AddPanel(ctx, a.ID, "device.uart", json.RawMessage(`{"targetId":"fixture"}`))
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DeviceStatus(ctx, a.ID, p.ID, "connected", "writer", ""); e != nil {
		t.Fatal(e)
	}
	id := "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	r, fresh, e := s.BeginDeviceWrite(ctx, a.ID, p.ID, id, []byte("PING"), DeviceLog{RunID: "run-a", MonoNS: 1})
	if e != nil || !fresh || r.Status != "dispatching" {
		t.Fatal(r, e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(db, reg)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.ResetDevices(ctx); e != nil {
		t.Fatal(e)
	}
	r, e = s.DeviceReceipt(ctx, a.ID, p.ID, id)
	if e != nil || r.Status != "uncertain" {
		t.Fatal(r, e)
	}
	r, fresh, e = s.BeginDeviceWrite(ctx, a.ID, p.ID, id, []byte("PING"), DeviceLog{RunID: "run-b", MonoNS: 1})
	if e != nil || fresh || r.Status != "uncertain" {
		t.Fatal("replayed uncertain write", r, e)
	}
	d, e := s.Device(ctx, a.ID, p.ID)
	if e != nil || d.Status != "disconnected" || d.Mode != "" {
		t.Fatal(d, e)
	}
	page, e := s.DeviceLogs(ctx, a.ID, p.ID, 0)
	if e != nil || len(page.Logs) != 2 || page.Logs[1].RequestID != id || page.Logs[1].Direction != "error" {
		t.Fatal(page, e)
	}
	other, _ := s.Create(ctx, "B")
	if _, e = s.DeviceLogs(ctx, other.ID, p.ID, 0); e != ErrNotFound {
		t.Fatal("cross-session audit exposed", e)
	}
	snap, e := s.Snapshot(ctx, a.ID)
	if e != nil || snap.Devices[0].LogSeq != 2 || snap.Watermark != snap.Session.Seq {
		t.Fatal(snap, e)
	}
}
