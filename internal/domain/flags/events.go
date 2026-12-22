package flags

import "time"

// ReleasePublished is emitted when a new immutable flag release commits.
type ReleasePublished struct {
	AppID       string
	Env         string
	Version     int64
	SHA256      string
	Comment     string
	PublishedBy string
	PublishedAt time.Time
}

// FlagKilled is emitted when an operator toggles a flag kill switch.
type FlagKilled struct {
	AppID      string
	Env        string
	FlagKey    string
	Killed     bool
	Version    int64
	Actor      string
	OccurredAt time.Time
}
