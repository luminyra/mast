package experiments

import (
	"slices"

	domain "github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/writ"
)

// Every state-mutating use case of experiments is a typed writ.Command built
// once on first use. Layers run outermost first:
//
//	Service.Layers    trace, metrics, and structured logging (otelwrit, writ.Log)
//	writ.Validate     input validation before opening any transaction
//	writ.Transaction  store transaction (for Create, Start, Pause)
//
// Conclude computes exposure statistics inside ExposureEventReader.Snapshot
// (which cannot run in a write transaction) before opening store.Tx to persist
// results, transition state, audit, and stage its event, so it manages its own
// transaction boundary inside its handler.
//
// Read operations (queries.go: Get, List, GetResults) are pure lightweight
// methods outside writ.
type commands struct {
	create   writ.Command[Create, domain.Experiment]
	start    writ.Command[Start, domain.Experiment]
	pause    writ.Command[Pause, domain.Experiment]
	conclude writ.Command[Conclude, domain.Experiment]
}

func (s *Service) commands() *commands {
	s.cmdOnce.Do(func() {
		valid := writ.Validate()
		tx := writ.Transaction(s.store)
		chain := func(extra ...writ.Layer) []writ.Layer {
			return append(slices.Clone(s.Layers), extra...)
		}
		s.cmd = commands{
			create:   writ.NewCommand("experiments.Create", createHandler{s}, chain(valid, tx)...),
			start:    writ.NewCommand("experiments.Start", startHandler{s}, chain(tx)...),
			pause:    writ.NewCommand("experiments.Pause", pauseHandler{s}, chain(tx)...),
			conclude: writ.NewCommand("experiments.Conclude", concludeHandler{s}, chain()...),
		}
	})
	return &s.cmd
}
