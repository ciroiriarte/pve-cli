package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// coerceScalar converts a flag-provided string to a typed value so typed config
// fields (bools like tls.verify, numbers like rate_limit.qps) round-trip
// correctly instead of being written as strings (which breaks typed loading).
func coerceScalar(s string) any {
	switch s {
	case "true":
		return true
	case "false":
		return false
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return s
}

// GetValue reads a dotted key (e.g. "current_context" or
// "profiles.home.server") from the config file at path.
func GetValue(path, dotted string) (string, error) {
	m, err := loadMap(path)
	if err != nil {
		return "", err
	}
	keys := strings.Split(dotted, ".")
	var cur any = m
	for _, k := range keys {
		node, ok := cur.(map[string]any)
		if !ok {
			return "", fmt.Errorf("key %q not found", dotted)
		}
		cur, ok = node[k]
		if !ok {
			return "", fmt.Errorf("key %q not found", dotted)
		}
	}
	if isAggregateValue(cur) {
		if strings.EqualFold(keys[len(keys)-1], "headers") {
			cur = redactHeaderValues(cur)
		} else {
			cur = redactAggregateValue(cur)
		}
	}
	return fmt.Sprintf("%v", cur), nil
}

// SetValue sets a dotted key to a string value in the config file at path,
// creating intermediate maps as needed, and writes it back. It reports whether
// saved headers were cleared because a profile's effective endpoint changed.
func SetValue(path, dotted, value string) (clearedHeaders bool, err error) {
	keys := strings.Split(dotted, ".")
	if len(keys) >= 3 && keys[0] == "profiles" && keys[1] != "" {
		switch keys[2] {
		case "headers":
			return false, errf("key %q cannot be set with `pc config set`; use `pc config header set <name> <value>` or `pc config header set <name> --ref env:NAME|keyring://service/key`", dotted)
		case "header_refs":
			return false, errf("key %q cannot be set with `pc config set`; use `pc config header set <name> --ref env:NAME|keyring://service/key`", dotted)
		}
	}
	m, err := loadMap(path)
	if err != nil {
		return false, err
	}
	if isProfileEndpointPath(keys) {
		clearedHeaders = clearHeadersForEndpointChange(m, keys[1], keys[2], value)
	}
	cur := m
	for _, k := range keys[:len(keys)-1] {
		next, ok := cur[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[k] = next
		}
		cur = next
	}
	cur[keys[len(keys)-1]] = coerceScalar(value)

	b, err := yaml.Marshal(m)
	if err != nil {
		return false, err
	}
	if err := writeConfigFile(path, b); err != nil {
		return false, err
	}
	return clearedHeaders, nil
}

func isProfileEndpointPath(keys []string) bool {
	return len(keys) == 3 && keys[0] == "profiles" && keys[1] != "" && (keys[2] == "server" || keys[2] == "provider")
}

func clearHeadersForEndpointChange(m map[string]any, profileName, field, newValue string) bool {
	profiles, ok := m["profiles"].(map[string]any)
	if !ok {
		return false
	}
	profile, ok := profiles[profileName].(map[string]any)
	if !ok {
		return false
	}
	oldServer, _ := profile["server"].(string)
	oldProvider, _ := profile["provider"].(string)
	newServer, newProvider := oldServer, oldProvider
	if field == "server" {
		newServer = newValue
	} else {
		newProvider = newValue
	}
	if SameServerEndpoint(oldProvider, oldServer, newProvider, newServer) {
		return false
	}
	cleared := false
	if value, exists := profile["headers"]; exists {
		delete(profile, "headers")
		cleared = cleared || hasConfiguredHeaders(value)
	}
	if value, exists := profile["header_refs"]; exists {
		delete(profile, "header_refs")
		cleared = cleared || hasConfiguredHeaders(value)
	}
	return cleared
}

func hasConfiguredHeaders(value any) bool {
	switch headers := value.(type) {
	case map[string]any:
		return len(headers) > 0
	case map[string]string:
		return len(headers) > 0
	case nil:
		return false
	default:
		return true
	}
}

func isAggregateValue(value any) bool {
	switch value.(type) {
	case map[string]any, []any:
		return true
	default:
		return false
	}
}

func redactAggregateValue(value any) any {
	switch aggregate := value.(type) {
	case map[string]any:
		redacted := make(map[string]any, len(aggregate))
		for key, child := range aggregate {
			switch {
			case strings.EqualFold(key, "secret") && hasSecretValue(child):
				redacted[key] = "***redacted***"
			case strings.EqualFold(key, "headers"):
				redacted[key] = redactHeaderValues(child)
			default:
				redacted[key] = redactAggregateValue(child)
			}
		}
		return redacted
	case []any:
		redacted := make([]any, len(aggregate))
		for i, child := range aggregate {
			redacted[i] = redactAggregateValue(child)
		}
		return redacted
	default:
		return value
	}
}

func redactHeaderValues(value any) any {
	switch headers := value.(type) {
	case map[string]any:
		redacted := make(map[string]any, len(headers))
		for name := range headers {
			redacted[name] = "***redacted***"
		}
		return redacted
	case map[string]string:
		redacted := make(map[string]any, len(headers))
		for name := range headers {
			redacted[name] = "***redacted***"
		}
		return redacted
	default:
		return redactAggregateValue(value)
	}
}

func hasSecretValue(value any) bool {
	if value == nil {
		return false
	}
	if text, ok := value.(string); ok {
		return text != ""
	}
	return true
}

// loadMap loads the config file as a generic map (empty if the file is absent).
func loadMap(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		return nil, err
	}
	m := map[string]any{}
	if err := yaml.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	return m, nil
}
