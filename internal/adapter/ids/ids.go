// Package ids generates time-ordered unique string IDs using ordo.
package ids

import (
	"context"
	"strconv"

	"github.com/luminyra/ordo"
)

// Generator wraps an ordo Snowflake generator and formats prefixed string IDs.
type Generator struct {
	prefix string
	gen    *ordo.Generator
}

// New creates a Generator for nodeID with prefix (e.g. "ev_" or "exp_").
func New(ctx context.Context, nodeID int64, prefix string) (*Generator, error) {
	g, err := ordo.NewGenerator(ctx, ordo.StaticNode(nodeID), ordo.GeneratorConfig{})
	if err != nil {
		return nil, err
	}
	return &Generator{prefix: prefix, gen: g}, nil
}

// Next returns the next unique time-ordered string ID.
func (g *Generator) Next() (string, error) {
	id, err := g.gen.Next()
	if err != nil {
		return "", err
	}
	return g.prefix + strconv.FormatInt(id, 36), nil
}

// Close releases the underlying ordo generator.
func (g *Generator) Close(ctx context.Context) error { return g.gen.Close(ctx) }
