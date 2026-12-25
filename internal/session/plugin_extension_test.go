package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/jiejhong/JJRemote/internal/plugin"
)

// A second mock registers through the same manifest/dispatch contract; no
// gateway or session-store branch is needed for its ID.
func TestSecondMockStaticRegistration(t *testing.T) {
	e := plugin.DemoEntry()
	e.Manifest.ID = "demo.second"
	e.Manifest.Title = "Second mock"
	e.Manifest.Provider = "mock.second"
	e.Manifest.Capabilities = []string{"demo.second"}
	e.Invoke = func(_ json.RawMessage, method string, params json.RawMessage) (string, error) {
		if method != "demo.second" {
			return "", plugin.ErrUnsupported
		}
		return "SECOND", nil
	}
	r, err := plugin.New(plugin.DemoEntry(), e)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(t.TempDir(), "db"), r)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	a, err := s.Create(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.AddPanel(ctx, a.ID, "demo.second", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Invoke(ctx, a.ID, p.ID, "demo.echo", json.RawMessage(`{}`)); err != ErrUnsupported {
		t.Fatal("unlisted capability allowed")
	}
	reply, err := s.Invoke(ctx, a.ID, p.ID, "demo.second", json.RawMessage(`{}`))
	if err != nil || reply != "SECOND" {
		t.Fatal("generic dispatch failed")
	}
}
