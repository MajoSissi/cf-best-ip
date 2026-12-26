package store

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"cf-best-ip/internal/model"
)

//go:embed defaults/sources.json
var defaultSourcesJSON []byte

type defaultSource struct {
	Name   string `json:"name"`
	Group  string `json:"group"`
	Format string `json:"format"`
	Type   string `json:"type"`
	Region string `json:"region"`
	URL    string `json:"url"`
}

// DefaultSources returns the built-in source list loaded from
// defaults/sources.json.
func DefaultSources() []model.Source {
	var defs []defaultSource
	if err := json.Unmarshal(defaultSourcesJSON, &defs); err != nil {
		panic(fmt.Sprintf("invalid defaults/sources.json: %v", err))
	}
	out := make([]model.Source, 0, len(defs))
	for _, d := range defs {
		if d.Name == "" || d.URL == "" {
			continue
		}
		typ := d.Type
		if typ != model.SourceRelay {
			typ = model.SourceCDN
		}
		out = append(out, model.Source{
			ID:      fmt.Sprintf("s%03d", len(out)+1),
			Name:    d.Name,
			URL:     d.URL,
			Type:    typ,
			Group:   d.Group,
			Format:  d.Format,
			Region:  d.Region,
			Enabled: true,
		})
	}
	return out
}
