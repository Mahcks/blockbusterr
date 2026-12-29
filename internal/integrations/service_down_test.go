package integrations

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestIsServiceDownOnlyForErrorsEveryRequestWouldRepeat(t *testing.T) {
	transport := fmt.Errorf("failed to execute request: %w", &requestError{cause: errors.New("connection refused")})
	timeout := fmt.Errorf("failed to execute request: %w", &requestError{cause: context.DeadlineExceeded})
	canceled := fmt.Errorf("failed to execute request: %w", &requestError{cause: context.Canceled})
	for name, test := range map[string]struct {
		err               error
		down, unreachable bool
	}{
		"refused":      {transport, true, true},
		"timed out":    {timeout, true, true},
		"canceled":     {canceled, false, false},
		"key rejected": {&APIError{Provider: "Seerr", StatusCode: http.StatusUnauthorized}, true, false},
		"forbidden":    {&APIError{Provider: "Seerr", StatusCode: http.StatusForbidden}, true, false},
		"server error": {&APIError{Provider: "Seerr", StatusCode: http.StatusInternalServerError}, false, false},
		"other":        {errors.New("decode failed"), false, false},
	} {
		if got := IsServiceDown(test.err); got != test.down {
			t.Errorf("%s: IsServiceDown = %t, want %t", name, got, test.down)
		}
		if got := IsUnreachable(test.err); got != test.unreachable {
			t.Errorf("%s: IsUnreachable = %t, want %t", name, got, test.unreachable)
		}
	}
}
