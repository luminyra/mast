// Package archive keeps cold event batches in S3-compatible object storage
// via silo, or in a local directory in development.
package archive

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"

	appevents "github.com/luminyra/mast/internal/application/events"
	"github.com/luminyra/silo"
)

// Silo keeps event archive objects in an S3/R2/MinIO bucket.
type Silo struct {
	Client *silo.Client
	Prefix string
}

var _ appevents.Archive = Silo{}

func (s Silo) PutObject(ctx context.Context, key, contentType string, r io.Reader, size int64) error {
	_, err := s.Client.Put(ctx, s.Prefix+key, r, size, silo.PutOptions{ContentType: contentType})
	return err
}

func (s Silo) ListObjects(ctx context.Context, prefix, after string) iter.Seq2[string, error] {
	opts := silo.ListOptions{Prefix: s.Prefix + prefix}
	if after != "" {
		opts.StartAfter = s.Prefix + after
	}
	return func(yield func(string, error) bool) {
		for info, err := range s.Client.List(ctx, opts) {
			if !yield(strings.TrimPrefix(info.Key, s.Prefix), err) {
				return
			}
		}
	}
}

func (s Silo) GetObject(ctx context.Context, key string) (io.ReadCloser, error) {
	obj, err := s.Client.Get(ctx, s.Prefix+key, silo.GetOptions{})
	if err != nil {
		return nil, err
	}
	return obj.Body, nil
}

func (s Silo) DeleteObject(ctx context.Context, key string) error {
	return s.Client.Delete(ctx, s.Prefix+key)
}

// Dir keeps event archive objects in a local directory, for development and
// tests.
type Dir string

var _ appevents.Archive = Dir("")

// unfinished ends the name of a file that is being written.
const unfinished = ".tmp"

func (d Dir) path(key string) string {
	return filepath.Join(string(d), filepath.Clean(filepath.FromSlash(strings.TrimPrefix(key, "/"))))
}

func (d Dir) PutObject(_ context.Context, key, _ string, r io.Reader, _ int64) error {
	full := d.path(key)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	tmp := full + unfinished
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return os.Rename(tmp, full)
}

// ListObjects also removes what a crash left half written: nothing else
// writes while the archive is gone through.
func (d Dir) ListObjects(_ context.Context, prefix, after string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		var keys, halves []string
		err := filepath.WalkDir(d.path(prefix), func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || entry.IsDir() {
				return err
			}
			if strings.HasSuffix(path, unfinished) {
				halves = append(halves, path)
				return nil
			}
			name, err := filepath.Rel(string(d), path)
			if key := filepath.ToSlash(name); err == nil && key > after {
				keys = append(keys, key)
			}
			return err
		})
		for _, path := range halves {
			err = errors.Join(err, os.Remove(path))
		}
		if err != nil {
			yield("", err)
			return
		}
		slices.Sort(keys)
		for _, key := range keys {
			if !yield(key, nil) {
				return
			}
		}
	}
}

func (d Dir) GetObject(_ context.Context, key string) (io.ReadCloser, error) {
	return os.Open(d.path(key))
}

func (d Dir) DeleteObject(_ context.Context, key string) error {
	if err := os.Remove(d.path(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
