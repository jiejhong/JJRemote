package handoff

import (
	"encoding/json"
	"github.com/jiejhong/JJRemote/internal/agent"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func fixtureBinding(root string) agent.Binding {
	return agent.Binding{ID: "binding-fixture", SessionID: "lab-fixture", NativeBinding: agent.NativeBinding{Engine: "codex", ThreadID: "00000000-0000-4000-8000-000000000001", ProfileRef: "jjremote-codex", CLIVersion: "fixture", Cwd: filepath.Join(root, "agent-workspaces", "lab-fixture")}}
}
func TestHandoffProcessExitAndInvalidation(t *testing.T) {
	if root := os.Getenv("JJREMOTE_HANDOFF_PROOF_TEST_ROOT"); root != "" {
		b := fixtureBinding(root)
		if e := RequireRelease(root, b.Engine, b.ThreadID); e != nil {
			t.Fatal(e)
		}
		if e := WriteReleased(root, b, "source-request-fixture"); e != nil {
			t.Fatal(e)
		}
		if _, ok := CheckReleased(root, b); ok {
			t.Fatal("live source process accepted")
		}
		return
	}
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	b := fixtureBinding(root)
	for _, d := range []string{b.Cwd, profilePath(root, b.Engine, b.ThreadID)} {
		if e = os.MkdirAll(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	if NeedsProof(root, b.Engine, b.ThreadID) {
		t.Fatal("unexpected required marker")
	}
	bin, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(bin, "-test.run=^TestHandoffProcessExitAndInvalidation$")
	cmd.Env = append(os.Environ(), "JJREMOTE_HANDOFF_PROOF_TEST_ROOT="+root)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("child: %v %s", e, out)
	}
	if !NeedsProof(root, b.Engine, b.ThreadID) {
		t.Fatal("gate lost")
	}
	if _, ok := CheckReleased(root, b); !ok {
		t.Fatal("exited local source rejected")
	}
	other := b
	other.ThreadID = "00000000-0000-4000-8000-000000000002"
	if _, ok := CheckReleased(root, other); ok {
		t.Fatal("wrong native ID accepted")
	}
	other = b
	other.Cwd = filepath.Join(root, "wrong")
	if _, ok := CheckReleased(root, other); ok {
		t.Fatal("wrong workspace accepted")
	}
	// A forged/mismatched proof cannot enable remote debug.
	file := filepath.Join(root, "handoff", key(b.Engine, b.ThreadID))
	r, e := read(root, b.Engine, b.ThreadID)
	if e != nil {
		t.Fatal(e)
	}
	r.BindingID = "different-binding"
	raw, _ := json.Marshal(r)
	if e = os.WriteFile(file, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, ok := CheckReleased(root, b); ok {
		t.Fatal("wrong binding accepted")
	}
	if e = RequireRelease(root, b.Engine, b.ThreadID); e != nil {
		t.Fatal(e)
	}
	if !NeedsProof(root, b.Engine, b.ThreadID) {
		t.Fatal("failed source gate lost")
	}
	if _, ok := CheckReleased(root, b); ok {
		t.Fatal("prior release survived invalidation")
	}
}
