// Package archive exports cold event batches to S3-compatible object storage
// via silo, or to a local directory in development.
package archive

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	appevents "github.com/luminyra/mast/internal/application/events"
	"github.com/luminyra/silo"
)

// Silo writes event archive objects to an S3/R2/MinIO bucket.
type Silo struct {
	Client *silo.Client
	Prefix string
}

var _ appevents.Archive = Silo{}

func (s Silo) PutObject(ctx context.Context, key, contentType string, r io.Reader, size int64) error {
	_, err := s.Client.Put(ctx, s.Prefix+key, r, size, silo.PutOptions{ContentType: contentType})
	return err
}

// Dir writes event archive objects to a local directory for development and tests.
type Dir string

var _ appevents.Archive = Dir("")

func (d Dir) PutObject(_ context.Context, key, _ string, r io.Reader, _ int64) error {
	clean := filepath.Clean(filepath.FromSlash(strings.TrimPrefix(key, "/")))
	full := filepath.Join(string(d), clean)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	tmp := full + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, full)
}
