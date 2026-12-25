package flags

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/vane"
	"github.com/luminyra/veto"
)

// ChangeKind classifies a flag change between two documents.
type ChangeKind string

const (
	ChangeAdded   ChangeKind = "added"
	ChangeUpdated ChangeKind = "updated"
	ChangeRemoved ChangeKind = "removed"
)

// Draft holds unpublished edits for an (app, env) pair.
type Draft struct {
	AppID       string
	Env         string
	Document    vane.Document
	RawJSON     string
	BaseVersion int64
	Revision    int64 // changes with every save; 0 when not saved
	UpdatedBy   string
	UpdatedAt   time.Time
	// Unreadable says that this mast cannot read the saved document. Document
	// and RawJSON are then empty.
	Unreadable bool
}

// Release is an immutable published snapshot of a vane.Document.
type Release struct {
	AppID       string
	Env         string
	Version     int64
	Document    vane.Document
	RawJSON     string
	SHA256      string
	Comment     string
	PublishedBy string
	PublishedAt time.Time
	// Unreadable says that the database has a document that this mast cannot
	// read. Document and RawJSON are then empty, which must not be served.
	Unreadable bool
	// KilledBeside are, of the release in use, the flags killed that were not when
	// it was published.
	KilledBeside []string
	// Flags are those of an Unreadable release, as far as the database can tell.
	Flags []ReleasedFlag
}

// ReleasedFlag is a flag of a release that cannot be read.
type ReleasedFlag struct {
	Key    string
	Killed bool
}

// ErrUnreadable marks a stored document that this mast cannot read, such as
// after going back to an older one.
var ErrUnreadable = errors.New("the stored document cannot be read")

// Change describes a single flag diff entry between base and target documents.
type Change struct {
	Key     string
	Kind    ChangeKind
	OldJSON string
	NewJSON string
}

// ValidateEnv checks that env is a valid identifier such as dev, staging, or prod.
func ValidateEnv(env string) error {
	if env == "" || len(env) > 64 {
		return fault.Invalid("env must be between 1 and 64 characters", nil)
	}
	for i := range len(env) {
		c := env[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return fault.Invalid("env must contain only lowercase letters, digits, '-' or '_'", nil)
		}
	}
	return nil
}

// ParseDocument parses and validates a JSON-encoded vane.Document and returns
// its canonical JSON and SHA-256 hex digest.
func ParseDocument(raw string) (vane.Document, string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		trimmed = `{"flags":{}}`
	}
	doc, err := vane.Parse([]byte(trimmed), nil)
	if err != nil {
		return vane.Document{}, "", "", fault.Invalid(fmt.Sprintf("invalid vane document: %v", err), err)
	}
	if err := doc.Validate(); err != nil {
		return vane.Document{}, "", "", fault.Invalid(fmt.Sprintf("invalid vane document: %v", err), err)
	}
	if doc.Flags == nil {
		doc.Flags = map[string]vane.Flag{}
	}
	canonical, err := json.Marshal(doc)
	if err != nil {
		return vane.Document{}, "", "", err
	}
	sum := sha256.Sum256(canonical)
	return doc, string(canonical), hex.EncodeToString(sum[:]), nil
}

// EmptyDocument returns an empty valid vane.Document with canonical JSON and hash.
func EmptyDocument() (vane.Document, string, string) {
	doc := vane.Document{Flags: map[string]vane.Flag{}}
	raw := `{"flags":{}}`
	sum := sha256.Sum256([]byte(raw))
	return doc, raw, hex.EncodeToString(sum[:])
}

// DiffDocuments computes sorted flag-level diffs between oldDoc and newDoc.
func DiffDocuments(oldDoc, newDoc vane.Document) ([]Change, error) {
	rawChanges := vane.Diff(oldDoc, newDoc)
	out := make([]Change, 0, len(rawChanges))
	for _, c := range rawChanges {
		ch := Change{Key: c.Key}
		switch {
		case c.Old == nil && c.New != nil:
			ch.Kind = ChangeAdded
		case c.Old != nil && c.New == nil:
			ch.Kind = ChangeRemoved
		default:
			ch.Kind = ChangeUpdated
		}
		if c.Old != nil {
			b, err := json.Marshal(c.Old)
			if err != nil {
				return nil, err
			}
			ch.OldJSON = string(b)
		}
		if c.New != nil {
			b, err := json.Marshal(c.New)
			if err != nil {
				return nil, err
			}
			ch.NewJSON = string(b)
		}
		out = append(out, ch)
	}
	return out, nil
}

// ApplyKill returns a new copy of doc with flagKey's Killed switch set.
func ApplyKill(doc vane.Document, flagKey string, killed bool) (vane.Document, string, string, error) {
	if err := veto.All(veto.Field("flag_key", flagKey, veto.Required)); err != nil {
		return vane.Document{}, "", "", fault.Invalid("flag_key is required", err)
	}
	if _, ok := doc.Flags[flagKey]; !ok {
		return vane.Document{}, "", "", fault.NotFound(fmt.Sprintf("flag %q not found", flagKey))
	}
	return SetKilled(doc, killed, flagKey)
}

// SetKilled returns a new copy of doc with the Killed switch of the flags at
// keys, which it has, set.
func SetKilled(doc vane.Document, killed bool, keys ...string) (vane.Document, string, string, error) {
	copied := vane.Document{Flags: maps.Clone(doc.Flags)}
	for _, key := range keys {
		f := copied.Flags[key]
		f.Killed = killed
		copied.Flags[key] = f
	}
	canonical, err := json.Marshal(copied)
	if err != nil {
		return vane.Document{}, "", "", err
	}
	return ParseDocument(string(canonical))
}

// KilledFlags returns the keys of the flags of doc whose kill switch is on,
// sorted.
func KilledFlags(doc vane.Document) []string {
	var keys []string
	for key, f := range doc.Flags {
		if f.Killed {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}
