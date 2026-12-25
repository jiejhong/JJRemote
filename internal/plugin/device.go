package plugin

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

var targetPattern = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

type DeviceConfig struct {
	Label    string `json:"label"`
	TargetID string `json:"targetId"`
}

func IsDevice(id string) bool {
	return id == "device.uart" || id == "device.telnet" || id == "device.adb" || id == "device.terminal"
}
func DeviceKind(id string) string {
	if !IsDevice(id) {
		return ""
	}
	return strings.TrimPrefix(id, "device.")
}
func ValidateDevice(raw json.RawMessage) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, ErrInvalid
	}
	for k := range fields {
		if k != "label" && k != "targetId" {
			return nil, ErrInvalid
		}
	}
	var c DeviceConfig
	if json.Unmarshal(raw, &c) != nil || !targetPattern.MatchString(c.TargetID) {
		return nil, ErrInvalid
	}
	c.Label = strings.TrimSpace(c.Label)
	if c.Label == "" {
		c.Label = c.TargetID
	}
	if !utf8.ValidString(c.Label) || utf8.RuneCountInString(c.Label) > 80 {
		return nil, ErrInvalid
	}
	return json.Marshal(c)
}
func DeviceEntry(kind, title string) Entry {
	return Entry{Manifest: Manifest{ID: "device." + kind, Version: "1.0.0", APIVersion: 1, Kind: "panel", Title: title, Frontend: "DevicePanel", Provider: "native.device", Capabilities: []string{"device.connect", "device.observe", "device.write", "device.disconnect"}, MultiInstance: true, Simulated: false, ConfigSchema: json.RawMessage(`{"type":"object","properties":{"label":{"type":"string","maxLength":80},"targetId":{"type":"string","minLength":1,"maxLength":64}},"required":["targetId"],"additionalProperties":false}`)}, Validate: ValidateDevice}
}
