// Package plugin is the static, versioned PR1 provider registry.
// Providers are compiled into the application; no executable code is loaded from manifests.
package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const APIVersion = 1

var ErrInvalid = errors.New("invalid plugin input")
var ErrUnsupported = errors.New("unsupported plugin operation")

type Manifest struct {
	ID            string          `json:"id"`
	Version       string          `json:"version"`
	APIVersion    int             `json:"apiVersion"`
	Kind          string          `json:"kind"`
	Title         string          `json:"title"`
	Frontend      string          `json:"frontend"`
	Provider      string          `json:"provider"`
	Capabilities  []string        `json:"capabilities"`
	MultiInstance bool            `json:"multiInstance"`
	Simulated     bool            `json:"simulated"`
	ConfigSchema  json.RawMessage `json:"configSchema"`
}

type ConfigValidator func(json.RawMessage) (json.RawMessage, error)

// MockHandler v1 is deliberately pure, bounded and local. Real resource
// providers and asynchronous lifecycle/lease semantics are later PRs.
type MockHandler func(config json.RawMessage, method string, params json.RawMessage) (reply string, err error)
type Entry struct {
	Manifest Manifest
	Validate ConfigValidator
	Invoke   MockHandler
}
type Registry struct {
	entries map[string]Entry
	order   []string
}

var idPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)+$`)
var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func New(entries ...Entry) (*Registry, error) {
	r := &Registry{entries: make(map[string]Entry)}
	for _, e := range entries {
		m := e.Manifest
		if !idPattern.MatchString(m.ID) || !versionPattern.MatchString(m.Version) || m.APIVersion != APIVersion || m.Kind != "panel" || m.Title == "" || m.Frontend == "" || m.Provider == "" || e.Validate == nil || (m.Simulated && e.Invoke == nil) || (!m.Simulated && ((m.ID != "agent.chat" && !IsDevice(m.ID) && m.ID != "artifact.browser") || e.Invoke != nil)) {
			return nil, fmt.Errorf("invalid mock manifest %q", m.ID)
		}
		seen := map[string]bool{}
		for _, cap := range m.Capabilities {
			if !idPattern.MatchString(cap) || seen[cap] {
				return nil, fmt.Errorf("invalid capability %q", cap)
			}
			seen[cap] = true
		}
		var schema struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(m.ConfigSchema, &schema) != nil || schema.Type != "object" {
			return nil, fmt.Errorf("invalid config schema %q", m.ID)
		}
		if _, ok := r.entries[m.ID]; ok {
			return nil, fmt.Errorf("duplicate plugin ID %q", m.ID)
		}
		e.Manifest = cloneManifest(m)
		r.entries[m.ID] = e
		r.order = append(r.order, m.ID)
	}
	return r, nil
}
func cloneManifest(m Manifest) Manifest {
	m.ConfigSchema = append(json.RawMessage(nil), m.ConfigSchema...)
	m.Capabilities = append([]string(nil), m.Capabilities...)
	return m
}
func (r *Registry) List() []Manifest {
	out := make([]Manifest, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, cloneManifest(r.entries[id].Manifest))
	}
	return out
}
func (r *Registry) Find(id string) (Entry, bool) {
	e, ok := r.entries[id]
	e.Manifest = cloneManifest(e.Manifest)
	return e, ok
}
func (r *Registry) Invoke(id, version string, config json.RawMessage, method string, params json.RawMessage) (string, error) {
	e, ok := r.entries[id]
	if !ok || !e.Manifest.Simulated || e.Invoke == nil || e.Manifest.Version != version || !slices.Contains(e.Manifest.Capabilities, method) {
		return "", ErrUnsupported
	}
	reply, err := e.Invoke(config, method, params)
	if err != nil {
		return "", err
	}
	if !utf8.ValidString(reply) || len(reply) > 4096 {
		return "", ErrInvalid
	}
	return reply, nil
}

func Builtins() (*Registry, error) { return New(DemoEntry(), AgentEntry()) }
func BuiltinsDevices() (*Registry, error) {
	return New(DemoEntry(), AgentEntry(), DeviceEntry("uart", "UART / COM"), DeviceEntry("telnet", "Telnet"), DeviceEntry("adb", "USB ADB"), DeviceEntry("terminal", "Local terminal"), ArtifactEntry())
}

// The mock is intentionally not a device, shell or agent adapter.
func DemoEntry() Entry {
	return Entry{Manifest: Manifest{
		ID: "demo.echo", Version: "1.0.0", APIVersion: APIVersion, Kind: "panel",
		Title: "模拟回显", Frontend: "DemoEchoPanel", Provider: "mock.echo",
		Capabilities: []string{"demo.echo"}, MultiInstance: true, Simulated: true,
		ConfigSchema: json.RawMessage(`{"type":"object","properties":{"label":{"type":"string","minLength":1,"maxLength":80}},"additionalProperties":false}`),
	}, Validate: validateDemo, Invoke: invokeDemo}
}

type DemoConfig struct {
	Label string `json:"label"`
}

func validateDemo(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, errors.New("config must be an object")
	}
	for k := range fields {
		if k != "label" {
			return nil, errors.New("unsupported config field")
		}
	}
	c := DemoConfig{Label: "模拟回显"}
	if v, ok := fields["label"]; ok {
		if json.Unmarshal(v, &c.Label) != nil || string(v) == "null" {
			return nil, errors.New("label must be a string")
		}
	}
	c.Label = strings.TrimSpace(c.Label)
	if len(c.Label) == 0 || utf8.RuneCountInString(c.Label) > 80 || !utf8.ValidString(c.Label) {
		return nil, errors.New("label must contain 1–80 characters")
	}
	return json.Marshal(c)
}
func invokeDemo(_ json.RawMessage, method string, params json.RawMessage) (string, error) {
	if method != "demo.echo" {
		return "", ErrUnsupported
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(params, &fields) != nil || len(fields) != 1 {
		return "", ErrInvalid
	}
	var text string
	if raw, ok := fields["text"]; !ok || json.Unmarshal(raw, &text) != nil || string(raw) == "null" {
		return "", ErrInvalid
	}
	text = strings.TrimSpace(text)
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > 500 {
		return "", ErrInvalid
	}
	return "模拟回显：" + text, nil
}

func AgentEntry() Entry {
	return Entry{Manifest: Manifest{
		ID: "agent.chat", Version: "1.0.0", APIVersion: APIVersion, Kind: "panel", Title: "Agent 原生对话", Frontend: "AgentChatPanel", Provider: "native.agent", Capabilities: []string{"agent.read", "agent.send", "agent.interrupt"}, MultiInstance: true, Simulated: false,
		ConfigSchema: json.RawMessage(`{"type":"object","properties":{"label":{"type":"string","minLength":1,"maxLength":80}},"additionalProperties":false}`),
	}, Validate: func(raw json.RawMessage) (json.RawMessage, error) {
		if len(raw) == 0 || string(raw) == "{}" {
			raw = json.RawMessage(`{"label":"Agent 原生对话"}`)
		}
		return validateDemo(raw)
	}}
}

func ArtifactEntry() Entry {
	return Entry{Manifest: Manifest{ID: "artifact.browser", Version: "1.0.0", APIVersion: APIVersion, Kind: "panel", Title: "会话文件 / 产物", Frontend: "ArtifactPanel", Provider: "artifact.readonly", Capabilities: []string{"artifact.list", "artifact.read"}, MultiInstance: true, Simulated: false, ConfigSchema: json.RawMessage(`{"type":"object","properties":{"label":{"type":"string","minLength":1,"maxLength":80}},"additionalProperties":false}`)},
		Validate: func(raw json.RawMessage) (json.RawMessage, error) {
			if len(raw) == 0 || string(raw) == "{}" {
				raw = json.RawMessage(`{"label":"会话文件 / 产物"}`)
			}
			return validateDemo(raw)
		}}
}
