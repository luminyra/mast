package edge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/luminyra/trans"
)

func BenchmarkDecodeBody(b *testing.B) {
	for _, n := range []int{1, 100} {
		b.Run(fmt.Sprintf("events=%d", n), func(b *testing.B) {
			req := edgeBatchRequest{}
			for range n {
				req.Events = append(req.Events, edgeEventInput{
					Name: "view", SubjectID: "mike",
					Properties: map[string]any{"path": "/demo", "source": "web", "count": 3},
				})
			}
			body, err := json.Marshal(req)
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				var out edgeBatchRequest
				if err := (trans.JSONBody{MaxBytes: maxIngestBodyBytes}).Decode(bytes.NewReader(body), &out); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
