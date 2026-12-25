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
	Owner bool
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
	for _, part := range strings.Split(v, "/") {
		switch part {
		case ".codex", ".claude", ".opencode", ".ssh", ".git", ".gnupg", ".config", "keychains":
			return true
		}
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
		if !simpleID.MatchString(spec.ID) || !sessionID.MatchString(spec.SessionID) || !utf8.ValidString(spec.Label) || strings.TrimSpace(spec.Label) == "" || len(spec.Label) > 120 || !filepath.IsAbs(spec.Path) || filepath.Clean(spec.Path) != spec.Path {
			return nil, ErrInvalid
		}
		if _, ok := s.roots[spec.ID]; ok {
			return nil, ErrInvalid
		}
		if spec.Engine != "" || spec.ProfileScopeID != "" || spec.NativeSessionID != "" {
			if (spec.Engine != "codex" && spec.Engine != "opencode" && spec.Engine != "claude") || spec.ProfileScopeID != "jjremote-"+spec.Engine || !simpleID.MatchString(spec.NativeSessionID) {
				return nil, ErrInvalid
			}
		}
		canonical, e := filepath.EvalSymlinks(spec.Path)
		if e != nil || !samePath(canonical, spec.Path) || forbiddenRoot(canonical) || samePath(canonical, filepath.Dir(canonical)) || samePath(canonical, home) || containsPath(canonical, cfg) {
			return nil, ErrDenied
		}
		if dataRoot != "" {
			// Never expose the Gateway token/database/config/profile. Dedicated
			// session-artifact children are the only eligible roots inside data.
			if containsPath(canonical, dataRoot) {
				return nil, ErrDenied
			}
			if containsPath(dataRoot, canonical) && !containsPath(filepath.Join(dataRoot, "artifacts", spec.SessionID), canonical) {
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
	return v.SessionID == r.spec.SessionID && (v.Owner || (v.Engine != "" && v.Engine == r.spec.Engine && v.ProfileScopeID == r.spec.ProfileScopeID && v.NativeSessionID == r.spec.NativeSessionID && v.NativeSessionID != ""))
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
	if len(entries) > listLimit {
		entries = entries[:listLimit]
		page.Truncated = true
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for i := cursor; i < len(entries); i++ {
		x := entries[i]
		name := x.Name()
		if !safeName(name) || x.Type()&os.ModeSymlink != 0 {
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
	switch detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		if size <= MaxPreview {
			return detected, "image"
		}
		return detected, ""
	case "video/mp4", "video/webm":
		if size <= MaxPreview {
			return detected, "video"
		}
		return detected, ""
	}
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".txt", ".md", ".log", ".csv", ".json", ".yaml", ".yml", ".xml", ".ini", ".toml", ".go", ".c", ".h", ".py", ".ts", ".js", ".css", ".html", ".htm", ".svg":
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
	return Text{Item: item, Text: strings.ToValidUTF8(string(raw), "�"), Truncated: item.Size > int64(len(raw))}, nil
}
