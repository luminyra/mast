package mast_test

import (
	"fmt"
	"testing"

	mast "github.com/luminyra/mast/sdk/go"
	"github.com/luminyra/vane"
)

// BenchmarkObserve reports the flag evaluations of 1,000 users.
func BenchmarkObserve(b *testing.B) {
	r := reporter(&ingester{}, mast.ReporterConfig{})
	flags, err := vane.New(vane.Document{Flags: map[string]vane.Flag{"pay": {Default: "on"}}}, vane.Options{Observe: r.Observe})
	if err != nil {
		b.Fatal(err)
	}
	users := make([]vane.Context, 1000)
	for i := range users {
		users[i] = vane.Context{Subject: fmt.Sprintf("user-%d", i)}
	}
	b.ReportAllocs()
	n := 0
	for b.Loop() {
		flags.Bool(vane.NewContext(b.Context(), users[n%len(users)]), "pay", false)
		n++
	}
}
