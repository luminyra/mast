package events

import (
	"regexp"
	"strings"
)

const RedactedValue = "[REDACTED]"

var sensitiveKeyTokens = []string{
	"password",
	"passwd",
	"secret",
	"token",
	"api_key",
	"apikey",
	"authorization",
	"cookie",
	"private_key",
	"credit_card",
	"card_number",
	"cvv",
	"ssn",
}

var (
	reBearer  = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._\-+/=]{8,}`)
	reJWT     = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
	reKeyPref = regexp.MustCompile(`\b(?:sk|mk|bk|pk|whsec)_[A-Za-z0-9_-]{12,}\b`)
)

// RedactProperties returns a sanitized deep copy of props with sensitive keys
// and embedded credentials removed.
func RedactProperties(props map[string]any) map[string]any {
	if len(props) == 0 {
		return nil
	}
	out := make(map[string]any, len(props))
	for k, v := range props {
		k = StripNUL(k)
		if isSensitiveKey(k) {
			out[k] = RedactedValue
			continue
		}
		out[k] = redactValue(v)
	}
	return out
}

func isSensitiveKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	for _, tok := range sensitiveKeyTokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

func redactValue(v any) any {
	switch tv := v.(type) {
	case string:
		return redactString(tv)
	case map[string]any:
		return RedactProperties(tv)
	case []any:
		cp := make([]any, len(tv))
		for i, elem := range tv {
			cp[i] = redactValue(elem)
		}
		return cp
	default:
		return v
	}
}

// StripNUL removes the NUL characters of s, which PostgreSQL does not store.
func StripNUL(s string) string { return strings.ReplaceAll(s, "\x00", "") }

func redactString(s string) string {
	s = StripNUL(s)
	s = reBearer.ReplaceAllString(s, "Bearer "+RedactedValue)
	s = reJWT.ReplaceAllString(s, RedactedValue)
	s = reKeyPref.ReplaceAllString(s, RedactedValue)
	return s
}
