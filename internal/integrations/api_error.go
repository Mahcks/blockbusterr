package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

const upstreamErrorBodyLimit = 4 << 10

// ErrNotConfigured reports that a service is missing the settings it needs.
var ErrNotConfigured = errors.New("not configured")

// ErrWrongApp reports that a server answered, but not as the app it was
// configured as, such as Sonarr's address in the Radarr settings.
var ErrWrongApp = errors.New("wrong app")

// wrongAppError is an ErrWrongApp whose message says what answered instead.
type wrongAppError string

func (err wrongAppError) Error() string { return string(err) }

func (err wrongAppError) Is(target error) bool { return target == ErrWrongApp }

// checkAppName confirms a /system/status answer came from the expected app.
// Radarr and Sonarr always report appName; an answer with neither an app name
// nor a version is not from either.
func checkAppName(want, appName, version string) error {
	if appName == "" && version == "" {
		return wrongAppError(fmt.Sprintf("this address did not answer like %s; check the %s URL", want, want))
	}
	if appName != "" && !strings.EqualFold(appName, want) {
		if len(appName) > 40 {
			appName = appName[:40]
		}
		return wrongAppError(fmt.Sprintf("this address is %q, not %s; check the %s URL", appName, want, want))
	}
	return nil
}

type APIError struct {
	Provider   string
	StatusCode int
	Code       string
}

func (err *APIError) Error() string {
	if err.StatusCode == http.StatusUnauthorized || err.StatusCode == http.StatusForbidden {
		return fmt.Sprintf("%s rejected the API key (status %d)", err.Provider, err.StatusCode)
	}
	return fmt.Sprintf("%s request failed with status %d", err.Provider, err.StatusCode)
}

func IsDuplicateError(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.StatusCode == http.StatusConflict || apiErr.Code == "MovieExistsValidator" || apiErr.Code == "SeriesExistsValidator"
}

func newAPIError(provider string, response *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(response.Body, upstreamErrorBodyLimit))
	code := providerErrorCode(body)
	// Upstream bodies can echo credentials in arbitrary fields or free-form messages.
	slog.Warn("Upstream API request failed", "provider", provider, "status", response.StatusCode)
	return &APIError{Provider: provider, StatusCode: response.StatusCode, Code: code}
}

func providerErrorCode(body []byte) string {
	var list []struct {
		Code string `json:"errorCode"`
	}
	if json.Unmarshal(body, &list) == nil && len(list) > 0 {
		return list[0].Code
	}
	var item struct {
		Code string `json:"errorCode"`
	}
	_ = json.Unmarshal(body, &item)
	return item.Code
}

// requestError keeps credential-bearing request URLs out of logs and history.
// Unwrap retains cancellation, timeout, and transport error inspection.
type requestError struct{ cause error }

func (err *requestError) Error() string {
	if errors.Is(err.cause, context.Canceled) {
		return "HTTP request canceled"
	}
	if errors.Is(err.cause, context.DeadlineExceeded) {
		return "HTTP request deadline exceeded"
	}
	return "HTTP transport failed"
}
func (err *requestError) Unwrap() error { return err.cause }

// IsServiceDown reports an error that every further request to the same
// service would repeat: the request never got an answer (refused, unreachable,
// timed out), or the service rejected the API key. A request canceled by its
// own context is not one: the caller stopped it.
func IsServiceDown(err error) bool {
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		return apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden
	}
	return IsUnreachable(err)
}

// IsUnreachable reports a request that never got an answer: refused,
// unreachable, or timed out. A request canceled by its own context is not one.
func IsUnreachable(err error) bool {
	transport, ok := errors.AsType[*requestError](err)
	return ok && !errors.Is(transport.cause, context.Canceled)
}

func doRequest(client *http.Client, req *http.Request) (*http.Response, error) {
	response, err := client.Do(req)
	if err != nil {
		return response, &requestError{cause: err}
	}
	return response, nil
}
