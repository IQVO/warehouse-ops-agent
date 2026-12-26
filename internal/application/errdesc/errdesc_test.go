package errdesc_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/application/errdesc"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

type safeError struct{}

func (safeError) Error() string   { return "secret" }
func (safeError) LogSafe() string { return "known" }

type statusError struct{}

func (statusError) Error() string   { return "secret" }
func (statusError) HTTPStatus() int { return 502 }

func TestDescribe_NeverRepeatsTheErrorText(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"nil":       {nil, ""},
		"safe":      {fmt.Errorf("x: %w", safeError{}), "known"},
		"canceled":  {context.Canceled, "canceled"},
		"deadline":  {context.DeadlineExceeded, "deadline_exceeded"},
		"invalid":   {fmt.Errorf("secret: %w", ports.ErrUpstreamInvalidInput), "upstream_invalid_input"},
		"not found": {fmt.Errorf("secret: %w", ports.ErrUpstreamNotFound), "upstream_not_found"},
		"status":    {statusError{}, "http_502"},
		"transport": {&url.Error{Op: "Get", URL: "http://h/?q=secret", Err: errors.New("refused")}, "transport"},
		"other":     {errors.New("secret"), "error"},
	} {
		if got := errdesc.Describe(tc.err); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
