// Package handoff records a local, cooperative, verified-release proof for one
// already-existing native ID. The Gateway and local source share the exclusive
// data-directory OS lock. This is not a claim about an uncooperative personal TUI.
package handoff

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jiejhong/JJRemote/internal/agent"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const Version = 1

var ErrProof = errors.New("controlled handoff proof unavailable or invalid")

type Receipt struct {
	Version         int       `json:"version"`
	Engine          string    `json:"engine"`
	NativeID        string    `json:"nativeId"`
	ProfileRef      string    `json:"profileRef"`
	ProfilePath     string    `json:"profilePath"`
	Cwd             string    `json:"cwd"`
	LabSessionID    string    `json:"labSessionId"`
	BindingID       string    `json:"bindingId"`
	CLIVersion      string    `json:"cliVersion"`
	SourceRequestID string    `json:"sourceRequestId"`
	SourcePID       int       `json:"sourcePid"`
	ClosedAt        time.Time `json:"closedAt"`
}

func same(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
func canonicalDir(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	s, e := os.Lstat(path)
	if e != nil || !s.IsDir() || s.Mode()&os.ModeSymlink != 0 {
		return false
	}
	r, e := filepath.EvalSymlinks(path)
	return e == nil && same(r, path)
}
func profilePath(data, engine, id string) string {
	switch engine {
	case "codex":
		return filepath.Join(data, "codex-profile")
	case "opencode":
		return filepath.Join(data, "opencode-profile", "home", "data", "opencode")
	case "claude":
		return filepath.Join(data, "claude-profile", id, "native")
	}
	return ""
}
func key(engine, id string) string {
	v := sha256.Sum256([]byte(engine + "\x00" + id))
	return hex.EncodeToString(v[:]) + ".json"
}
func validID(s string) bool {
	if len(s) < 1 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
func matches(r Receipt, data string, b agent.Binding) bool {
	return r.Version == Version && r.Engine == b.Engine && r.NativeID == b.ThreadID && r.ProfileRef == b.ProfileRef && r.Cwd == b.Cwd && r.LabSessionID == b.SessionID && r.BindingID == b.ID && r.CLIVersion == b.CLIVersion && validID(r.SourceRequestID) && r.SourcePID > 0 && !r.ClosedAt.IsZero() && r.ClosedAt.Before(time.Now().Add(time.Minute)) && same(r.ProfilePath, profilePath(data, b.Engine, b.ThreadID)) && canonicalDir(r.ProfilePath) && canonicalDir(r.Cwd)
}

// WriteReleased is called only after the exact local source request completed
// and all owned native child processes have been verified exited. It is not a
// network endpoint, and must be invoked under the same data-directory OS lock.
func WriteReleased(data string, b agent.Binding, requestID string) error {
	if !validID(b.ThreadID) || !validID(b.SessionID) || !validID(b.ID) || !validID(requestID) {
		return ErrProof
	}
	root := filepath.Join(data, "handoff")
	if e := os.MkdirAll(root, 0700); e != nil {
		return e
	}
	info, e := os.Lstat(root)
	if e != nil || !canonicalDir(root) || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return ErrProof
	}
	r := Receipt{Version: Version, Engine: b.Engine, NativeID: b.ThreadID, ProfileRef: b.ProfileRef, ProfilePath: profilePath(data, b.Engine, b.ThreadID), Cwd: b.Cwd, LabSessionID: b.SessionID, BindingID: b.ID, CLIVersion: b.CLIVersion, SourceRequestID: requestID, SourcePID: os.Getpid(), ClosedAt: time.Now().UTC()}
	if !matches(r, data, b) {
		return ErrProof
	}
	dest := filepath.Join(root, key(b.Engine, b.ThreadID))
	// The proof is intentionally replaceable only by a later successful local
	// source run; use a fresh private file and atomic rename.
	if s, e := os.Lstat(dest); e == nil && (!s.Mode().IsRegular() || s.Mode()&os.ModeSymlink != 0) {
		return ErrProof
	}
	f, e := os.CreateTemp(root, ".released-")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = json.NewEncoder(f).Encode(r); e == nil {
		e = f.Sync()
	}
	if x := f.Close(); e == nil {
		e = x
	}
	if e != nil {
		return e
	}
	return os.Rename(tmp, dest)
}
func read(data, engine, id string) (Receipt, error) {
	var r Receipt
	if !validID(id) {
		return r, ErrProof
	}
	root := filepath.Join(data, "handoff")
	if !canonicalDir(root) {
		return r, ErrProof
	}
	path := filepath.Join(root, key(engine, id))
	before, e := os.Lstat(path)
	if e != nil || !before.Mode().IsRegular() || before.Size() > 8192 || (runtime.GOOS != "windows" && before.Mode().Perm()&0077 != 0) {
		return r, ErrProof
	}
	f, e := os.Open(path)
	if e != nil {
		return r, ErrProof
	}
	defer f.Close()
	after, e := f.Stat()
	if e != nil || !os.SameFile(before, after) {
		return r, ErrProof
	}
	d := json.NewDecoder(io.LimitReader(f, 8193))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF {
		return Receipt{}, ErrProof
	}
	return r, nil
}

// CheckReleased is called by the Gateway while it holds the same data lock.
// The recorded local source process must also have actually exited.
func CheckReleased(data string, b agent.Binding) (Receipt, bool) {
	r, e := read(data, b.Engine, b.ThreadID)
	if e != nil || !matches(r, data, b) || !processExited(r.SourcePID) {
		return Receipt{}, false
	}
	return r, true
}

// RequireRelease marks this exact ID as governed by the local handoff gate.
// A failed/crashed source leaves the guard set and no valid release receipt;
// it cannot silently revert to an ordinary managed debugger.
func RequireRelease(data, engine, id string) error {
	if !validID(id) || profilePath(data, engine, id) == "" {
		return ErrProof
	}
	root := filepath.Join(data, "handoff")
	if e := os.MkdirAll(root, 0700); e != nil {
		return e
	}
	st, e := os.Lstat(root)
	if e != nil || !canonicalDir(root) || (runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		return ErrProof
	}
	marker := filepath.Join(root, key(engine, id)+".required")
	f, e := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e == nil {
		if _, e = f.WriteString("controlled-source-v1\n"); e == nil {
			e = f.Sync()
		}
		_ = f.Close()
		if e != nil {
			return e
		}
	} else if x, err := os.Lstat(marker); err != nil || !x.Mode().IsRegular() {
		return ErrProof
	}
	dest := filepath.Join(root, key(engine, id))
	if x, e := os.Lstat(dest); e == nil {
		if !x.Mode().IsRegular() {
			return ErrProof
		}
		if e = os.Remove(dest); e != nil {
			return e
		} // only the earlier local release receipt
	} else if !os.IsNotExist(e) {
		return e
	}
	return nil
}
func NeedsProof(data, engine, id string) bool {
	if data == "" || !validID(id) {
		return false
	}
	// Fail closed on malformed/redirected handoff state.
	root := filepath.Join(data, "handoff")
	if _, e := os.Lstat(root); os.IsNotExist(e) {
		return false
	}
	if !canonicalDir(root) {
		return true
	}
	_, e := os.Lstat(filepath.Join(root, key(engine, id)+".required"))
	return !os.IsNotExist(e)
}
