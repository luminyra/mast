package settings

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/luminyra/conf/stored"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// Digest returns what is kept of a key: its SHA-256, in hex. A key is random
// and long, so that nobody finds it from that.
func Digest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// GenerateKey returns a new key that starts with prefix.
func GenerateKey(prefix string) string {
	var raw [24]byte
	_, _ = rand.Read(raw[:]) // It never fails.
	return prefix + base64.RawURLEncoding.EncodeToString(raw[:])
}

// secret is what follows the prefix of a key. Keys of this form are also found
// and hidden in the events of apps.
var secret = regexp.MustCompile(`^[A-Za-z0-9_-]{32,}$`)

// ValidateSecret checks a key that mast did not make just now.
func ValidateSecret(kind Kind, key string) error {
	rest, ok := strings.CutPrefix(key, kind.Prefix())
	if !ok || !secret.MatchString(rest) {
		return fault.Invalid("must be "+kind.Prefix()+" and at least 32 letters, digits, - and _", nil)
	}
	return nil
}

// NewKey is a key to make: its name, its kind, and the environment of one to
// read.
type NewKey struct {
	Name string
	Kind Kind
	Env  string
}

func (k NewKey) validate() error {
	if name := strings.TrimSpace(k.Name); name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' }) {
		return fault.Invalid("name must be 1 to 64 characters, such as what uses the key", nil)
	}
	switch k.Kind {
	case Read:
		return domain.ValidateEnv(k.Env)
	case Publish:
		if k.Env != "" {
			return fault.Invalid("env must be left out: a key to publish is for every environment", nil)
		}
		return nil
	}
	return fault.Invalid("kind must be to read or to publish", nil)
}

// CreateKey is the command input for creating a new backend key for an app.
type CreateKey struct {
	By  appflags.Actor
	App string
	Key NewKey
}

// Validate checks key name, kind, and environment before opening a transaction.
func (c CreateKey) Validate() error { return c.Key.validate() }

// CreatedKey is the result of CreateKey: the persisted key and its one-time plaintext secret.
type CreatedKey struct {
	Key    Key
	Secret string
}

type createKeyHandler struct{ s *Service }

func (h createKeyHandler) Handle(ctx context.Context, c CreateKey) (CreatedKey, error) {
	if _, err := h.s.Store.Touch(ctx); err != nil {
		return CreatedKey{}, err
	}
	a, err := h.s.app(ctx, c.App)
	if err == nil && a.EventsOnly {
		err = errEventsOnly
	}
	if err != nil {
		return CreatedKey{}, err
	}
	plain := GenerateKey(c.Key.Kind.Prefix())
	out, err := h.s.AddKey(ctx, c.By, c.App, c.Key, plain)
	if err != nil {
		return CreatedKey{}, err
	}
	return CreatedKey{Key: out, Secret: plain}, nil
}

// CreateKey makes a key and returns it with its secret, which is nowhere after.
func (s *Service) CreateKey(ctx context.Context, by appflags.Actor, app string, k NewKey) (Key, string, error) {
	res, err := s.commands().createKey.Handle(ctx, CreateKey{By: by, App: app, Key: k})
	if err != nil {
		return Key{}, "", err
	}
	return res.Key, res.Secret, nil
}

// AddKey stores what is kept of a key, in the transaction of ctx.
func (s *Service) AddKey(ctx context.Context, by appflags.Actor, app string, k NewKey, plain string) (Key, error) {
	if err := k.validate(); err != nil {
		return Key{}, err
	}
	keys, err := s.Store.Keys(ctx, app)
	if err != nil {
		return Key{}, err
	}
	if slices.ContainsFunc(keys, func(x Key) bool { return x.Name == strings.TrimSpace(k.Name) }) {
		return Key{}, fault.Conflict("the app has a key of this name: give it another, for the audit log to tell them apart")
	}
	if len(keys) >= MaxKeys {
		return Key{}, fault.Precondition("the app has 50 keys: revoke one that is no longer used")
	}
	out := Key{
		ID: uuid.NewV7().String(), App: app, Name: strings.TrimSpace(k.Name), Kind: k.Kind, Env: k.Env,
		Digest: Digest(plain), Hint: stored.Hint(plain), CreateTime: s.now(), CreatedBy: by.ID,
	}
	switch added, err := s.Store.AddKey(ctx, out); {
	case err != nil:
		return Key{}, err
	case !added:
		return Key{}, fault.Conflict("this key is in use already")
	}
	return out, s.recordKey(ctx, by, ActionCreateKey, out)
}

func (s *Service) recordKey(ctx context.Context, by appflags.Actor, action string, k Key) error {
	attrs := map[string]any{"name": k.Name, "kind": string(k.Kind)}
	if k.Env != "" {
		attrs["env"] = k.Env
	}
	return s.record(ctx, by, k.App, action, resourceKey, k.ID, attrs)
}

// RevokeKey is the command input for deleting an app's backend key.
type RevokeKey struct {
	By  appflags.Actor
	App string
	ID  string
}

type revokeKeyHandler struct{ s *Service }

func (h revokeKeyHandler) Handle(ctx context.Context, c RevokeKey) (struct{}, error) {
	if _, err := h.s.Store.Touch(ctx); err != nil {
		return struct{}{}, err
	}
	k, there, err := h.s.Store.DeleteKey(ctx, c.App, c.ID)
	if err != nil {
		return struct{}{}, err
	}
	if !there {
		return struct{}{}, fault.NotFound("the app has no such key")
	}
	return struct{}{}, h.s.recordKey(ctx, c.By, ActionRevokeKey, k)
}

// RevokeKey deletes a key, with which nobody can call mast from then on.
func (s *Service) RevokeKey(ctx context.Context, by appflags.Actor, app, id string) error {
	_, err := s.commands().revokeKey.Handle(ctx, RevokeKey{By: by, App: app, ID: id})
	return err
}
