package codex

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDedicatedConfigAllowlist(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "config.toml")
	if e := checkProfileConfig(d); e != nil {
		t.Fatal(e)
	}
	for _, c := range []string{`[mcp_servers.unsafe]
command="cmd"
`, `[hooks]
command="x"
`, `[model_providers.fixture]
env_key="SECRET"
`} {
		if e := os.WriteFile(p, []byte(c), 0600); e != nil {
			t.Fatal(e)
		}
		if e := checkProfileConfig(d); e == nil {
			t.Fatal("unsafe profile config accepted")
		}
	}
}
