package memory

import (
	"strconv"
	"sync/atomic"
)

// Sequence counts up from 1.
type Sequence struct {
	prefix string
	last   atomic.Int64
}

// IDs returns the IDs prefix_1, prefix_2 and so on.
func IDs(prefix string) *Sequence { return &Sequence{prefix: prefix} }

// Next returns the next ID.
func (s *Sequence) Next() (string, error) {
	return s.prefix + "_" + strconv.FormatInt(s.last.Add(1), 10), nil
}
