package config

import (
	"fmt"
	"io"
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
	"accept-encoding": {}, "idempotency-key": {}, "x-idempotency-key": {},
}

// Headers is the transport-neutral representation of custom HTTP headers.
type Headers map[string]string

// HeaderRefs is the transport-neutral representation of custom HTTP header
// references. It is kept separate from Headers so a reference such as
// env:NAME can never be mistaken for a literal header value.
type HeaderRefs map[string]string

// SensitiveHeaderName reports whether an HTTP header name commonly carries
// credentials or other sensitive values. It drives plaintext warnings; header
// values are always redacted in aggregate config output regardless of name.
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
// case-insensitive as required by HTTP. Profile header references are resolved
// only for headers that survive the merge (and only after the caller has
// decided whether the profile headers are sent at all), so an unavailable
// keyring cannot block an override and skipped headers are never dereferenced.
func ResolveHeaders(profile Headers, refs HeaderRefs, profileName string, flags []string, warn io.Writer) (Headers, error) {
	if warn == nil {
		warn = os.Stderr
	}
	normalizedHeaders, normalizedRefs, err := NormalizeHeaderSources(profile, refs, profileName)
	if err != nil {
		return nil, err
	}
	headersSource, refsSource, _ := headerSourceLabels(profileName)

	type sourceKind int
	const (
		fromProfile sourceKind = iota
		fromEnv
		fromFlag
	)
	type candidate struct {
		name   string
		value  string
		ref    string
		source string
		kind   sourceKind
	}
	candidates := make(map[string]candidate, len(normalizedHeaders)+len(normalizedRefs))
	for _, name := range sortedStringKeys(normalizedHeaders) {
		candidates[name] = candidate{name: name, value: normalizedHeaders[name], source: headersSource, kind: fromProfile}
	}
	for _, name := range sortedStringKeys(normalizedRefs) {
		candidates[name] = candidate{name: name, ref: normalizedRefs[name], source: refsSource, kind: fromProfile}
	}

	if env := os.Getenv("PVE_CLI_HEADERS"); env != "" {
		for i, line := range strings.Split(env, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			source := fmt.Sprintf("PVE_CLI_HEADERS line %d", i+1)
			name, value, err := ParseHeaderLine(line, source)
			if err != nil {
				return nil, err
			}
			candidates[name] = candidate{name: name, value: value, source: source, kind: fromEnv}
		}
	}

	for i, line := range flags {
		source := fmt.Sprintf("--header flag %d", i+1)
		name, value, err := ParseHeaderLine(line, source)
		if err != nil {
			return nil, err
		}
		candidates[name] = candidate{name: name, value: value, source: source, kind: fromFlag}
	}

	names := make([]string, 0, len(candidates))
	for name := range candidates {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make(Headers, len(candidates))
	for _, name := range names {
		c := candidates[name]
		value := c.value
		if c.ref != "" {
			v, err := ResolveSecretRef(c.ref)
			if err != nil {
				return nil, errf("%s: header %q reference %s: %v", c.source, name, c.ref, err)
			}
			if v == "" {
				return nil, errf("%s: header %q reference %s resolved to an empty value", c.source, name, c.ref)
			}
			_, validated, err := ValidateHeader(name, v, fmt.Sprintf("%s reference %s", c.source, c.ref))
			if err != nil {
				return nil, err
			}
			value = validated
		}
		result[name] = value
	}
	for _, name := range names {
		c := candidates[name]
		if c.ref != "" || !SensitiveHeaderName(name) {
			continue
		}
		switch c.kind {
		case fromFlag:
			fmt.Fprintf(warn, "[pc] warning: sensitive header %q is passed in plaintext via --header (visible in shell history and the process table); prefer profile header_refs (env:NAME or keyring://service/key)\n", name)
		case fromEnv:
			fmt.Fprintf(warn, "[pc] warning: sensitive header %q is passed in plaintext via PVE_CLI_HEADERS; prefer profile header_refs (env:NAME or keyring://service/key)\n", name)
		default:
			fmt.Fprintf(warn, "[pc] warning: sensitive header %q is stored in plaintext in %s; prefer header_refs (env:NAME or keyring://service/key) or `pc config header set` to store it in the OS keyring\n", name, c.source)
		}
	}
	return result, nil
}

// NormalizeHeaders validates and canonicalizes a persisted header map. It is
// exported for the config editing commands so listing/saving use the same
// validation rules as request-time resolution.
func NormalizeHeaders(headers Headers, source string) (Headers, error) {
	normalized := make(Headers, len(headers))
	for _, name := range sortedStringKeys(headers) {
		canonical, value, err := ValidateHeader(name, headers[name], source)
		if err != nil {
			return nil, fmt.Errorf("%w; remove the saved entry with `pc config header delete %q`", err, name)
		}
		normalized[canonical] = value
	}
	return normalized, nil
}

// NormalizeHeaderRefs validates and canonicalizes persisted header references.
func NormalizeHeaderRefs(refs HeaderRefs, source string) (HeaderRefs, error) {
	normalized := make(HeaderRefs, len(refs))
	for _, name := range sortedStringKeys(refs) {
		canonical, err := ValidateHeaderReference(name, refs[name], source)
		if err != nil {
			return nil, fmt.Errorf("%w; remove the saved entry with `pc config header delete %q`", err, name)
		}
		normalized[canonical] = refs[name]
	}
	return normalized, nil
}

// NormalizeHeaderSources validates and canonicalizes a profile's literal
// headers and header references and rejects any header name present in both.
func NormalizeHeaderSources(headers Headers, refs HeaderRefs, profileName string) (Headers, HeaderRefs, error) {
	headersSource, refsSource, label := headerSourceLabels(profileName)
	normalizedHeaders, err := NormalizeHeaders(headers, headersSource)
	if err != nil {
		return nil, nil, err
	}
	normalizedRefs, err := NormalizeHeaderRefs(refs, refsSource)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range sortedStringKeys(normalizedHeaders) {
		if _, ok := normalizedRefs[name]; ok {
			return nil, nil, errf("%s: header %q is set in both headers and header_refs; remove one with `pc config header delete %q`", label, name, name)
		}
	}
	return normalizedHeaders, normalizedRefs, nil
}

// ValidateHeaderReference validates a header name and a reference string
// (env:NAME or keyring://service/key), returning the canonical header name.
func ValidateHeaderReference(name, ref, source string) (string, error) {
	canonical, _, err := ValidateHeader(name, "", source)
	if err != nil {
		return "", err
	}
	if err := ValidateSecretRef(ref); err != nil {
		return "", errf("%s: header %q: %v", source, canonical, err)
	}
	return canonical, nil
}

func headerSourceLabels(profileName string) (headersSource, refsSource, label string) {
	if profileName == "" {
		return "profile headers", "profile header_refs", "profile headers"
	}
	return fmt.Sprintf("profile %q headers", profileName),
		fmt.Sprintf("profile %q header_refs", profileName),
		fmt.Sprintf("profile %q", profileName)
}

func sortedStringKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// ParseHeaderLine parses a Name: value input and returns its canonical name
// and trimmed value. The source is included in errors without echoing values.
func ParseHeaderLine(line, source string) (string, string, error) {
	name, value, ok := strings.Cut(line, ":")
	if !ok || strings.TrimSpace(name) == "" {
		return "", "", errf("%s: malformed header line; expected Name: value", source)
	}
	return ValidateHeader(strings.TrimSpace(name), strings.TrimSpace(value), source)
}

// CanonicalHeaderName validates a field name using RFC 7230's tchar set and
// returns Go's canonical MIME spelling. It intentionally does not reject
// reserved names, so a malformed/legacy entry can still be removed.
func CanonicalHeaderName(name, source string) (string, error) {
	if name == "" {
		return "", errf("%s: invalid header name %q", source, name)
	}
	for _, c := range []byte(name) {
		if !isHeaderTokenChar(c) {
			return "", errf("%s: invalid header name %q (field names must use RFC 7230 tchar characters)", source, name)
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
		return "", "", errf("%s: header %q is reserved and controlled by the client", source, name)
	}
	if strings.HasPrefix(strings.ToLower(name), "sec-websocket-") {
		return "", "", errf("%s: header %q is reserved and controlled by the client", source, name)
	}
	for i := 0; i < len(value); i++ {
		b := value[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return "", "", errf("%s: header %q value must not contain control bytes other than HTAB", source, name)
		}
	}
	return canonical, value, nil
}

func isHeaderTokenChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
		strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c))
}
