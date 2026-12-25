package live_test

import (
	"context"

	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
)

var by = appflags.Actor{Kind: "system", ID: "test"}

type noAudit struct{}

func (noAudit) Record(context.Context, appflags.AuditEvent) error { return nil }

func (noAudit) Last(context.Context, string, int) ([]settings.Done, error) { return nil, nil }
