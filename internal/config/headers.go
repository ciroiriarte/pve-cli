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
	"connection": {}, "host": {}, "content-type": {}, "upgrade": {},
	"idempotency-key": {}, "x-idempotency-key": {},
}

// Headers is the transport-neutral representation of custom HTTP headers.
type Headers map[string]string

// SensitiveHeaderName reports whether an HTTP header name commonly carries
// credentials or other sensitive values that should be redacted in aggregate
// config output.
func SensitiveHeaderName(name string) bool {
	name = strings.ToLower(name)
	for _, marker := range []string{"authorization", "cookie", "token", "secret", "key", "password", "signature", "auth"} {
		if strings.Contains(name, marker) {
			return true
		}
	}
	return false
}

// HeaderFromMap converts transport-neutral headers to net/http's multi-value
// representation. Header names should already have been validated and
// canonicalized by ResolveHeaders or NormalizeHeaders.
func HeaderFromMap(headers map[string]string) http.Header {
	result := make(http.Header, len(headers))
	for name, value := range headers {
		result.Set(name, value)
	}
	return result
}

// ResolveHeaders merges profile, environment, then command-line headers. Names
// are validated and canonicalized before merging, so overrides are
// case-insensitive as required by HTTP.
func ResolveHeaders(profile Headers, profileName string, flags []string) (Headers, error) {
	result := make(Headers)
	source := "profile headers"
	if profileName != "" {
		source = fmt.Sprintf("profile %q headers", profileName)
	}
	profileHeaders, err := NormalizeHeaders(profile, source)
	if err != nil {
		return nil, err
	}
	for name, value := range profileHeaders {
		result[name] = value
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
			result[name] = value
		}
	}

	for i, line := range flags {
		name, value, err := ParseHeaderLine(line, fmt.Sprintf("--header flag %d", i+1))
		if err != nil {
			return nil, err
		}
		result[name] = value
	}
	return result, nil
}

// NormalizeHeaders validates and canonicalizes a persisted header map. It is
// exported for the config editing commands so listing/saving use the same
// validation rules as request-time resolution.
func NormalizeHeaders(headers Headers, source string) (Headers, error) {
	normalized := make(Headers, len(headers))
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
	if strings.HasPrefix(strings.ToLower(name), "sec-websocket-") {
		return "", "", fmt.Errorf("%s: header %q is reserved and controlled by the client", source, name)
	}
	for i := 0; i < len(value); i++ {
		b := value[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return "", "", fmt.Errorf("%s: header %q value must not contain control bytes other than HTAB", source, name)
		}
	}
	return canonical, value, nil
}

func isHeaderTokenChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
		strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c))
}
