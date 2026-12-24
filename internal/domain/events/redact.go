package events

import (
	"regexp"
	"strconv"
	"strings"
	"uuid"

	"github.com/luminyra/veil"
)

// RedactedValue replaces a property that is hidden for its name.
const RedactedValue = veil.Redacted

// ownKeys finds the keys of mast, mk_, mr_ and bk_, and shorter ones of the
// other prefixes than veil does. mr_ also starts names, such as mr_john_smith,
// so only what is as long as a key is one.
var ownKeys = regexp.MustCompile(`\b(?:(?:sk|mk|bk|pk|whsec)_[A-Za-z0-9_-]{12,}|mr_[A-Za-z0-9_-]{32,})`)

// redactor hides what identifies a person or gives access to something. It is
// immutable.
type redactor struct {
	// text masks what veil finds. code is for identifiers and versions,
	// whose digits only look like a phone number, a bank card or an address.
	text, code *veil.Scanner
}

var redact = newRedactor()

func newRedactor() redactor {
	keys := veil.Regexp(veil.KindAPIKey, ownKeys)
	find := keys.Find
	keys.Find = func(text string, add func(start, end int)) {
		if strings.Contains(text, "k_") || strings.Contains(text, "mr_") || strings.Contains(text, "whsec_") {
			find(text, add)
		}
	}
	// Browsers write their version as Chrome/143.0.0.0, and no host has the
	// address of a network.
	ips := veil.IPs()
	findIPs := ips.Find
	ips.Find = func(text string, add func(start, end int)) {
		findIPs(text, func(start, end int) {
			if !strings.HasSuffix(text[start:end], ".0.0.0") {
				add(start, end)
			}
		})
	}
	secrets := append(veil.Secrets(), keys, veil.Emails(), veil.ResidentIDs())
	code, err := veil.NewScanner(secrets...)
	if err != nil {
		panic(err)
	}
	text, err := veil.NewScanner(append(secrets, veil.Cards(), veil.Phones(), ips)...)
	if err != nil {
		panic(err)
	}
	return redactor{text: text, code: code}
}

// Redact hides the credentials and personal data in the properties of e, in a
// copy of them: the values of properties whose names say that they are secret,
// and what [veil] finds in strings and names. Numbers, booleans and UUIDs are
// kept, and so are the flag and variant of an exposure, which experiments
// count by. The other fields of e are not looked at.
func (e *Event) Redact() {
	props := e.Properties
	e.Properties = redact.object(props)
	if e.Name != ExposureEventName {
		return
	}
	for _, name := range []string{"flag", "variant"} {
		if s, ok := props[name].(string); ok {
			e.Properties[name] = StripNUL(s)
		}
	}
}

func (r redactor) object(props map[string]any) map[string]any {
	if len(props) == 0 {
		return nil
	}
	out := make(map[string]any, len(props))
	for k, v := range props {
		k = StripNUL(k)
		name := r.name(k, out)
		switch meaningOf(k) {
		case secret:
			out[name] = RedactedValue
		case count:
			out[name] = r.count(v)
		default:
			out[name] = r.value(v, k)
		}
	}
	return out
}

// name returns k with what it holds masked, and a number after it if that
// makes it the same as another one in out.
func (r redactor) name(k string, out map[string]any) string {
	masked := r.code.Mask(k)
	if masked == k {
		return k
	}
	name := masked
	for n := 2; ; n++ {
		if _, taken := out[name]; !taken {
			return name
		}
		name = masked + "#" + strconv.Itoa(n)
	}
}

// maxCount is longer than any count of tokens written as text.
const maxCount = 15

// count returns the copy of v, whose name says that it counts tokens. Text in
// it that is no number may be a token, as in access_tokens.
func (r redactor) count(v any) any {
	switch v := v.(type) {
	case string:
		if _, err := strconv.ParseFloat(v, 64); err != nil || len(v) > maxCount {
			return RedactedValue
		}
		return v
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			k = StripNUL(k)
			name := r.name(k, out)
			if meaningOf(k) == secret {
				out[name] = RedactedValue
			} else {
				out[name] = r.count(item)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = r.count(item)
		}
		return out
	default:
		return v
	}
}

// value returns the redacted copy of v, a property named key or an item of it.
func (r redactor) value(v any, key string) any {
	switch v := v.(type) {
	case string:
		return r.string(v, key)
	case map[string]any:
		return r.object(v)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = r.value(item, key)
		}
		return out
	default:
		return v
	}
}

func (r redactor) string(s, key string) string {
	s = StripNUL(s)
	if len(s) == 36 {
		// The digits of a UUID look like a phone number now and then.
		if _, err := uuid.Parse(s); err == nil {
			return s
		}
	}
	if isCode(key) {
		return r.code.Mask(s)
	}
	return r.text.Mask(s)
}

// isCode reports whether key names an identifier or a version, such as
// order_id, orderId, ids or app_version.
func isCode(key string) bool {
	for _, end := range []string{"_id", "-id", "Id", "ID", "_ids", "-ids", "Ids", "IDs", "version", "Version"} {
		if strings.HasSuffix(key, end) {
			return true
		}
	}
	return key == "id" || key == "ids"
}

// StripNUL removes the NUL characters of s, which PostgreSQL does not store.
func StripNUL(s string) string { return strings.ReplaceAll(s, "\x00", "") }
