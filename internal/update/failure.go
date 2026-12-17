package update

import (
	"errors"
	"fmt"
)

// Failure exposes a stable diagnosis without publishing transport errors, which
// can contain proxy credentials or signed release-asset query strings.
type Failure struct {
	Stage         string
	Code          string
	Retryable     bool
	Attempts      int
	HTTPStatus    int
	ExpectedBytes int64
	ActualBytes   int64
	Message       string
	cause         error
	hasSize       bool
}

func (f *Failure) Error() string {
	if f.Attempts > 1 {
		return fmt.Sprintf("%s（已尝试 %d 次）", f.Message, f.Attempts)
	}
	return f.Message
}

func (f *Failure) Unwrap() error { return f.cause }

// ErrorDetails adds machine-readable diagnostics to existing JSON responses.
// The human-readable error remains available through err.Error().
func ErrorDetails(err error) map[string]any {
	var f *Failure
	if !errors.As(err, &f) {
		return nil
	}
	detail := map[string]any{
		"stage":      f.Stage,
		"error_code": f.Code,
		"retryable":  f.Retryable,
	}
	if f.Attempts > 0 {
		detail["attempts"] = f.Attempts
	}
	if f.HTTPStatus > 0 {
		detail["http_status"] = f.HTTPStatus
	}
	if f.hasSize {
		detail["expected_bytes"] = f.ExpectedBytes
		detail["actual_bytes"] = f.ActualBytes
	}
	return detail
}
