package events

import (
	"slices"
	"strings"
	"unicode"

	"github.com/luminyra/veil"
)

// secretWords hide the value of a property wherever they are in its name,
// which is compared in lower case and without separators.
var secretWords = []string{
	"password", "passwd", "pwd", "passphrase", "passcode", "secret", "apikey",
	"authorization", "cookie", "privatekey", "otpcode",
	"creditcard", "cardnumber", "cvv", "cvc", "securitycode", "socialsecurity",
	"jwt", "passport",
}

var separators = strings.NewReplacer("_", "", "-", "", ".", "", " ", "")

// What the name of a property says about its value.
type meaning uint8

const (
	open   meaning = iota // nothing
	count                 // it counts tokens, so only numbers are kept
	secret                // it is hidden
)

// Words beside "token" that make it a unit and not a credential.
var (
	tokenKinds    = []string{"type", "types", "kind", "kinds", "izer"}
	tokenMeasures = []string{
		"count", "counts", "limit", "limits", "usage", "used", "budget", "quota", "length", "size", "total", "cost", "price", "rate",
	}
	tokenAmounts = []string{"max", "min", "num", "total", "prompt", "completion", "input", "output", "cached", "reasoning"}
)

// Words beside "pin". A PIN is a few digits, which nothing but the name gives
// away, so "pin" is one unless these say otherwise.
var (
	// pinHolders have a PIN, not a pin on a map or a pinned message.
	pinHolders = []string{
		"account", "admin", "atm", "backup", "bank", "card", "confirm", "credit", "customer", "debit", "device", "guest", "login", "my",
		"new", "old", "payment", "recovery", "reset", "security", "sim", "transaction", "unlock", "user", "wallet",
	}
	// pinValues follow "pin" or "iban" in names of the PIN or IBAN itself.
	pinValues = []string{"block", "code", "codes", "hash", "no", "num", "number", "numbers", "value"}
	// pinPlaces come before the pin of a map, a board or a circuit, and "is"
	// before a boolean.
	pinPlaces = []string{"board", "drop", "dropped", "gpio", "is", "location", "map"}
	// pinDetails follow "pin" in names whose value is no PIN, whichever
	// sort of pin it is.
	pinDetails = []string{
		"at", "attempts", "board", "category", "color", "colour", "comment", "count", "enabled", "icon", "id", "ids", "image", "index",
		"label", "lat", "latitude", "length", "limit", "lng", "location", "lon", "longitude", "map", "message", "name", "order", "position",
		"post", "rank", "required", "set", "shape", "size", "state", "status", "style", "time", "title", "to", "top", "total", "type",
		"url", "verified", "x", "y",
	}
)

// otherKeys are the names that veil takes for secret, except those with
// "token", which tokenName judges.
var otherKeys = func() *veil.Redactor {
	keys := slices.DeleteFunc(veil.DefaultKeys(), func(k string) bool { return k == "token" })
	r, err := veil.NewRedactor(veil.Rules{NoDefaultKeys: true, Keys: keys})
	if err != nil {
		panic(err)
	}
	return r
}()

func meaningOf(name string) meaning {
	if otherKeys.HidesKey(name) {
		return secret
	}
	lower := strings.ToLower(name)
	compact := separators.Replace(lower)
	for _, word := range secretWords {
		if strings.Contains(compact, word) {
			return secret
		}
	}
	if strings.Contains(lower, "ssn") && ssnName(words(name)) {
		return secret
	}
	if strings.Contains(lower, "pin") && (joined(compact, "pin") || pinName(words(name))) {
		return secret
	}
	if strings.Contains(lower, "iban") && (joined(compact, "iban") || ibanName(words(name))) {
		return secret
	}
	if strings.Contains(lower, "token") {
		return tokenName(words(name))
	}
	return open
}

// words splits a name such as access_token-raw, accessTokenV2 or HTTPToken
// into its words, in lower case. Digits are words of their own.
func words(name string) []string {
	var out []string
	runes := []rune(name)
	start := 0
	cut := func(end int) {
		if start < end {
			out = append(out, strings.ToLower(string(runes[start:end])))
		}
		start = end
	}
	for i, c := range runes {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			cut(i)
			start = i + 1
			continue
		}
		if i == start {
			continue
		}
		last := runes[i-1]
		switch {
		case unicode.IsDigit(c) != unicode.IsDigit(last),
			unicode.IsUpper(c) && !unicode.IsUpper(last),
			unicode.IsUpper(c) && i+1 < len(runes) && unicode.IsLower(runes[i+1]):
			cut(i)
		}
	}
	cut(len(runes))
	return out
}

// ssnName reports whether one of words is a social security number, also
// where it is written together with others, as in userssnid or ssnhash. Words
// such as classname and businessnumber have a vowel on both sides of "ssn",
// and cssname and rssname begin with a word of their own.
func ssnName(words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool {
		if strings.HasPrefix(w, "ssn") {
			return true
		}
		for {
			before, after, found := strings.Cut(w, "ssn")
			if !found {
				return false
			}
			vowels := after != "" && strings.ContainsRune("aeiou", rune(after[0])) &&
				(before == "c" || before == "r" || before != "" && strings.ContainsRune("aeiou", rune(before[len(before)-1])))
			if !vowels {
				return true
			}
			w = after
		}
	})
}

// joined reports whether s is word written together with one that says whose
// it is or what of it, as in cardpin, pincode and useribannumber. Other words
// have "pin" in them too, such as spinner and shipping.
func joined(s, word string) bool {
	before, after, found := strings.Cut(s, word)
	return found && (before != "" || after != "") &&
		(before == "" || slices.Contains(pinHolders, before)) &&
		(after == "" || slices.Contains(pinValues, after) || after == "s" && before != "")
}

// pinName tells names of a PIN, such as card_pin and pin_hash, from those of
// pins on a map and of what is pinned, such as map_pin and pin_color. "pins"
// are the latter unless they have a holder, as in card_pins.
func pinName(words []string) bool {
	for i, w := range words {
		before, after := "", ""
		if i > 0 {
			before = words[i-1]
		}
		if i+1 < len(words) {
			after = words[i+1]
		}
		switch {
		case slices.Contains(pinDetails, after):
		case w == "pin" && (after != "" || !slices.Contains(pinPlaces, before)),
			w == "pins" && slices.Contains(pinHolders, before),
			joined(w, "pin"):
			return true
		}
	}
	return false
}

func ibanName(words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return w == "iban" || w == "ibans" || joined(w, "iban") })
}

// tokenName tells names of credentials, such as access_token_raw, from those
// that count tokens of text or say which kind one is. What is not known to be
// harmless is a credential. "tokens" may be either, so it counts.
func tokenName(words []string) meaning {
	// Split words written together, such as sessiontokenv2.
	var parts []string
	for _, w := range words {
		for {
			before, after, found := strings.Cut(w, "token")
			if !found {
				break
			}
			if before != "" {
				parts = append(parts, before)
			}
			if rest, plural := strings.CutPrefix(after, "s"); plural && (rest == "" || slices.Contains(tokenMeasures, rest)) {
				parts = append(parts, "tokens")
				after = rest
			} else {
				parts = append(parts, "token")
			}
			w = after
		}
		if w != "" {
			parts = append(parts, w)
		}
	}
	found, result := false, open
	for i, w := range parts {
		if w != "token" && w != "tokens" {
			continue
		}
		found = true
		before, after := "", ""
		if i > 0 {
			before = parts[i-1]
		}
		if i+1 < len(parts) {
			after = parts[i+1]
		}
		switch {
		case slices.Contains(tokenKinds, after):
		case w == "tokens", slices.Contains(tokenMeasures, after), slices.Contains(tokenAmounts, before), slices.Contains(parts[:i], "per"):
			result = max(result, count)
		default:
			return secret
		}
	}
	if !found { // capitals in odd places, as in toKen
		return secret
	}
	return result
}
