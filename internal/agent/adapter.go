// Package agent defines the bounded native conversation contract.
package agent

import (
	"context"
	"errors"
)

var (
	ErrUnavailable = errors.New("native agent unavailable")
	ErrUnsupported = errors.New("unsupported native protocol")
	ErrIdentity    = errors.New("native thread identity or workspace mismatch")
	ErrBusy        = errors.New("native thread busy")
	ErrUncertain   = errors.New("native turn outcome uncertain; never replay automatically")
)

type NativeBinding struct {
	Engine     string `json:"engine"`
	ThreadID   string `json:"nativeThreadId"`
	Cwd        string `json:"cwd"`
	ProfileRef string `json:"profileRef"`
	CLIVersion string `json:"cliVersion"`
}
type Binding struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	PanelID   string `json:"panelId"`
	NativeBinding
	Requests []Request `json:"requests"`
}
type Request struct {
	ID           string `json:"id"`
	BindingID    string `json:"bindingId"`
	Input        string `json:"input"`
	NativeTurnID string `json:"nativeTurnId,omitempty"`
	Status       string `json:"status"`
	Output       string `json:"output"`
	Detail       string `json:"detail,omitempty"`
}
type Item struct {
	ID       string `json:"id"`
	TurnID   string `json:"turnId"`
	Type     string `json:"type"`
	ClientID string `json:"clientId,omitempty"`
	Text     string `json:"text,omitempty"`
}
type HistoryPage struct {
	Items       []Item `json:"items"`
	NextCursor  string `json:"nextCursor,omitempty"`
	OlderCursor string `json:"olderCursor,omitempty"`
}
type Turn struct {
	ID     string
	Status string
}
type Event struct {
	ThreadID string
	TurnID   string
	Kind     string // delta, item, approval.denied, completed
	ItemID   string
	ItemType string
	Delta    string
	Reply    string
	Status   string
}

// Adapter is native-process specific. Only the hub may call it after
// authorization and durable request/Session checks. No generic raw RPC API.
type Adapter interface {
	Engine() string
	Create(context.Context, string) (NativeBinding, error)
	Attach(context.Context, string, string) (NativeBinding, error)
	Ready(context.Context, NativeBinding) error
	History(context.Context, NativeBinding, string, string) (HistoryPage, error)
	Turns(context.Context, NativeBinding) ([]Turn, error)
	Start(context.Context, NativeBinding, string, string) (string, <-chan Event, func(), error)
	Interrupt(context.Context, NativeBinding, string) error
	Close()
}
