package agent

import "context"

// Catalog is optional native metadata discovery for an explicitly selected, managed profile.
// No implicit scanning of personal configuration or launching other engines.
type NativeSession struct {
	NativeBinding
	Title        string `json:"title"`
	UpdatedAt    int64  `json:"updatedAt"`
	Status       string `json:"status"`
	Materialized bool   `json:"materialized"`
}
type CatalogPage struct {
	Sessions   []NativeSession `json:"sessions"`
	NextCursor string          `json:"nextCursor,omitempty"`
}
type Catalog interface {
	Discover(context.Context, []string, string) (CatalogPage, error)
	Inspect(context.Context, string, string) (NativeSession, error)
	Version() string
	ObserveHistory(context.Context, NativeBinding, string) (HistoryPage, error)
}
