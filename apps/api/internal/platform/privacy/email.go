// Package privacy formats private fields for display at the HTTP boundary.
package privacy

import (
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"
)

// mail.ParseAddress accepts punctuation such as "/" and "?" in domains.
// Only display host labels so malformed input cannot append a path or query.
var domainLabel = regexp.MustCompile(`^[\p{L}\p{N}](?:[\p{L}\p{N}-]{0,61}[\p{L}\p{N}])?$`)

// MaskEmail retains the domain and at most the first character of the local part.
func MaskEmail(value string) string {
	if value == "" {
		return ""
	}
	local, domain, ok := strings.Cut(value, "@")
	if !ok || !strings.Contains(domain, ".") || len(domain) > 253 || !utf8.ValidString(value) {
		return "***"
	}
	for label := range strings.SplitSeq(domain, ".") {
		if !domainLabel.MatchString(label) {
			return "***"
		}
	}
	if parsed, err := mail.ParseAddress(value); err != nil || parsed.Name != "" || parsed.Address != value {
		return "***"
	}
	first, size := utf8.DecodeRuneInString(local)
	if first == '*' || size == len(local) {
		return "***@" + domain
	}
	return string(first) + "***@" + domain
}
