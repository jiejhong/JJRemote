package artifact

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const sa = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const sb = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
const native = "01a2aab4-ba8b-7c71-9b05-a0344a73ec27"

func canonicalTemp(t *testing.T) string {
	t.Helper()
	p, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func put(t *testing.T, path, content string) {
	t.Helper()
	if e := os.WriteFile(path, []byte(content), 0600); e != nil {
		t.Fatal(e)
	}
}
func mkdir(t *testing.T, path string) {
	t.Helper()
	if e := os.MkdirAll(path, 0700); e != nil {
		t.Fatal(e)
	}
}
func writeConfig(t *testing.T, path string, specs []RootSpec) {
	t.Helper()
	b, e := json.Marshal(config{Roots: specs})
	if e != nil {
		t.Fatal(e)
	}
	put(t, path, string(b))
}
func find(t *testing.T, p Page, name string) Item {
	t.Helper()
	for _, i := range p.Items {
		if i.Name == name {
			return i
		}
	}
	t.Fatalf("missing %q in %v", name, p.Items)
	return Item{}
}

func TestExactScopesSafeHandlesAndFileVersions(t *testing.T) {
	tmp := canonicalTemp(t)
	a, b, c, outside, data := filepath.Join(tmp, "a"), filepath.Join(tmp, "b"), filepath.Join(tmp, "owner"), filepath.Join(tmp, "outside"), filepath.Join(tmp, "gateway-data")
	for _, p := range []string{a, b, c, outside, data} {
		mkdir(t, p)
	}
	put(t, filepath.Join(a, "note.txt"), "A ONLY")
	put(t, filepath.Join(a, "page.html"), "<script>throw Error('never execute')</script>")
	put(t, filepath.Join(a, "source.go"), "package hidden")
	put(t, filepath.Join(a, "api-token.txt"), "synthetic secret")
	put(t, filepath.Join(a, "passwords.txt"), "synthetic secret")
	put(t, filepath.Join(a, ".private"), "hidden")
	put(t, filepath.Join(a, "owner-token"), "synthetic secret")
	put(t, filepath.Join(b, "note.txt"), "B ONLY")
	put(t, filepath.Join(c, "note.txt"), "OWNER ONLY")
	put(t, filepath.Join(outside, "secret.txt"), "OUTSIDE")
	mkdir(t, filepath.Join(a, "folder"))
	put(t, filepath.Join(a, "folder", "nested.txt"), "NESTED")
	if e := os.Link(filepath.Join(outside, "secret.txt"), filepath.Join(a, "hardlink.txt")); e != nil {
		t.Fatalf("fixture hardlink: %v", e)
	}
	if e := os.Symlink(outside, filepath.Join(a, "symlink")); e != nil {
		if runtime.GOOS == "windows" {
			junction := filepath.Join(a, "symlink")
			if _, e := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", junction, outside).CombinedOutput(); e != nil {
				t.Log("junction unavailable; link/reparse validation still covered in code")
			} else {
				defer os.Remove(junction)
			}
		} else {
			t.Fatal(e)
		}
	}
	cfg := filepath.Join(tmp, "config.json")
	writeConfig(t, cfg, []RootSpec{{ID: "a", Label: "Alpha", SessionID: sa, Engine: "codex", ProfileScopeID: "jjremote-codex", NativeSessionID: native, Path: a}, {ID: "b", Label: "Beta", SessionID: sb, Path: b}, {ID: "owner", Label: "Owner files", SessionID: sa, Path: c}})
	s, e := Load(cfg, data)
	if e != nil {
		t.Fatal(e)
	}
	va, vb := View{SessionID: sa, Owner: true}, View{SessionID: sb, Owner: true}
	observer := View{SessionID: sa, Engine: "codex", ProfileScopeID: "jjremote-codex", NativeSessionID: native}
	roots, e := s.List(observer, "", 0)
	if e != nil || len(roots.Items) != 1 || roots.Items[0].Name != "Alpha" {
		t.Fatal(roots, e)
	}
	owner, e := s.List(va, "", 0)
	if e != nil || len(owner.Items) != 2 {
		t.Fatal(owner, e)
	}
	beta, e := s.List(vb, "", 0)
	if e != nil || len(beta.Items) != 1 {
		t.Fatal(beta, e)
	}
	oa := find(t, owner, "Owner files")
	if _, e = s.List(observer, oa.ID, 0); !errors.Is(e, ErrDenied) {
		t.Fatal("private owner root readable by observer", e)
	}
	if _, e = s.List(observer, beta.Items[0].ID, 0); !errors.Is(e, ErrDenied) {
		t.Fatal("other session root readable", e)
	}
	page, e := s.List(observer, roots.Items[0].ID, 0)
	if e != nil {
		t.Fatal(e)
	}
	if len(page.Items) != 2 {
		t.Fatalf("unexpected visible item(s): %+v", page.Items)
	}
	for _, x := range page.Items {
		if strings.Contains(strings.ToLower(x.Name), "hardlink") || strings.HasPrefix(x.Name, ".") || x.Name == "symlink" || x.Name == "owner-token" {
			t.Fatal(x.Name)
		}
	}
	file := find(t, page, "note.txt")
	out, e := s.Text(observer, file.ID)
	if e != nil || out.Text != "A ONLY" {
		t.Fatal(out, e)
	}
	if _, e = s.Text(vb, file.ID); !errors.Is(e, ErrDenied) {
		t.Fatal("cross session file", e)
	}
	if _, e = s.Text(View{SessionID: sa, Engine: "codex", ProfileScopeID: "jjremote-codex", NativeSessionID: "different"}, file.ID); !errors.Is(e, ErrDenied) {
		t.Fatal("foreign native scope", e)
	}
	if _, e = s.Text(observer, file.ID+"x"); !errors.Is(e, ErrDenied) {
		t.Fatal("forged id", e)
	}
	if _, e = s.Text(observer, s.sign(entryID{"a", "../outside/secret.txt", "file", "bad"})); !errors.Is(e, ErrDenied) {
		t.Fatal("traversal", e)
	}
	if _, e = s.Text(observer, s.sign(entryID{"a", "hardlink.txt", "file", "bad"})); e == nil {
		t.Fatal("hard link opened")
	}
	nested, e := s.List(observer, find(t, page, "folder").ID, 0)
	if e != nil {
		t.Fatal(e)
	}
	t1, e := s.Text(observer, find(t, nested, "nested.txt").ID)
	if e != nil || t1.Text != "NESTED" {
		t.Fatal(t1, e)
	}
	for _, blocked := range []string{"page.html", "source.go", "api-token.txt", "passwords.txt"} {
		if _, _, e := s.Open(observer, s.sign(entryID{"a", blocked, "file", "bad"})); !errors.Is(e, ErrDenied) {
			t.Fatal("blocked file accepted", blocked, e)
		}
	}
	// Same path, changed version: no implicit reuse of an already-selected ID.
	put(t, filepath.Join(a, "note.txt"), "A NEW VERSION")
	if _, e = s.Text(observer, file.ID); !errors.Is(e, ErrChanged) {
		t.Fatal("stale file version accepted", e)
	}
	// Replace the authorized directory with another directory at the same path.
	if e = os.Rename(a, a+".old"); e != nil {
		t.Fatal(e)
	}
	mkdir(t, a)
	put(t, filepath.Join(a, "different.txt"), "not originally authorized")
	if _, e = s.List(observer, roots.Items[0].ID, 0); !errors.Is(e, ErrChanged) {
		t.Fatal("replaced root accepted", e)
	}
}
func TestAllowlistAndBoundedPages(t *testing.T) {
	tmp := canonicalTemp(t)
	root := filepath.Join(tmp, "root")
	mkdir(t, root)
	data := filepath.Join(tmp, "data")
	mkdir(t, data)
	spec := RootSpec{ID: "a", Label: "A", SessionID: sa, Path: root}
	cfg := filepath.Join(tmp, "config.json")
	empty, e := Load("", data)
	if e != nil {
		t.Fatal(e)
	}
	p, e := empty.List(View{SessionID: sa, Owner: true}, "", 0)
	if e != nil || len(p.Items) != 0 {
		t.Fatal(p, e)
	}
	writeConfig(t, cfg, []RootSpec{spec, {ID: "duplicate", Label: "B", SessionID: sb, Path: root}})
	if _, e = Load(cfg, data); e == nil {
		t.Fatal("cross-session overlapping root")
	}
	writeConfig(t, cfg, []RootSpec{{ID: "data", Label: "data", SessionID: sa, Path: data}})
	if _, e = Load(cfg, data); e == nil {
		t.Fatal("gateway data root accepted")
	}
	for i := 0; i < 70; i++ {
		put(t, filepath.Join(root, strings.Repeat("x", i+1)+".txt"), "x")
	}
	writeConfig(t, cfg, []RootSpec{spec})
	if runtime.GOOS != "windows" {
		_ = os.Chmod(cfg, 0644)
		if _, e = Load(cfg, data); e == nil {
			t.Fatal("unsafe config mode")
		}
		_ = os.Chmod(cfg, 0600)
	}
	s, e := Load(cfg, data)
	if e != nil {
		t.Fatal(e)
	}
	v := View{SessionID: sa, Owner: true}
	p, e = s.List(v, "", 0)
	if e != nil {
		t.Fatal(e)
	}
	first, e := s.List(v, p.Items[0].ID, 0)
	if e != nil || len(first.Items) != pageSize || first.NextCursor == 0 {
		t.Fatal(first, e)
	}
	second, e := s.List(v, p.Items[0].ID, first.NextCursor)
	if e != nil || len(second.Items) != 6 {
		t.Fatal(second, e)
	}
}

func TestExternalExactScopeAndNoProjectRoot(t *testing.T) {
	tmp := canonicalTemp(t)
	a, b, repo := filepath.Join(tmp, "external-a"), filepath.Join(tmp, "external-b"), filepath.Join(tmp, "repo")
	for _, p := range []string{a, b, repo} {
		mkdir(t, p)
	}
	put(t, filepath.Join(a, "report.md"), "A REPORT")
	put(t, filepath.Join(b, "report.md"), "B REPORT")
	put(t, filepath.Join(repo, "go.mod"), "module fixture")
	mkdir(t, filepath.Join(a, "nested-repository"))
	put(t, filepath.Join(a, "nested-repository", "package.json"), "{}")
	put(t, filepath.Join(a, "nested-repository", "README.md"), "must not expose repository readme")
	cfg := filepath.Join(tmp, "allowlist.json")
	spec := RootSpec{ID: "a", Label: "A", Engine: "codex", ProfileScopeID: "existing-codex", NativeSessionID: native, Path: a}
	bad := spec
	bad.Path = repo
	writeConfig(t, cfg, []RootSpec{bad})
	if _, e := Load(cfg, ""); e == nil {
		t.Fatal("repository root accepted")
	}
	broad := filepath.Join(tmp, "Documents")
	mkdir(t, broad)
	bad.Path = broad
	writeConfig(t, cfg, []RootSpec{bad})
	if _, e := Load(cfg, ""); e == nil {
		t.Fatal("broad personal root accepted")
	}
	other := spec
	other.ID = "b"
	other.Label = "B"
	other.NativeSessionID = "different"
	other.Path = b
	writeConfig(t, cfg, []RootSpec{spec, other})
	s, e := Load(cfg, "")
	if e != nil {
		t.Fatal(e)
	}
	v := View{External: true, Engine: "codex", ProfileScopeID: "existing-codex", NativeSessionID: native}
	roots, e := s.List(v, "", 0)
	if e != nil || len(roots.Items) != 1 || roots.Items[0].Name != "A" {
		t.Fatal(roots, e)
	}
	page, e := s.List(v, roots.Items[0].ID, 0)
	if e != nil {
		t.Fatal(e)
	}
	item := find(t, page, "report.md")
	if _, e = s.List(v, find(t, page, "nested-repository").ID, 0); !errors.Is(e, ErrDenied) {
		t.Fatal("nested source repository visible", e)
	}
	for _, wrong := range []View{{SessionID: sa, Owner: true}, {Engine: "codex", ProfileScopeID: "existing-codex", NativeSessionID: native}, {External: true, Engine: "codex", ProfileScopeID: "existing-opencode", NativeSessionID: native}, {External: true, Engine: "codex", ProfileScopeID: "existing-codex", NativeSessionID: "different"}} {
		if _, _, e = s.Open(wrong, item.ID); !errors.Is(e, ErrDenied) {
			t.Fatal("wrong scope got file", wrong, e)
		}
	}
	got, e := s.Text(v, item.ID)
	if e != nil || got.Text != "A REPORT" {
		t.Fatal(got, e)
	}
}
