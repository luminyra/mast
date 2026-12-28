package events

import (
	"slices"

	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/writ"
)

// Every state-mutating use case of events is a typed writ.Command built once
// on first use. Layers run outermost first:
//
//	Service.Layers    trace, metrics, and structured logging (otelwrit, writ.Log)
//	writ.Validate     input validation before any rate limit or transaction
//	writ.Transaction  store transaction for single-transaction commands
//
// Multi-step or streaming commands (Ingest*, EraseStored, EraseArchived,
// ArchiveBefore, EmptyApp, EmptyArchive, RollUp, ForgetIngestErrors) manage
// their own per-batch transactions or single-statement writes inside their
// handlers.
//
// Read operations (queries.go, list.go, funnel.go) are pure lightweight
// methods outside writ.
type commands struct {
	ingestBatch        writ.Command[IngestBatch, IngestResult]
	ingestFrom         writ.Command[IngestFrom, IngestResult]
	ingestPlatform     writ.Command[IngestPlatform, IngestResult]
	registerSchema     writ.Command[RegisterSchema, domain.Schema]
	deleteSchema       writ.Command[DeleteSchema, bool]
	aliasIdentity      writ.Command[AliasIdentity, struct{}]
	claimIdentity      writ.Command[ClaimIdentity, struct{}]
	deleteUser         writ.Command[DeleteUser, bool]
	eraseUser          writ.Command[EraseUser, bool]
	eraseStored        writ.Command[EraseStored, int]
	eraseArchived      writ.Command[EraseArchived, int]
	forgetErased       writ.Command[ForgetErased, struct{}]
	forgetIngestErrors writ.Command[ForgetIngestErrors, struct{}]
	rollUp             writ.Command[RollUp, struct{}]
	archiveBefore      writ.Command[ArchiveBefore, int]
	emptyApp           writ.Command[EmptyApp, struct{}]
	emptyArchive       writ.Command[EmptyArchive, int]
}

func (s *Service) commands() *commands {
	s.cmdOnce.Do(func() {
		valid := writ.Validate()
		tx := writ.Transaction(s.store)
		chain := func(extra ...writ.Layer) []writ.Layer {
			return append(slices.Clone(s.Layers), extra...)
		}
		s.cmd = commands{
			ingestBatch:        writ.NewCommand("events.IngestBatch", ingestBatchHandler{s}, chain(valid)...),
			ingestFrom:         writ.NewCommand("events.IngestFrom", ingestFromHandler{s}, chain(valid)...),
			ingestPlatform:     writ.NewCommand("events.IngestPlatform", ingestPlatformHandler{s}, chain(valid)...),
			registerSchema:     writ.NewCommand("events.RegisterSchema", registerSchemaHandler{s}, chain(valid, tx)...),
			deleteSchema:       writ.NewCommand("events.DeleteSchema", deleteSchemaHandler{s}, chain(tx)...),
			aliasIdentity:      writ.NewCommand("events.AliasIdentity", aliasIdentityHandler{s}, chain(valid, tx)...),
			claimIdentity:      writ.NewCommand("events.ClaimIdentity", claimIdentityHandler{s}, chain(valid, tx)...),
			deleteUser:         writ.NewCommand("events.DeleteUser", deleteUserHandler{s}, chain(valid, tx)...),
			eraseUser:          writ.NewCommand("events.EraseUser", eraseUserHandler{s}, chain(valid, tx)...),
			eraseStored:        writ.NewCommand("events.EraseStored", eraseStoredHandler{s}, chain()...),
			eraseArchived:      writ.NewCommand("events.EraseArchived", eraseArchivedHandler{s}, chain()...),
			forgetErased:       writ.NewCommand("events.ForgetErased", forgetErasedHandler{s}, chain(tx)...),
			forgetIngestErrors: writ.NewCommand("events.ForgetIngestErrors", forgetIngestErrorsHandler{s}, chain()...),
			rollUp:             writ.NewCommand("events.RollUp", rollUpHandler{s}, chain()...),
			archiveBefore:      writ.NewCommand("events.ArchiveBefore", archiveBeforeHandler{s}, chain()...),
			emptyApp:           writ.NewCommand("events.EmptyApp", emptyAppHandler{s}, chain()...),
			emptyArchive:       writ.NewCommand("events.EmptyArchive", emptyArchiveHandler{s}, chain()...),
		}
	})
	return &s.cmd
}
