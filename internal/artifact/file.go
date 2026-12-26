package artifact

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A handle's stable identity, not a path or client-provided metadata.
type fileMeta struct {
	key      string
	size     int64
	modified int64
	dir      bool
}

func (m fileMeta) version() string {
	if m.dir {
		return m.key
	}
	return fmt.Sprintf("%s:%d:%d", m.key, m.size, m.modified)
}
func (m fileMeta) time() string { return time.Unix(0, m.modified).UTC().Format(time.RFC3339Nano) }

var ErrDenied = errors.New("artifact not authorized or unsafe path")
var ErrChanged = errors.New("artifact changed or no longer available")
var ErrInvalid = errors.New("invalid artifact request")
var ErrUnavailable = errors.New("artifact view unavailable")

func safeName(v string) bool {
	if v == "" || len(v) > 255 || strings.HasPrefix(v, ".") || strings.HasSuffix(v, ".") || strings.HasSuffix(v, " ") || strings.ContainsAny(v, "/\\:\x00") {
		return false
	}
	for _, r := range v {
		if r < 32 || r == 127 || r == '<' || r == '>' || r == '"' || r == '|' || r == '?' || r == '*' || r == 0xfffd {
			return false
		}
	}
	name := strings.ToLower(strings.SplitN(v, ".", 2)[0])
	switch name {
	case "con", "prn", "aux", "nul", "clock$", "owner-token", "auth", "credentials", "host-users", "node_modules", "vendor", "src", "source":
		return false
	}
	// Exported artifacts, not configuration, private keys, account material or
	// project source trees. Names are only a defense-in-depth filter; administrators
	// must still curate each opt-in root and its files.
	for _, word := range strings.FieldsFunc(strings.ToLower(v), func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' }) {
		switch word {
		case "auth", "authorization", "credentials", "credential", "password", "passwords", "secret", "secrets", "token", "tokens", "key", "keys", "config", "configuration", "env", "node_modules", "src", "source", "backup", "backups":
			return false
		}
	}
	if len(name) == 4 && (strings.HasPrefix(name, "com") || strings.HasPrefix(name, "lpt")) && name[3] >= '0' && name[3] <= '9' {
		return false
	}
	return true
}

func allowedFile(name string) bool {
	if !safeName(name) {
		return false
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".md", ".csv", ".pdf", ".docx", ".xlsx", ".pptx", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".mp4", ".webm", ".mov":
		return true
	}
	return false
}
func splitRelative(v string) ([]string, error) {
	if v == "" {
		return nil, nil
	}
	if len(v) > 2048 {
		return nil, ErrInvalid
	}
	parts := strings.Split(v, "/")
	if len(parts) > 24 {
		return nil, ErrInvalid
	}
	for _, p := range parts {
		if !safeName(p) {
			return nil, ErrDenied
		}
	}
	return parts, nil
}
func closeFile(f *os.File) {
	if f != nil {
		_ = f.Close()
	}
}
