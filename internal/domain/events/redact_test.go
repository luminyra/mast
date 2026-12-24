package events

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func redacted(name string, props map[string]any) map[string]any {
	e := Event{Name: name, Properties: props}
	e.Redact()
	return e.Properties
}

func TestRedactText(t *testing.T) {
	const pem = "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBg\n-----END PRIVATE KEY-----"
	for in, want := range map[string]string{
		// Credentials.
		"sk-proj-abcdefghijklmnopqrstuvwxyz123456": "[REDACTED:api_key]",
		"ghp_abcdefghijklmnopqrstuvwxyz0123456789": "[REDACTED:api_key]",
		"AKIAIOSFODNN7EXAMPLE":                     "[REDACTED:api_key]",
		"mk_abcdefghijkl":                          "[REDACTED:api_key]",
		"mr_AbCdEfGhIjKlMnOpQrStUvWxYz012345":      "[REDACTED:api_key]",
		"mr_jonathan_alexander_smith":              "mr_jonathan_alexander_smith",
		"bk_abcdefghijkl":                          "[REDACTED:api_key]",
		"sk_abcdefghijkl":                          "[REDACTED:api_key]",
		"pk_abcdefghijkl":                          "[REDACTED:api_key]",
		"whsec_abcdefghijkl":                       "[REDACTED:api_key]",
		"postgres://app:s3cretpw@db/app":           "postgres://app:[REDACTED:password]@db/app",
		"https://x/cb?access_token=abc123&page=2":  "https://x/cb?access_token=[REDACTED:secret]&page=2",
		"Basic dXNlcjpwYXNzd29yZA==":               "Basic [REDACTED:credential]",
		pem:                                        "[REDACTED:private_key]",
		"Authorization: Bearer abcdefgh12345678 and sk_live1234567890abcd": "Authorization: Bearer [REDACTED:credential] and [REDACTED:api_key]",
		"eyJhbGciOiJ9.eyJzdWIiOiJ9.c2lnbmF0dXJl":                           "[REDACTED:jwt]",
		// Personal data.
		"mail ada@example.com":     "mail a***@example.com",
		"call +8613800138000":      "call +86*******8000",
		"手机13800138000":            "手机13*****8000",
		"card 4111 1111 1111 1111": "card **** **** **** 1111",
		"11010519491231002X":       "1****************X",
		"from 10.1.2.3 and ::1":    "from [REDACTED:ip] and [REDACTED:ip]",
		"a\x00b":                   "ab",
	} {
		if got := redacted("page.viewed", map[string]any{"note": in})["note"]; got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestRedactNames(t *testing.T) {
	hidden := []string{
		"password", "passwd", "secret", "token", "api_key", "apikey", "authorization", "cookie", "private_key",
		"credit_card", "card_number", "cvv", "ssn", // as before veil
		"pwd_hash", "passcode2", "otpCode", "cvc2", "card_security_code", "social_security_number",
		"password_hash", "credit_card_last4", "ssn_last4", "user_ssn", "client-secret-2", "apiKeyValue", "cookies",
		"access_token", "refreshToken", "X-Api-Key", "otp", "signature", "credentials",
		// "token" as a word anywhere, however the words are joined.
		"token_value", "access_token_raw", "session_token_v2", "token2", "token_1", "token-value", "token.value", "token value",
		"tokenValue", "accessTokenRaw", "sessionTokenV2", "TOKEN_VALUE", "APITokenRaw", "accessTOKENValue", "HTTPTokenID", "XToken",
		"tokenvalue", "accesstoken", "accesstokenraw", "sessiontokenv2", "tokenstring", "toKen_value",
		"token_id", "token_hash", "token_digest", "token_expires_at", "token_url", "token_hint", "id_token_hint", "next_page_token",
		"tokenized_card", "tokenizationData", "token_type_token", "token_count_token", "refresh_token_and_max_tokens", "token_count_secret",
		// So does "ssn".
		"ssn_hash", "customer_ssn_raw", "customerSsnRaw", "userSSNHash", "SSN", "ssn2", "ssnlast4", "ssnumber", "userssn", "userssnhash", "userssnid", "customerssnurl", "ssn-value",
		// A PIN, also where it could be another sort of pin.
		"pin", "PIN", "card_pin", "cardPin", "cardPIN", "card-pin", "pin_code", "pinCode", "PINCode", "PINcode", "pincode", "PIN_CODE", "pin2",
		"pin_hash", "pin_number", "pinNo", "pin_block", "user_pin", "userpin", "userpincode", "new_pin", "admin_pin", "cardpins", "card_pins",
		"pin_value", "card_pin_raw", "encrypted_pin", "map_pin_code", "chat_pin", "pin_count_pin", "pin_date",
		"jwt", "JWT", "user_jwt", "userJwt", "userJWT", "userjwt", "jwt_value", "jwt_payload", "jwts", "JWTs", "private_key_jwt",
		"iban", "IBAN", "iban_number", "ibanNumber", "IBANNumber", "user_iban", "userIBAN", "useriban", "ibannumber", "ibans", "iban_last4", "iban2",
		"passport", "passport_no", "passportNo", "passport_number", "userPassport", "userpassport", "passportno", "passports", "passport_country",
		// session_id is kept, credentials of a session are not.
		"session_token", "sessionToken", "session_secret", "sessionSecret", "session_cookie", "session_id_token", "session_jwt", "session_pin",
	}
	kept := []string{
		"max_tokens", "token_count", "tokens_used", "tokenizer", "classname", "plan", "amount", "author", "card_type", "session_length",
		"token_type", "token_limit", "prompt_tokens", "tokenCount", "maxTokens", "MAX_TOKENS", "maxtokens", "tokencount", "tokensize", "tokens",
		"promptTokenCount", "access_token_type", "token_type_hint", "total_tokens_v2", "max_token", "cost_per_token", "input_cost_per_audio_token",
		"output_token_details", "tokens_per_second", "token_budget", "token_price", "tokenUsage",
		"class_name", "className", "cssname", "rssname", "passnumber", "businessname", "businessnumber", "process_node", "fitnessnotes", "go_to_kennel",
		"session_id", "sessionId", "sessionID", "sessionid", "SESSION_ID", "session-id", "session_ids", "session_count",
		// Pins on a map or a board, what is pinned, and what is said of a PIN.
		"pinned", "is_pinned", "isPinned", "pinned_at", "pinnedVersion", "unpin", "unpinned", "pinning", "pins", "total_pins", "pins_count",
		"pin_count", "pinCount", "pin_id", "pinId", "pin_color", "pinColor", "pin_time", "pinTime", "pin_position", "pin_lat", "pin_to_top",
		"pin_type", "pin_status", "pin_length", "pin_attempts", "card_pin_attempts", "map_pin", "mapPin", "is_pin", "gpio_pin",
		// Words with these in them.
		"spin", "spinner", "shipping", "shippingCost", "mapping", "shopping", "typing", "ping", "ping_ms", "opinion", "pinterest", "pinyin",
		"happiness", "heapInuse", "topindent", "pink", "alpine", "pinpoint", "taliban", "ibanez",
	}
	for _, name := range hidden {
		for _, v := range []any{"x", 42.0, true, map[string]any{"a": 1.0}} {
			got := redacted("e", map[string]any{"in": []any{map[string]any{name: v}}})
			if want := map[string]any{"in": []any{map[string]any{name: RedactedValue}}}; !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %v is stored as %v", name, v, got)
			}
		}
	}
	for _, name := range kept {
		if got := redacted("e", map[string]any{name: 42.0}); got[name] != 42.0 {
			t.Errorf("%s: 42 is stored as %v", name, got[name])
		}
	}
	// A name that counts tokens may be that of the tokens themselves: text is
	// hidden unless it is a number.
	usage := map[string]any{"prompt": 12.0, "completion": "30", "model": "x9f3", "access_token": 7.0}
	if got, want := redacted("e", map[string]any{
		"access_tokens": []any{"x9f3", 3.0, true, nil}, "pushTokens": "x9f3", "max_tokens": "4096", "usage_tokens": usage,
		"tokens": "98237498237498237", "token_type": "Bearer", "token_count": "x9f3",
	}), map[string]any{
		"access_tokens": []any{RedactedValue, 3.0, true, nil}, "pushTokens": RedactedValue, "max_tokens": "4096",
		"usage_tokens": map[string]any{"prompt": 12.0, "completion": "30", "model": RedactedValue, "access_token": RedactedValue},
		"tokens":       RedactedValue, "token_type": "Bearer", "token_count": RedactedValue,
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("tokens\n got %v\nwant %v", got, want)
	}
	// The sessions of a user are counted and followed by their IDs.
	for _, name := range []string{"session_id", "sessionId", "sessionID", "session-id"} {
		for _, id := range []string{"s_x9f3k2", "550e8400-e29b-41d4-a716-446655440000", "1766468609123"} {
			if got := redacted("e", map[string]any{name: id})[name]; got != id {
				t.Errorf("%s: %s is stored as %v", name, id, got)
			}
		}
	}
	// Names hold personal data too. They stay apart.
	got := redacted("e", map[string]any{"ada@example.com": 1.0, "amy@example.com": 2.0, "n\x00": 3.0})
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, []string{"a***@example.com", "a***@example.com#2", "n"}) {
		t.Errorf("names %q", keys)
	}
}

// What mast itself reads must be stored as it came, even where it looks like
// personal data.
func TestRedactKeepsWhatMastReads(t *testing.T) {
	for _, s := range []string{"13800138000", "4111111111111111", "ada@example.com", "10.1.2.3", "sk_live1234567890abcd"} {
		value := 13800138000.0
		at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
		want := Event{
			EventID: s, AppID: s, Env: s, Name: ExposureEventName, SubjectID: s, AnonymousID: s, OrgID: s, Source: s,
			Value: &value, OccurredAt: at, ReceivedAt: at, Properties: map[string]any{"flag": s, "variant": s},
		}
		got := want
		got.Redact()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("exposure of %q changed to %+v", s, got)
		}
		// Only at the top of an exposure do these names mean anything.
		for name, props := range map[string]map[string]any{
			"page.viewed":     {"flag": s},
			ExposureEventName: {"in": map[string]any{"flag": s}},
		} {
			if out := redacted(name, props); reflect.DeepEqual(out, props) {
				t.Errorf("%s: %v is kept", name, props)
			}
		}
	}
	if got := redacted(ExposureEventName, map[string]any{"flag": "new\x00", "variant": 1.0, "reason": "rule"}); !reflect.DeepEqual(got,
		map[string]any{"flag": "new", "variant": 1.0, "reason": "rule"}) {
		t.Errorf("exposure: %v", got)
	}
}

func TestRedactKeepsAnalytics(t *testing.T) {
	const doc = `{
		"amount": 13800138000, "card_like": 4111111111111111, "at_ms": 1766484000000, "ratio": 0.4111111111111111, "yes": true, "none": null,
		"time": "2026-12-23T10:00:00Z", "local": "2026-12-23 18:00:00.123+08:00", "date": "2026-12-23", "compact": "20261223100000",
		"clock": "10:00:00", "unix": "1766484000", "unix_ms": "1766484000000", "unix_ns": "1766484000000000000",
		"duration": "1h30m", "number": "1234567.89", "negative": "-42", "currency": "CNY", "plan": "pro", "path": "/pricing?page=2&sort=asc",
		"uuid": "550e8400-e138-1234-8567-446655440000", "order_id": "4111111111111111", "messageId": "6222021234567890128",
		"id": "13800138000", "item_ids": ["13800138000", "4111111111111111"], "app_version": "10.2.3.4", "sdkVersion": "1.2.3.4",
		"user_agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36",
		"nested": {"items": [{"sku": "SKU-1042", "qty": 3, "price": 19.99}]}
	}`
	var in map[string]any
	if err := json.Unmarshal([]byte(doc), &in); err != nil {
		t.Fatal(err)
	}
	got := redacted("order.paid", in)
	for k, v := range in {
		if !reflect.DeepEqual(got[k], v) {
			t.Errorf("%s: %v is stored as %v", k, v, got[k])
		}
	}
	// An identifier may still be an email address or a key.
	got = redacted("e", map[string]any{"user_id": "ada@example.com", "client_id": "sk_live1234567890abcd"})
	if got["user_id"] != "a***@example.com" || got["client_id"] != "[REDACTED:api_key]" {
		t.Errorf("identifiers: %v", got)
	}
}

func TestRedactCopies(t *testing.T) {
	props := func() map[string]any {
		return map[string]any{"a": []any{"ada@example.com"}, "b": map[string]any{"token": "x"}}
	}
	in := props()
	first := redacted("e", in)
	if !reflect.DeepEqual(in, props()) {
		t.Errorf("the properties passed in changed to %v", in)
	}
	if again := redacted("e", first); !reflect.DeepEqual(again, first) {
		t.Errorf("redacting twice: %v, then %v", first, again)
	}
	if got := redacted(ExposureEventName, nil); got != nil {
		t.Errorf("no properties became %v", got)
	}
}

func BenchmarkRedact(b *testing.B) {
	for name, props := range map[string]map[string]any{
		"small": {"path": "/pricing", "plan": "pro"},
		"page": {
			"url": "https://shop.example/products/42?ref=mail&campaign=winter", "referrer": "https://search.example/", "title": "Winter boots",
			"user_agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36",
			"width":      1920.0, "height": 1080.0, "locale": "zh-CN", "session_id": "550e8400-e29b-41d4-a716-446655440000", "logged_in": true,
		},
		"text": {"message": strings.Repeat("The quick brown fox jumps over the lazy dog. ", 40)},
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				redacted("page.viewed", props)
			}
		})
	}
}
