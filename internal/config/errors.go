package config

import "fmt"

// Error marks a configuration/credential problem so the CLI can map it to the
// auth/config exit code.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func errf(format string, args ...any) *Error {
	return &Error{msg: fmt.Sprintf(format, args...)}
}

// Errorf returns a configuration or credential error that the CLI maps to its
// auth/config exit code (2).
func Errorf(format string, args ...any) *Error {
	return errf(format, args...)
}
