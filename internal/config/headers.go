package config

import (
	"fmt"
	"net/http"
	"net/textproto"
	"os"
	"sort"
	"strings"
)

var reservedHeaders = map[string]struct{}{
	"authorization": {}, "proxy-authorization": {}, "cookie": {}, "set-cookie": {},
	"csrfpreventiontoken": {}, "content-length": {}, "transfer-encoding": {},
	"connection": {}, "host": {}, "content-type": {},
}

// ResolveHeaders merges profile, environment, then command-line headers. Names
// are validated and canonicalized before merging, so overrides are
// case-insensitive as required by HTTP.
func ResolveHeaders(profile map[string]string, profileName string, flags []string) (http.Header, error) {
	result := make(http.Header)
	source := "profile headers"
	if profileName != "" {
		source = fmt.Sprintf("profile %q headers", profileName)
	}
	profileHeaders, err := NormalizeHeaders(profile, source)
	if err != nil {
		return nil, err
	}
	for name, value := range profileHeaders {
		result.Set(name, value)
	}

	if env := os.Getenv("PVE_CLI_HEADERS"); env != "" {
		for i, line := range strings.Split(env, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			name, value, err := ParseHeaderLine(line, fmt.Sprintf("PVE_CLI_HEADERS line %d", i+1))
			if err != nil {
				return nil, err
			}
			result.Set(name, value)
		}
	}

	for i, line := range flags {
		name, value, err := ParseHeaderLine(line, fmt.Sprintf("--header flag %d", i+1))
		if err != nil {
			return nil, err
		}
		result.Set(name, value)
	}
	return result, nil
}

// NormalizeHeaders validates and canonicalizes a persisted header map. It is
// exported for the config editing commands so listing/saving use the same
// validation rules as request-time resolution.
func NormalizeHeaders(headers map[string]string, source string) (map[string]string, error) {
	normalized := make(map[string]string, len(headers))
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		canonical, value, err := ValidateHeader(name, headers[name], source)
		if err != nil {
			return nil, err
		}
		normalized[canonical] = value
	}
	return normalized, nil
}

// ParseHeaderLine parses a Name: value input and returns its canonical name
// and trimmed value. The source is included in errors without echoing values.
func ParseHeaderLine(line, source string) (string, string, error) {
	name, value, ok := strings.Cut(line, ":")
	if !ok || strings.TrimSpace(name) == "" {
		return "", "", fmt.Errorf("%s: malformed header line; expected Name: value", source)
	}
	return ValidateHeader(strings.TrimSpace(name), strings.TrimSpace(value), source)
}

// CanonicalHeaderName validates a field name using RFC 7230's tchar set and
// returns Go's canonical MIME spelling. It intentionally does not reject
// reserved names, so a malformed/legacy entry can still be removed.
func CanonicalHeaderName(name, source string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("%s: invalid header name %q", source, name)
	}
	for _, c := range []byte(name) {
		if !isHeaderTokenChar(c) {
			return "", fmt.Errorf("%s: invalid header name %q (field names must use RFC 7230 tchar characters)", source, name)
		}
	}
	return textproto.CanonicalMIMEHeaderKey(name), nil
}

// ValidateHeader validates a name/value pair, rejects headers controlled by
// the client, and canonicalizes its name.
func ValidateHeader(name, value, source string) (string, string, error) {
	canonical, err := CanonicalHeaderName(name, source)
	if err != nil {
		return "", "", err
	}
	if _, reserved := reservedHeaders[strings.ToLower(name)]; reserved {
		return "", "", fmt.Errorf("%s: header %q is reserved and controlled by the client", source, name)
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return "", "", fmt.Errorf("%s: header %q value must not contain CR, LF, or NUL", source, name)
	}
	return canonical, value, nil
}

func isHeaderTokenChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
		strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c))
}
