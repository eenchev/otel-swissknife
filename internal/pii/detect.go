package pii

import (
	"regexp"
	"slices"
	"strings"
)

// Kinds of findings.
const (
	Email      = "email"
	CreditCard = "credit_card"
	SSN        = "us_ssn"
	IBAN       = "iban"
	JWT        = "jwt"
	Bearer     = "bearer_token"
	APIKey     = "api_key"
	IPAddress  = "ip_address"
	SecretKey  = "secret_key" // a key such as password or token with a value
)

// Levels of findings.
const (
	High   = "high"
	Medium = "medium"
	Low    = "low"
)

type detector struct {
	kind, level string
	// pattern finds the value. It is RE2, so OTTL replace_pattern can use
	// it as it is.
	pattern string
	re      *regexp.Regexp
	pre     func(string) bool // a cheap test before the expression
	valid   func(string) bool // an optional check of each match
}

// cardDigits finds 13 digits with at most one space or dash between them.
func cardDigits(s string) bool {
	n, sep := 0, false
	for i := range len(s) {
		switch c := s[i]; {
		case isDigit(c):
			n++
			if n >= 13 {
				return true
			}
			sep = false
		case (c == ' ' || c == '-') && !sep:
			sep = true
		default:
			n, sep = 0, false
		}
	}
	return false
}

// ssnDashes finds the dashes of 123-45-6789 with a digit after each.
func ssnDashes(s string) bool {
	for i := 3; i+7 < len(s); i++ {
		if s[i] == '-' && s[i+3] == '-' && isDigit(s[i+1]) && isDigit(s[i+4]) {
			return true
		}
	}
	return false
}

// ibanStart finds the country and the check digits of an IBAN.
func ibanStart(s string) bool {
	for i := 0; i+15 <= len(s); i++ {
		if isUpper(s[i]) && isUpper(s[i+1]) && isDigit(s[i+2]) && isDigit(s[i+3]) {
			return true
		}
	}
	return false
}

// ipDots finds digits and dots without a gap, with three dots.
func ipDots(s string) bool {
	n := 0
	for i := range len(s) {
		switch {
		case s[i] == '.':
			n++
			if n >= 3 {
				return true
			}
		case !isDigit(s[i]):
			n = 0
		}
	}
	return false
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }

// keyPrefixes are the starts of the API keys that the expression finds.
var keyPrefixes = []string{
	"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "glpat-", "xox", "sk_live_", "AKIA",
}

func apiKeyPrefix(s string) bool {
	return len(s) >= 15 && slices.ContainsFunc(keyPrefixes, func(p string) bool { return strings.Contains(s, p) })
}

func has(sub string) func(string) bool {
	return func(s string) bool { return strings.Contains(s, sub) }
}

var detectors = []*detector{
	{
		kind: Email, level: Medium, pre: has("@"),
		pattern: `[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`,
	},
	{kind: CreditCard, level: High, pattern: `\b(?:\d[ -]?){12,18}\d\b`, pre: cardDigits, valid: luhn},
	{kind: SSN, level: High, pattern: `\b\d{3}-\d{2}-\d{4}\b`, pre: ssnDashes},
	{kind: IBAN, level: High, pattern: `\b[A-Z]{2}\d{2}[A-Z0-9]{11,30}\b`, pre: ibanStart, valid: ibanOK},
	{kind: JWT, level: High, pattern: `\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]+`, pre: has("eyJ")},
	{
		kind: Bearer, level: High, pattern: `(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}`,
		pre: func(s string) bool { return strings.Contains(strings.ToLower(s), "bearer") },
	},
	{
		kind: APIKey, level: High,
		pattern: `\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{22,}|glpat-[A-Za-z0-9_-]{20,}|` +
			`xox[abprs]-[A-Za-z0-9-]{10,}|sk_live_[A-Za-z0-9]{16,}|AKIA[0-9A-Z]{16})\b`,
		pre: apiKeyPrefix,
	},
	{
		kind: IPAddress, level: Low,
		pattern: `\b(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\b`,
		pre:     ipDots,
	},
}

func init() {
	for _, d := range detectors {
		d.re = regexp.MustCompile(d.pattern)
	}
}

// luhn checks the digits of a card number.
func luhn(s string) bool {
	var ds []int
	for i := range len(s) {
		if c := s[i]; c >= '0' && c <= '9' {
			ds = append(ds, int(c-'0'))
		}
	}
	if len(ds) < 13 || len(ds) > 19 {
		return false
	}
	sum := 0
	for i := range ds {
		d := ds[len(ds)-1-i]
		if i%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

// ibanOK checks the mod-97 checksum of an IBAN.
func ibanOK(s string) bool {
	r := s[4:] + s[:4]
	rem := 0
	for i := range len(r) {
		c := r[i]
		switch {
		case c >= '0' && c <= '9':
			rem = (rem*10 + int(c-'0')) % 97
		case c >= 'A' && c <= 'Z':
			rem = (rem*100 + int(c-'A') + 10) % 97
		default:
			return false
		}
	}
	return rem == 1
}

// secretWords are key parts that name a secret.
var secretWords = map[string]bool{
	"password": true, "passwd": true, "pwd": true, "secret": true, "token": true, "apikey": true,
	"authorization": true, "cookie": true, "credentials": true, "credential": true,
}

// secretKey reports whether an attribute key names a secret, for example
// db.password, http.request.header.authorization or api_key.
func secretKey(k string) bool {
	parts := strings.FieldsFunc(strings.ToLower(k), func(r rune) bool { return r == '.' || r == '_' || r == '-' })
	for i, p := range parts {
		if secretWords[p] || (p == "api" && i+1 < len(parts) && parts[i+1] == "key") ||
			(p == "private" && i+1 < len(parts) && parts[i+1] == "key") {
			return true
		}
	}
	return false
}

// redacted values are not findings.
func redacted(v string) bool {
	switch strings.ToLower(strings.Trim(v, "*<>[]() ")) {
	case "", "redacted", "masked", "hidden", "xxx", "<redacted>":
		return true
	}
	return strings.Trim(v, "*") == ""
}

// mask keeps the first and last characters of a found value.
func mask(s string) string {
	if len(s) <= 4 {
		return strings.Repeat("*", len(s))
	}
	n := min(len(s)-2, 12)
	return s[:1] + strings.Repeat("*", n) + s[len(s)-1:]
}
