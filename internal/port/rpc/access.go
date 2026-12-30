package rpc

import (
	"slices"

	adminv1 "github.com/luminyra/mast/api/gen/go/mast/admin/v1"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/vane"
	ward "github.com/luminyra/ward/sdk/go"
)

// Access says who may make a call, besides operators and the mk_ keys of the
// app it is about, which may make all but those for people.
type Access struct {
	// Role is the least role in mast that lets a ward user make it, for any
	// app and about anybody: Viewer, Editor or Publisher. A call without one
	// is refused to everybody.
	Role string
	// ReadKey opens it to the read-only keys of the app and environment.
	ReadKey bool
	// Own opens it to every user of the app, about themselves alone.
	Own bool
	// WhenOff leaves it open to the keys of an app that is turned off. The
	// handler looks at Grant.AppOff.
	WhenOff bool
	// Deleted opens it for apps that mast does not serve, to who sets up apps.
	Deleted bool
	// People closes it to the keys of apps: it is about how mast is set up.
	// Settings is for calls that change that or tell of what is gone, and does so
	// too. They take one of Auth's SettingsRoles besides.
	People, Settings bool
}

func (a Access) people() bool { return a.People || a.Settings }

// The roles in mast, which its console app at ward gives, by the names that
// Auth lists. Each may do what those before it may.
const (
	Viewer    = "viewer"
	Editor    = "editor"
	Publisher = "publisher"
)

var roles = []string{Viewer, Editor, Publisher}

// Methods says who may call each RPC, over gRPC and HTTP alike. One that is
// not here is refused to everybody.
var Methods = map[string]Access{
	mastv1.FlagService_GetDraft_FullMethodName:        {Role: Viewer},
	mastv1.FlagService_DiffDraft_FullMethodName:       {Role: Viewer},
	mastv1.FlagService_PutDraft_FullMethodName:        {Role: Editor},
	mastv1.FlagService_DiscardDraft_FullMethodName:    {Role: Editor},
	mastv1.FlagService_GetRelease_FullMethodName:      {Role: Viewer},
	mastv1.FlagService_ListReleases_FullMethodName:    {Role: Viewer},
	mastv1.FlagService_PublishRelease_FullMethodName:  {Role: Publisher},
	mastv1.FlagService_RollbackRelease_FullMethodName: {Role: Publisher},
	mastv1.FlagService_KillFlag_FullMethodName:        {Role: Publisher},
	mastv1.FlagService_PollRelease_FullMethodName:     {Role: Viewer, ReadKey: true, WhenOff: true},
	mastv1.FlagService_Evaluate_FullMethodName:        {Role: Viewer, ReadKey: true},
	mastv1.FlagService_Snapshot_FullMethodName:        {Role: Viewer, ReadKey: true, Own: true},
	mastv1.FlagService_ReportInstance_FullMethodName:  {Role: Editor, ReadKey: true},
	mastv1.FlagService_ListInstances_FullMethodName:   {Role: Viewer},
	mastv1.FlagService_ListAudit_FullMethodName:       {Role: Viewer, Deleted: true},

	mastv1.EventService_IngestEvents_FullMethodName:      {Role: Editor, ReadKey: true, Own: true},
	mastv1.EventService_AliasIdentity_FullMethodName:     {Role: Editor, ReadKey: true, Own: true},
	mastv1.EventService_ListRecentEvents_FullMethodName:  {Role: Viewer},
	mastv1.EventService_ListIngestErrors_FullMethodName:  {Role: Viewer},
	mastv1.EventService_QueryMetricSeries_FullMethodName: {Role: Viewer},
	mastv1.EventService_ListSchemas_FullMethodName:       {Role: Viewer},
	mastv1.EventService_RegisterSchema_FullMethodName:    {Role: Editor},
	mastv1.EventService_DeleteSchema_FullMethodName:      {Role: Editor},

	mastv1.ExperimentService_GetExperiment_FullMethodName:        {Role: Viewer},
	mastv1.ExperimentService_ListExperiments_FullMethodName:      {Role: Viewer},
	mastv1.ExperimentService_GetExperimentResults_FullMethodName: {Role: Viewer},
	mastv1.ExperimentService_CreateExperiment_FullMethodName:     {Role: Editor},
	mastv1.ExperimentService_StartExperiment_FullMethodName:      {Role: Publisher},
	mastv1.ExperimentService_PauseExperiment_FullMethodName:      {Role: Publisher},
	mastv1.ExperimentService_ConcludeExperiment_FullMethodName:   {Role: Publisher},

	adminv1.AdminService_ListApps_FullMethodName:            {Role: Viewer, People: true},
	adminv1.AdminService_GetApp_FullMethodName:              {Role: Viewer, People: true},
	adminv1.AdminService_ListAppKeys_FullMethodName:         {Role: Viewer, People: true},
	adminv1.AdminService_CreateApp_FullMethodName:           {Role: Viewer, Settings: true},
	adminv1.AdminService_EnableApp_FullMethodName:           {Role: Viewer, Settings: true},
	adminv1.AdminService_DisableApp_FullMethodName:          {Role: Viewer, Settings: true},
	adminv1.AdminService_SetEventsOnly_FullMethodName:       {Role: Viewer, Settings: true},
	adminv1.AdminService_ListDeletedApps_FullMethodName:     {Role: Viewer, Settings: true},
	adminv1.AdminService_DeleteApp_FullMethodName:           {Role: Viewer, Settings: true},
	adminv1.AdminService_SetWardKey_FullMethodName:          {Role: Viewer, Settings: true},
	adminv1.AdminService_CreateAppKey_FullMethodName:        {Role: Viewer, Settings: true},
	adminv1.AdminService_RevokeAppKey_FullMethodName:        {Role: Viewer, Settings: true},
	adminv1.AdminService_SaveWebhook_FullMethodName:         {Role: Viewer, Settings: true},
	adminv1.AdminService_RotateWebhookSecret_FullMethodName: {Role: Viewer, Settings: true},
	adminv1.AdminService_DeleteWebhook_FullMethodName:       {Role: Viewer, Settings: true},
}

// declared reports whether a says who may make the call. Without, nobody may,
// the holder of an operator's key included.
func (a Access) declared() bool { return slices.Contains(roles, a.Role) }

// covers reports whether a user with the role have may do what needs need.
func covers(have, need string) bool {
	return slices.Contains(roles, need) && slices.Index(roles, have) >= slices.Index(roles, need)
}

// UserContext is what flags are evaluated for when a user of app asks for
// their own. Who they are is as ward says; only the client's version, and its
// platform where ward knows none, are as the request says.
func UserContext(id ward.Identity, app, platform, clientVersion string) vane.Context {
	if id.Platform != "" {
		platform = id.Platform
	}
	return vane.Context{
		Subject:       id.UserID,
		App:           app,
		Org:           id.OrganizationID,
		Roles:         id.Roles,
		OrgRoles:      id.OrganizationRoles,
		AuthMethod:    id.AuthMethod,
		Platform:      platform,
		ClientVersion: clientVersion,
	}
}

// ownContext is UserContext of a request to the Snapshot RPC, which must not
// claim to be of anybody else.
func ownContext(id ward.Identity, app string, c *mastv1.CallerContext) (vane.Context, error) {
	for _, claim := range [][2]string{{c.GetSubject(), id.UserID}, {c.GetApp(), app}, {c.GetOrg(), id.OrganizationID}} {
		if claim[0] != "" && claim[0] != claim[1] {
			return vane.Context{}, errOtherUser
		}
	}
	if len(c.GetRoles())+len(c.GetOrgRoles())+len(c.GetScopes())+len(c.GetAttrs()) > 0 || c.GetAuthMethod() != "" {
		return vane.Context{}, errOtherUser
	}
	return UserContext(id, app, c.GetPlatform(), c.GetClientVersion()), nil
}
