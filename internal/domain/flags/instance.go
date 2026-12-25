package flags

import "time"

// InstanceStatus tracks the flag release applied by a connected backend service replica.
type InstanceStatus struct {
	AppID           string
	Env             string
	InstanceID      string
	Service         string
	AppliedVersion  int64
	RejectedVersion int64
	RejectReason    string
	SDKVersion      string
	// TakesKills says that it hears of kills that are in no release.
	TakesKills bool
	LastSeenAt time.Time
}
