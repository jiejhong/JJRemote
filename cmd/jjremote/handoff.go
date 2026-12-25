package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/jiejhong/JJRemote/internal/agent"
	"github.com/jiejhong/JJRemote/internal/agenthub"
	"github.com/jiejhong/JJRemote/internal/handoff"
	"github.com/jiejhong/JJRemote/internal/session"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type sourceOptions struct {
	engine, nativeID, labID string
	confirm                 bool
}

func (o sourceOptions) enabled() bool {
	return o.engine != "" || o.nativeID != "" || o.labID != "" || o.confirm
}
func (o sourceOptions) valid() bool {
	return (o.engine == "codex" || o.engine == "opencode" || o.engine == "claude") && o.nativeID != "" && o.labID != "" && o.confirm
}

// runHandoffSource is a local operator command, never a network endpoint.
// run() already holds the data-directory OS lock for the entire operation.
// The only native input is explicit stdin supplied by the local operator.
func runHandoffSource(ctx context.Context, data string, store *session.Store, hub *agenthub.Hub, o sourceOptions, input io.Reader) error {
	if !o.valid() || hub == nil {
		return errors.New("explicit existing-session local source options and confirmation required")
	}
	engines := hub.Engines()
	if len(engines) != 1 || engines[0] != o.engine {
		return errors.New("enable exactly the selected native adapter for local handoff")
	}
	// Read only a bounded operator-provided entry. No ambient prompt or generated task.
	raw, e := io.ReadAll(io.LimitReader(input, 8193))
	if e != nil || len(raw) > 8192 || strings.TrimSpace(string(raw)) == "" {
		return errors.New("explicit non-empty local source input (max 8192 bytes) required")
	}
	text := strings.TrimRight(string(raw), "\r\n")
	if strings.TrimSpace(text) == "" {
		return errors.New("empty handoff source input")
	}
	scope := "jjremote-" + o.engine
	if _, e = store.Snapshot(ctx, o.labID); e != nil {
		return e
	}
	b, e := store.FindNativeBinding(ctx, o.engine, scope, o.nativeID)
	if e == nil && b.SessionID != o.labID {
		return agent.ErrIdentity
	}
	if e != nil && !errors.Is(e, session.ErrNotFound) {
		return e
	}
	// Set the fail-closed gate before any native attachment/request.
	if e = handoff.RequireRelease(data, o.engine, o.nativeID); e != nil {
		return e
	}
	if e == nil && b.ID != "" {
		b, e = hub.ResolveNative(ctx, o.engine, scope, o.nativeID, o.labID, "debug")
	} else {
		b, e = hub.Bind(ctx, o.labID, "attach", o.nativeID, "Controlled handoff", o.engine)
	}
	if e != nil {
		return e
	}
	if b.ThreadID != o.nativeID || b.Engine != o.engine || b.ProfileRef != scope || b.SessionID != o.labID || filepath.Clean(b.Cwd) != filepath.Clean(filepath.Join(data, "agent-workspaces", o.labID)) {
		return agent.ErrIdentity
	}
	for _, r := range b.Requests {
		switch r.Status {
		case "starting", "running", "interrupting", "uncertain":
			return agent.ErrBusy
		}
	}
	var rb [16]byte
	if _, e = rand.Read(rb[:]); e != nil {
		return e
	}
	rid := hex.EncodeToString(rb[:])
	if _, fresh, e := hub.Send(ctx, b.SessionID, b.ID, rid, text); e != nil || !fresh {
		if e != nil {
			return e
		}
		return agent.ErrIdentity
	}
	deadline := time.NewTicker(100 * time.Millisecond)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			r, e := store.AgentRequest(ctx, b.SessionID, b.ID, rid)
			if e != nil {
				return e
			}
			switch r.Status {
			case "completed":
				if r.NativeTurnID == "" {
					return agent.ErrUncertain
				}
				if e = hub.CloseVerified(); e != nil {
					return e
				}
				if e = handoff.WriteReleased(data, b, rid); e != nil {
					return e
				}
				fmt.Fprintln(os.Stdout, "Controlled native source completed; verified release recorded. Start Gateway only after this process exits.")
				return nil
			case "failed", "interrupted", "uncertain":
				return agent.ErrUncertain
			}
		}
	}
}
