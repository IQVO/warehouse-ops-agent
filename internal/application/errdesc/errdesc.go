// Package errdesc turns an error into a fixed, value-free class for logs and
// span statuses (ADR 0042). Error texts from upstream tools, peer agents and
// the model API quote what they were sent or answered, so they never reach a
// log line or a span.
package errdesc

import (
	"context"
	"errors"
	"net"
	"strconv"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// safe is implemented by an error that knows a text free of remote content.
type safe interface{ LogSafe() string }

type httpStatus interface{ HTTPStatus() int }

// Describe returns err's class, "" for nil.
func Describe(err error) string {
	var s safe
	var h httpStatus
	var n net.Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &s):
		return s.LogSafe()
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, ports.ErrUpstreamInvalidInput):
		return "upstream_invalid_input"
	case errors.Is(err, ports.ErrUpstreamNotFound):
		return "upstream_not_found"
	case errors.As(err, &h):
		return "http_" + strconv.Itoa(h.HTTPStatus())
	case errors.As(err, &n):
		return "transport"
	default:
		return "error"
	}
}
