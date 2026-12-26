package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiejhong/JJRemote/internal/discovery"
)

func fixtureScope(i int) Scope {
	return Scope{"codex", "existing-codex", fmt.Sprintf("00000000-0000-4000-8000-%012d", i)}
}

func scopedUsersJSON(role string, count int) []byte {
	scopes := make([]Scope, count)
	for i := range scopes {
		scopes[i] = fixtureScope(i + 1)
	}
	b, _ := json.Marshal(map[string]any{"users": []any{
		map[string]any{"id": "viewer", "token": strings.Repeat("v", 48), "role": role, "scopes": scopes},
		map[string]any{"id": "one-session", "token": strings.Repeat("m", 48), "role": "observer", "scopes": []Scope{fixtureScope(1)}},
	}})
	return b
}

func TestScopedUserCapacity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.json")
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"observer212", scopedUsersJSON("observer", 212), true},
		{"observer500", scopedUsersJSON("observer", 500), true},
		{"observer501", scopedUsersJSON("observer", 501), false},
		{"debug100", scopedUsersJSON("debug", 100), true},
		{"debug101", scopedUsersJSON("debug", 101), false},
		{"unknownRole", scopedUsersJSON("administrator", 1), false},
		{"emptyScopes", scopedUsersJSON("observer", 0), false},
		{"malformed", []byte("{"), false},
		{"trailing", append(scopedUsersJSON("observer", 212), []byte("{}")...), false},
		{"tooLarge", append(scopedUsersJSON("observer", 212), []byte(strings.Repeat(" ", 64<<10))...), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			ps, err := loadUsers(path, strings.Repeat("o", 48))
			if tc.want {
				if err != nil || len(ps) != 3 {
					t.Fatalf("valid scoped users rejected: %v", err)
				}
			} else if !errors.Is(err, ErrForbidden) {
				t.Fatalf("invalid scoped users not rejected: %v", err)
			}
		})
	}
}

func TestLargeObserverExactCatalog(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "codex-fixture")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(profile, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY,title TEXT,cwd TEXT,updated_at_ms INTEGER,archived INTEGER)"); err != nil {
		t.Fatal(err)
	}
	// 212 authorized rows plus one real but forbidden synthetic neighbor.
	for i := 1; i <= 213; i++ {
		if _, err := db.Exec("INSERT INTO threads VALUES(?,?,?,?,?)", fixtureScope(i).NativeSessionID, "Fixture", "/fixture", 1700000000000+i, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "profiles.json")
	b, _ := json.Marshal(map[string]any{"profiles": []discovery.Profile{{ID: "existing-codex", Engine: "codex", Label: "Fixture", Path: profile}}})
	if err := os.WriteFile(config, b, 0600); err != nil {
		t.Fatal(err)
	}
	d, err := discovery.Load(config)
	if err != nil {
		t.Fatal(err)
	}
	users := filepath.Join(root, "users.json")
	if err := os.WriteFile(users, scopedUsersJSON("observer", 212), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewWithDiscovery(nil, nil, "fixture-host", "Fixture host", strings.Repeat("o", 48), users, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		token string
		count int
	}{
		{strings.Repeat("v", 48), 212},
		{strings.Repeat("m", 48), 1},
	} {
		p, ok := s.Authenticate(tc.token)
		if !ok || p.Debug() || p.Role != "observer" || len(p.Scopes) != tc.count {
			t.Fatal("wrong observer role/scopes")
		}
		page, err := s.Catalog(ctx, p, "codex", "existing-codex", "")
		if err != nil || page.Total == nil || *page.Total != tc.count || len(page.Sessions) != tc.count || page.NextCursor != "" {
			t.Fatalf("observer catalog count %d: %v", len(page.Sessions), err)
		}
		for _, row := range page.Sessions {
			if !p.Allows(Scope{"codex", "existing-codex", row.ThreadID}) || row.DebugAvailable {
				t.Fatal("foreign scope or unsafe debug flag")
			}
		}
		engines := s.Engines(ctx, p)
		if len(engines) != 1 || engines[0].Count == nil || *engines[0].Count != tc.count {
			t.Fatal("incorrect scoped engine count")
		}
		allowed := fixtureScope(tc.count)
		forbidden := fixtureScope(tc.count + 1)
		if p.Allows(forbidden) || p.Allows(Scope{"claude", allowed.ProfileScopeID, allowed.NativeSessionID}) || p.Allows(Scope{allowed.Engine, "other-profile", allowed.NativeSessionID}) {
			t.Fatal("non-exact scope authorized")
		}
		in := ConnectInput{HostID: "fixture-host", Engine: allowed.Engine, ProfileScopeID: allowed.ProfileScopeID, NativeSessionID: allowed.NativeSessionID, Mode: "debug", ClientConnectionID: "fixture-client"}
		if _, err := s.ConnectExternal(ctx, p, in); !errors.Is(err, ErrForbidden) {
			t.Fatalf("observer debug request not denied: %v", err)
		}
		in.Mode = "observer"
		in.NativeSessionID = forbidden.NativeSessionID
		if _, err := s.ConnectExternal(ctx, p, in); !errors.Is(err, ErrForbidden) {
			t.Fatalf("foreign session connection not denied: %v", err)
		}
	}
}

func TestThreeEngineObserverCatalog(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var profiles []discovery.Profile
	var scopes []Scope
	counts := map[string]int{"codex": 50, "opencode": 4, "claude": 158}
	for _, engine := range []string{"codex", "opencode", "claude"} {
		dir := filepath.Join(root, engine)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		profile := discovery.Profile{ID: "existing-" + engine, Engine: engine, Label: "Fixture " + engine, Path: dir}
		profiles = append(profiles, profile)
		count := counts[engine]
		var db *sql.DB
		if engine == "codex" {
			db, err = sql.Open("sqlite", filepath.Join(dir, "state_5.sqlite"))
			if err == nil {
				_, err = db.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY,title TEXT,cwd TEXT,updated_at_ms INTEGER,archived INTEGER)")
			}
		} else if engine == "opencode" {
			db, err = sql.Open("sqlite", filepath.Join(dir, "opencode.db"))
			if err == nil {
				_, err = db.Exec("CREATE TABLE session(id TEXT,title TEXT,directory TEXT,version TEXT,time_updated INTEGER,time_archived INTEGER)")
			}
		} else {
			err = os.MkdirAll(filepath.Join(dir, "projects", "fixture"), 0700)
		}
		if err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= count+1; i++ {
			id := fixtureScope(i).NativeSessionID
			switch engine {
			case "codex":
				_, err = db.Exec("INSERT INTO threads VALUES(?,?,?,?,?)", id, "Fixture", "/fixture", 1700000000000+i, 0)
			case "opencode":
				id = fmt.Sprintf("ses_fixture_%d", i)
				_, err = db.Exec("INSERT INTO session VALUES(?,?,?,?,?,?)", id, "Fixture", "/fixture", "2.0.29", 1700000000000+i, 0)
			case "claude":
				err = os.WriteFile(filepath.Join(dir, "projects", "fixture", id+".jsonl"), []byte("{}\n"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if i <= count {
				scopes = append(scopes, Scope{engine, profile.ID, id})
			}
		}
		if db != nil {
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	cfgPath := filepath.Join(root, "profiles.json")
	b, _ := json.Marshal(map[string]any{"profiles": profiles})
	if err := os.WriteFile(cfgPath, b, 0600); err != nil {
		t.Fatal(err)
	}
	d, err := discovery.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	users := filepath.Join(root, "users.json")
	single := Scope{"claude", "existing-claude", fixtureScope(1).NativeSessionID}
	b, _ = json.Marshal(map[string]any{"users": []any{
		map[string]any{"id": "viewer", "token": strings.Repeat("v", 48), "role": "observer", "scopes": scopes},
		map[string]any{"id": "one-session", "token": strings.Repeat("m", 48), "role": "observer", "scopes": []Scope{single}},
	}})
	if err := os.WriteFile(users, b, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewWithDiscovery(nil, nil, "fixture-host", "Fixture host", strings.Repeat("o", 48), users, d)
	if err != nil {
		t.Fatal(err)
	}
	viewer, ok := s.Authenticate(strings.Repeat("v", 48))
	if !ok || viewer.Debug() || len(viewer.Scopes) != 212 {
		t.Fatal("viewer scope count or role")
	}
	for engine, count := range counts {
		page, err := s.Catalog(ctx, viewer, engine, "existing-"+engine, "")
		if err != nil || page.Total == nil || *page.Total != count || len(page.Sessions) != count || page.NextCursor != "" {
			t.Fatalf("%s scoped count %d: %v", engine, len(page.Sessions), err)
		}
		for _, row := range page.Sessions {
			if !viewer.Allows(Scope{engine, "existing-" + engine, row.ThreadID}) || row.DebugAvailable {
				t.Fatal("foreign row or debug flag")
			}
		}
	}
	solo, ok := s.Authenticate(strings.Repeat("m", 48))
	if !ok || solo.Debug() || len(solo.Scopes) != 1 {
		t.Fatal("single scope role")
	}
	page, err := s.Catalog(ctx, solo, "claude", "existing-claude", "")
	if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ThreadID != single.NativeSessionID {
		t.Fatal("single observer did not remain isolated")
	}
	for _, engine := range []string{"codex", "opencode"} {
		if _, err := s.Catalog(ctx, solo, engine, "existing-"+engine, ""); !errors.Is(err, ErrForbidden) {
			t.Fatal("neighbor engine accessible")
		}
	}
}
