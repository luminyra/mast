// mast says what is wrong in English. These are the sentences it has, each
// with the console's own words for it, under errors in the catalogs. The
// names in a sentence are put into them.

const sentences: [RegExp, string, ...string[]][] = [
  [/^the draft has changed; reload it and try again$/, "draftChanged"],
  [/^the latest release is now v(\d+); reload it and try again$/, "releaseChanged", "version"],
  [/^release v(\d+) cannot be read by this mast, so [^:]+: roll back to v(\d+), /, "unreadableRoll", "version", "name"],
  [/^release v(\d+) cannot be read by this mast, so [^:]+: no release before /, "unreadableNone", "version"],
  [/^release v(\d+) cannot be read by this mast, so nothing can be rolled back to it$/, "unreadableTarget", "version"],
  [/^the saved draft cannot be read by this mast: /, "unreadableDraft"],
  [/^no draft to publish$/, "noDraft"],
  [/^no release published yet$/, "noRelease"],
  [/^release not found$/, "releaseNotFound"],
  [/^release v(\d+) not found$/, "releaseGone", "version"],
  [/^flag "(.+)" not found$/, "flagNotFound", "name"],
  [/^flag_key is required$/, "flagRequired"],
  [/^experiment not found$/, "experimentNotFound"],
  [/^cannot (?:start|pause|conclude) experiment in state /, "experimentState"],
  [/^winning_variant "(.+)" is not part of this experiment$/, "notAVariant", "name"],
  [/^expected_weights must include at least 2 variants$/, "twoVariants"],
  [/^each variant weight must have a non-empty variant and weight > 0$/, "badWeights"],
  [/^control_variant "(.*)" must be present in expected_weights$/, "controlMissing", "name"],
  [/^duplicate variant "(.+)" in expected_weights$/, "twice", "name"],
  [/^duplicate field "(.+)"$/, "twice", "name"],
  [/^fields\[\d+\]\.name is required$/, "fieldName"],
  [/^fields\[\d+\]\.type "?(.*?)"? is invalid$/, "fieldType", "name"],
  [/^window_seconds must be >= 0$/, "badWindow"],
  [/^invalid vane document: (.+)$/s, "badDocument", "at"],
  [/^vane: invalid document: (.+)$/s, "badDocument", "at"],
  [/^either subject_id or anonymous_id is required$/, "noSubject"],
  [/^event_id must not start with "(.+)", which is reserved for events of browsers and apps$/, "clientID", "name"],
  [/^event_id must not start with "(.+)", which is reserved /, "platformID", "name"],
  [/^name must not start with "(.+)", which only the platform /, "platformName", "name"],
  [/^source must not start with "(.+)", which is reserved /, "platformSource", "name"],
  [/^(\S+) needs the access token of the user it is about$/, "unproven", "name"],
  [/^(\S+) must be that of the access token, or left out$/, "anothers", "name"],
  [/^subject_id must be a user, not an anonymous ID$/, "notAUser"],
  [/^app_id is required$/, "noApp"],
  [/^env must be /, "badEnv"],
  [/^value must be a finite number$/, "badNumber"],
  [/^properties\.flag must be a string of at most 512 bytes$/, "badFlagProperty"],
  [/^properties\.(\S+) is not allowed by strict schema /, "propertyExtra", "name"],
  [/^properties\.(\S+) is required$/, "propertyMissing", "name"],
  [/^properties\.(\S+) must be a bool$/, "propertyBool", "name"],
  [/^properties\.(\S+) must be a number$/, "propertyNumber", "name"],
  [/^properties\.(\S+) must be a string$/, "propertyString", "name"],
  [/^properties\.(\S+) value "?(.*?)"? not in allowed enum$/s, "propertyValue", "name", "value"],
  [/^identifiers must not contain NUL characters$/, "nul"],
  [/^event ingest rate limit exceeded$/, "tooMany"],
  [/^invalid page_token$/, "badPage"],
  [/^mast serves this app already$/, "appExists"],
  [/^mast does not serve an app with this ID$/, "appNotFound"],
  [/^ward has no app with this ID$/, "appUnknown"],
  [/^app_id must be the app's ID at ward: /, "appBadID"],
  [/^something is stored of this app, /, "appUsed"],
  [/^ward does not answer: try again when it does$/, "wardAway"],
  [/^key must be a secret key of the app at ward that only reads, /, "wardKeyShape"],
  [/^ward does not take this as a secret key of the app$/, "wardKeyWrong"],
  [/^mast has no address of ward to use the key with: /, "wardUnset"],
  [/^the app has 50 keys: /, "tooManyKeys"],
  [/^the app has no such key$/, "keyGone"],
  [/^url must be an https address: there is none to keep$/, "noURL"],
  [/^the app has a key of this name: /, "keyName"],
  [/^the app has keys or a webhook: /, "hasKeys"],
  [/^mast only takes the platform's events of this app: /, "eventsOnly"],
  [/^url must be an https address$/, "webhookURL"],
  [/^url must have no user name or password$/, "webhookUser"],
  [/^url leads to an internal network, /, "webhookInternal"],
  [/^somebody changed the webhook meanwhile: look at it again$/, "webhookChanged"],
  [/^the app has no webhook$/, "webhookGone"],
  [/^the stored settings of the webhook cannot be used: /, "webhookBroken"],
  [/^Setting up apps takes one of the roles that auth\.settings_roles lists\.$/, "noSettings"],
];

export interface Reason {
  key: string;
  vars: Record<string, string>;
}

// reasonOf finds the console's words for one of mast's sentences.
export function reasonOf(raw: string): Reason | undefined {
  for (const [re, key, ...names] of sentences) {
    const m = re.exec(raw.trim());
    if (m) return { key, vars: Object.fromEntries(names.map((n, i) => [n, where(n, m[i + 1])])) };
  }
  return undefined;
}

// Of a document's problem only the place is said, such as
// flags.checkout.rules[0]: what is wrong there stays in mast's words.
const where = (name: string, v: string) => (name === "at" ? (/^flags\.[^:\s]+/.exec(v)?.[0].replace(/[.,;]$/, "") ?? "") : v);

// statusReason says what a failure of a kind without a sentence means. Status
// 0 is no answer at all.
export function statusReason(status: number): string {
  if (status === 0) return "network";
  if (status === 401) return "signedOut";
  if (status === 403) return "forbidden";
  if (status === 404) return "notFound";
  if (status === 409) return "conflict";
  if (status === 429) return "tooMany";
  return status >= 500 ? "server" : "refused";
}
