package plugin

import (
	"encoding/json"
	"testing"
)

func TestManifestValidation(t *testing.T) {
	e := DemoEntry()
	if _, err := New(e, e); err == nil {
		t.Fatal("duplicate accepted")
	}
	bad := e
	bad.Manifest.APIVersion = 2
	if _, err := New(bad); err == nil {
		t.Fatal("unsupported version accepted")
	}
	bad = e
	bad.Manifest.ConfigSchema = json.RawMessage(`{"type":"array"}`)
	if _, err := New(bad); err == nil {
		t.Fatal("invalid schema accepted")
	}
	r, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	list := r.List()
	if len(list) != 2 || !list[0].Simulated || list[1].Simulated {
		t.Fatal("mock must be explicit")
	}
	list[0].ConfigSchema[0] = 'x'
	if r.List()[0].ConfigSchema[0] != '{' {
		t.Fatal("manifest mutated")
	}
}
func TestDemoConfig(t *testing.T) {
	e := DemoEntry()
	for _, raw := range []string{`null`, `[]`, `{"port":"COM3"}`, `{"label":null}`, `{"label":""}`, `{"label":1}`, `{"label":"   "}`} {
		if _, err := e.Validate(json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted invalid %s", raw)
		}
	}
	if _, err := e.Validate(json.RawMessage(`{"label":"测试一"}`)); err != nil {
		t.Fatal(err)
	}
}
