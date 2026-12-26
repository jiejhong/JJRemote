package artifact

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"
)

const MaxChunk int64 = 16 << 20
const MaxText = 256 << 10
const MaxPreview int64 = 64 << 20
const listLimit = 1024
const pageSize = 64
const maxRoots = 64

type RootSpec struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	SessionID       string `json:"sessionId"`
	Engine          string `json:"engine,omitempty"`
	ProfileScopeID  string `json:"profileScopeId,omitempty"`
	NativeSessionID string `json:"nativeSessionId,omitempty"`
	Path            string `json:"path"`
}
type config struct {
	Roots []RootSpec `json:"roots"`
}
type View struct {
	SessionID, Engine, ProfileScopeID, NativeSessionID string
	// Owner sees only authorized roots within the exact LabSession. Scoped
	// principals must have an exact live native connection for each access.
	Owner    bool
	External bool
}
type root struct {
	spec RootSpec
	key  string
}
type Service struct {
	roots  map[string]root
	secret [32]byte
}

type entryID struct {
	Root    string `json:"r"`
	Rel     string `json:"p"`
	Kind    string `json:"k"`
	Version string `json:"v"`
}
type Item struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Modified string `json:"modified,omitempty"`
	MIME     string `json:"mime,omitempty"`
	Preview  string `json:"preview,omitempty"`
}
type Page struct {
	Items      []Item `json:"items"`
	NextCursor int    `json:"nextCursor,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}
type Text struct {
	Item      Item   `json:"item"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

var sessionID = regexp.MustCompile("^[0-9a-f]{32}$")
var simpleID = regexp.MustCompile("^[A-Za-z0-9_-]{1,128}$")

func containsPath(root, path string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
func forbiddenRoot(p string) bool {
	v := strings.ToLower(strings.ReplaceAll(filepath.Clean(p), "\u005c", "/"))
	// Broad personal/system directories are not artifact roots. Choose a child
	// directory used specifically as a curated export boundary.
	switch strings.ToLower(filepath.Base(p)) {
	case "desktop", "documents", "downloads", "users", "home", "tmp", "temp", "code", "source", "src", "projects":
		return true
	}
	for _, part := range strings.Split(v, "/") {
		switch part {
		case ".codex", ".claude", ".opencode", ".ssh", ".git", ".gnupg", ".config", "keychains", "appdata", "windows", "proc", "sys", "etc", "node_modules", "credentials", "secrets":
			return true
		}
	}
	return false
}

// Refuse a repository root even when its absolute path was supplied by the
// operator. Configure a curated export/outputs subdirectory, not a code tree.
func repositoryRoot(p string) bool {
	for _, marker := range []string{".git", ".hg", ".svn", "go.mod", "Cargo.toml", "package.json", "pyproject.toml", "CMakeLists.txt"} {
		if _, e := os.Lstat(filepath.Join(p, marker)); e == nil || !errors.Is(e, os.ErrNotExist) {
			return true
		}
	}
	return false
}

func repositoryMarker(name string) bool {
	switch strings.ToLower(name) {
	case ".git", ".hg", ".svn", "go.mod", "cargo.toml", "package.json", "pyproject.toml", "cmakelists.txt":
		return true
	}
	return false
}

func Load(path, dataRoot string) (*Service, error) {
	s := &Service{roots: map[string]root{}}
	if _, e := rand.Read(s.secret[:]); e != nil {
		return nil, e
	}
	if path == "" {
		return s, nil
	}
	if !filepath.IsAbs(path) {
		return nil, ErrInvalid
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, ErrDenied
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, ErrDenied
	}
	defer f.Close()
	current, e := f.Stat()
	if e != nil || !os.SameFile(info, current) {
		return nil, ErrDenied
	}
	raw, e := io.ReadAll(io.LimitReader(f, 65537))
	if e != nil || len(raw) > 65536 {
		return nil, ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var c config
	if dec.Decode(&c) != nil || dec.Decode(&struct{}{}) != io.EOF || len(c.Roots) > maxRoots {
		return nil, ErrInvalid
	}
	home, _ := os.UserHomeDir()
	if h, e := filepath.EvalSymlinks(home); e == nil {
		home = h
	}
	cfg, e := filepath.EvalSymlinks(path)
	if e != nil {
		return nil, ErrDenied
	}
	for _, spec := range c.Roots {
		if !simpleID.MatchString(spec.ID) || (spec.SessionID != "" && !sessionID.MatchString(spec.SessionID)) || !utf8.ValidString(spec.Label) || strings.TrimSpace(spec.Label) == "" || len(spec.Label) > 120 || !filepath.IsAbs(spec.Path) || filepath.Clean(spec.Path) != spec.Path {
			return nil, ErrInvalid
		}
		if _, ok := s.roots[spec.ID]; ok {
			return nil, ErrInvalid
		}
		if spec.SessionID == "" || spec.Engine != "" || spec.ProfileScopeID != "" || spec.NativeSessionID != "" {
			if (spec.Engine != "codex" && spec.Engine != "opencode" && spec.Engine != "claude") || !simpleID.MatchString(spec.ProfileScopeID) || !simpleID.MatchString(spec.NativeSessionID) || (spec.SessionID != "" && spec.ProfileScopeID != "jjremote-"+spec.Engine) || (spec.SessionID == "" && spec.ProfileScopeID == "jjremote-"+spec.Engine) {
				return nil, ErrInvalid
			}
		}
		canonical, e := filepath.EvalSymlinks(spec.Path)
		if e != nil || !samePath(canonical, spec.Path) || forbiddenRoot(canonical) || samePath(canonical, filepath.Dir(canonical)) || (home != "" && containsPath(canonical, home)) || containsPath(canonical, cfg) || repositoryRoot(canonical) {
			return nil, ErrDenied
		}
		if dataRoot != "" {
			// Never expose the Gateway token/database/config/profile. Dedicated
			// session-artifact children are the only eligible roots inside data.
			if containsPath(canonical, dataRoot) {
				return nil, ErrDenied
			}
			if containsPath(dataRoot, canonical) && (spec.SessionID == "" || !containsPath(filepath.Join(dataRoot, "artifacts", spec.SessionID), canonical)) {
				return nil, ErrDenied
			}
		}
		for _, previous := range s.roots {
			if containsPath(canonical, previous.spec.Path) || containsPath(previous.spec.Path, canonical) {
				return nil, ErrDenied
			}
		}
		rf, e := openAbsolute(canonical)
		if e != nil {
			return nil, ErrDenied
		}
		m, e := fileIdentity(rf)
		closeFile(rf)
		if e != nil || !m.dir {
			return nil, ErrDenied
		}
		spec.Path = canonical
		s.roots[spec.ID] = root{spec, m.key}
	}
	return s, nil
}
func (v View) allows(r root) bool {
	exact := v.Engine != "" && v.Engine == r.spec.Engine && v.ProfileScopeID == r.spec.ProfileScopeID && v.NativeSessionID == r.spec.NativeSessionID && v.NativeSessionID != ""
	if v.External {
		return v.SessionID == "" && r.spec.SessionID == "" && exact
	}
	return v.SessionID != "" && v.SessionID == r.spec.SessionID && (v.Owner || exact)
}
func (s *Service) sign(id entryID) string {
	b, _ := json.Marshal(id)
	mac := hmac.New(sha256.New, s.secret[:])
	mac.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (s *Service) resolve(v View, token string) (root, entryID, error) {
	if len(token) > 4096 {
		return root{}, entryID{}, ErrDenied
	}
	p := strings.Split(token, ".")
	if len(p) != 2 {
		return root{}, entryID{}, ErrDenied
	}
	b, e := base64.RawURLEncoding.DecodeString(p[0])
	if e != nil {
		return root{}, entryID{}, ErrDenied
	}
	sig, e := base64.RawURLEncoding.DecodeString(p[1])
	if e != nil {
		return root{}, entryID{}, ErrDenied
	}
	mac := hmac.New(sha256.New, s.secret[:])
	mac.Write(b)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return root{}, entryID{}, ErrDenied
	}
	var id entryID
	if json.Unmarshal(b, &id) != nil {
		return root{}, entryID{}, ErrDenied
	}
	r, ok := s.roots[id.Root]
	if !ok || !v.allows(r) {
		return root{}, entryID{}, ErrDenied
	}
	return r, id, nil
}
func volume(key string) string { return strings.SplitN(key, ":", 2)[0] }
func openExact(r root, id entryID) (*os.File, fileMeta, error) {
	parts, e := splitRelative(id.Rel)
	if e != nil {
		return nil, fileMeta{}, e
	}
	if id.Kind != "dir" && id.Kind != "file" {
		return nil, fileMeta{}, ErrDenied
	}
	if id.Kind == "file" && (len(parts) == 0 || !allowedFile(parts[len(parts)-1])) {
		return nil, fileMeta{}, ErrDenied
	}
	f, e := openAbsolute(r.spec.Path)
	if e != nil {
		return nil, fileMeta{}, ErrChanged
	}
	m, e := fileIdentity(f)
	if e != nil || m.key != r.key {
		closeFile(f)
		return nil, fileMeta{}, ErrChanged
	}
	for i, p := range parts {
		child, e := openChild(f, p, i < len(parts)-1 || id.Kind == "dir")
		closeFile(f)
		if e != nil {
			return nil, fileMeta{}, ErrChanged
		}
		f = child
		m, e = fileIdentity(f)
		if e != nil || volume(m.key) != volume(r.key) {
			closeFile(f)
			return nil, fileMeta{}, ErrDenied
		}
	}
	if m.dir != (id.Kind == "dir") || m.version() != id.Version {
		closeFile(f)
		return nil, fileMeta{}, ErrChanged
	}
	return f, m, nil
}
func (s *Service) List(v View, dir string, cursor int) (Page, error) {
	page := Page{Items: []Item{}}
	if dir == "" {
		if cursor != 0 {
			return page, ErrInvalid
		}
		for _, r := range s.roots {
			if v.allows(r) {
				page.Items = append(page.Items, Item{ID: s.sign(entryID{r.spec.ID, "", "dir", r.key}), Name: r.spec.Label, Kind: "dir"})
			}
		}
		sort.Slice(page.Items, func(i, j int) bool { return page.Items[i].Name < page.Items[j].Name })
		return page, nil
	}
	if cursor < 0 || cursor > listLimit {
		return page, ErrInvalid
	}
	r, id, e := s.resolve(v, dir)
	if e != nil {
		return page, e
	}
	if id.Kind != "dir" {
		return page, ErrInvalid
	}
	f, _, e := openExact(r, id)
	if e != nil {
		return page, e
	}
	defer f.Close()
	entries, e := f.ReadDir(listLimit + 1)
	if e != nil && !errors.Is(e, io.EOF) {
		return page, ErrUnavailable
	}
	for _, entry := range entries {
		if repositoryMarker(entry.Name()) {
			return page, ErrDenied
		}
	}
	if len(entries) > listLimit {
		entries = entries[:listLimit]
		page.Truncated = true
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for i := cursor; i < len(entries); i++ {
		x := entries[i]
		name := x.Name()
		if !safeName(name) || x.Type()&os.ModeSymlink != 0 || (!x.IsDir() && !allowedFile(name)) {
			continue
		}
		rel := name
		if id.Rel != "" {
			rel = id.Rel + "/" + name
		}
		if _, e = splitRelative(rel); e != nil {
			continue
		}
		child, e := openChild(f, name, x.IsDir())
		if e != nil {
			continue
		}
		m, e := fileIdentity(child)
		closeFile(child)
		if e != nil || volume(m.key) != volume(r.key) {
			continue
		}
		kind := "file"
		if m.dir {
			kind = "dir"
		}
		item := Item{ID: s.sign(entryID{r.spec.ID, rel, kind, m.version()}), Name: name, Kind: kind, Size: m.size, Modified: m.time()}
		if m.dir {
			item.Size = 0
		}
		page.Items = append(page.Items, item)
		if len(page.Items) == pageSize {
			if i+1 < len(entries) {
				page.NextCursor = i + 1
			}
			break
		}
	}
	return page, nil
}
func classify(name string, sample []byte, size int64) (string, string) {
	detected := http.DetectContentType(sample)
	ext := strings.ToLower(filepath.Ext(name))
	want := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".mp4": "video/mp4", ".webm": "video/webm"}[ext]
	if want != "" && detected == want {
		if strings.HasPrefix(detected, "image/") {
			if size <= MaxPreview {
				return detected, "image"
			}
			return detected, ""
		} else {
			if size <= MaxPreview {
				return detected, "video"
			}
			return detected, ""
		}
	}
	switch ext {
	case ".txt", ".md", ".csv":
		if bytes.IndexByte(sample, 0) < 0 && (utf8.Valid(sample) || len(sample) == 512) {
			return "text/plain", "text"
		}
	}
	if m := mime.TypeByExtension(ext); m != "" {
		return m, ""
	}
	return "application/octet-stream", ""
}

// Open validates exact version and scope before returning a handle. No absolute
// or arbitrary relative path is accepted from clients.
func (s *Service) Open(v View, token string) (*os.File, Item, error) {
	r, id, e := s.resolve(v, token)
	if e != nil {
		return nil, Item{}, e
	}
	if id.Kind != "file" {
		return nil, Item{}, ErrInvalid
	}
	f, m, e := openExact(r, id)
	if e != nil {
		return nil, Item{}, e
	}
	sample := make([]byte, 512)
	n, e := f.Read(sample)
	if e != nil && !errors.Is(e, io.EOF) {
		closeFile(f)
		return nil, Item{}, ErrChanged
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		closeFile(f)
		return nil, Item{}, ErrChanged
	}
	name := filepath.Base(filepath.FromSlash(id.Rel))
	typ, preview := classify(name, sample[:n], m.size)
	return f, Item{ID: token, Name: name, Kind: "file", Size: m.size, Modified: m.time(), MIME: typ, Preview: preview}, nil
}

// VerifyHandle detects in-place edits during a bounded read, before those
// bytes are returned. A replacement at the pathname cannot change this open
// descriptor, and an altered version requires the caller to select again.
func (s *Service) VerifyHandle(v View, token string, f *os.File) error {
	_, id, e := s.resolve(v, token)
	if e != nil {
		return e
	}
	m, e := fileIdentity(f)
	if e != nil || m.dir || m.version() != id.Version {
		return ErrChanged
	}
	return nil
}
func (s *Service) Text(v View, id string) (Text, error) {
	f, item, e := s.Open(v, id)
	if e != nil {
		return Text{}, e
	}
	defer f.Close()
	if item.Preview != "text" {
		return Text{}, ErrInvalid
	}
	raw, e := io.ReadAll(io.LimitReader(f, MaxText))
	if e != nil {
		return Text{}, ErrChanged
	}
	if e = s.VerifyHandle(v, id, f); e != nil {
		return Text{}, e
	}
	return Text{Item: item, Text: strings.ToValidUTF8(string(raw), "�"), Truncated: item.Size > int64(len(raw))}, nil
}
