package codex

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/BurntSushi/toml"
	"github.com/jiejhong/JJRemote/internal/agent"
)

func privateProfileDir(p string) error {
	if e := os.MkdirAll(p, 0700); e != nil {
		return e
	}
	fi, e := os.Lstat(p)
	if e != nil || !fi.IsDir() || (runtime.GOOS != "windows" && fi.Mode().Perm()&0077 != 0) {
		return agent.ErrIdentity
	}
	actual, e := filepath.EvalSymlinks(p)
	if e != nil || !samePath(actual, p) {
		return agent.ErrIdentity
	}
	return nil
}

// The first native adapter accepts only a dedicated minimal model
// configuration. MCP servers, plugins, hooks, arbitrary environment
// inheritance and alternate workspace roots are out-of-scope.
func checkProfileConfig(profile string) error {
	for _, name := range []string{"sessions", "archived_sessions"} {
		path := filepath.Join(profile, name)
		if fi, e := os.Lstat(path); e == nil {
			if !fi.IsDir() {
				return agent.ErrIdentity
			}
			actual, e := filepath.EvalSymlinks(path)
			if e != nil || !samePath(path, actual) {
				return agent.ErrIdentity
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return agent.ErrIdentity
		}
	}
	if fi, e := os.Lstat(filepath.Join(profile, "auth.json")); e == nil {
		if !fi.Mode().IsRegular() || fi.Size() > 1<<20 || (runtime.GOOS != "windows" && fi.Mode().Perm()&0077 != 0) {
			return agent.ErrIdentity
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return agent.ErrIdentity
	}
	p := filepath.Join(profile, "config.toml")
	fi, e := os.Lstat(p)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil || !fi.Mode().IsRegular() || fi.Size() > 64<<10 {
		return agent.ErrIdentity
	}
	var config map[string]any
	if _, e = toml.DecodeFile(p, &config); e != nil {
		return agent.ErrUnsupported
	}
	allow := map[string]bool{"model": true, "model_provider": true, "model_providers": true, "approval_policy": true, "sandbox_mode": true, "cli_auth_credentials_store": true, "check_for_update_on_startup": true, "web_search": true, "analytics": true, "model_reasoning_effort": true}
	for k := range config {
		if !allow[k] {
			return agent.ErrUnsupported
		}
	}
	if a, ok := config["analytics"].(map[string]any); ok {
		for k := range a {
			if k != "enabled" {
				return agent.ErrUnsupported
			}
		}
	}
	if table, ok := config["model_providers"].(map[string]any); ok {
		fields := map[string]bool{"name": true, "base_url": true, "wire_api": true, "requires_openai_auth": true, "request_max_retries": true, "stream_max_retries": true, "stream_idle_timeout_ms": true}
		for _, entry := range table {
			p, ok := entry.(map[string]any)
			if !ok {
				return agent.ErrUnsupported
			}
			for k := range p {
				if !fields[k] {
					return agent.ErrUnsupported
				}
			}
		}
	}
	return nil
}
