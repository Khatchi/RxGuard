package rxguard

import (
	"errors"
	"fmt"
	"net/http"
)

// APIError represents an RFC 9457 Problem Details error returned by the RxGuard HTTP API.
type APIError struct {
	StatusCode     int    `json:"status"`
	Type           string `json:"type"`
	Title          string `json:"title"`
	Detail         string `json:"detail"`
	Instance       string `json:"instance,omitempty"`
	RequestID      string `json:"request_id,omitempty"`
	DatasetVersion string `json:"dataset_version,omitempty"`
	RetryAfter     int    `json:"-"`
}

// Error implements the error interface with concise status, title, and detail context.
func (e *APIError) Error() string {
	if e.Detail != "" && e.Title != "" {
		return fmt.Sprintf("rxguard api error (%d %s): %s", e.StatusCode, e.Title, e.Detail)
	}
	if e.Detail != "" {
		return fmt.Sprintf("rxguard api error (%d): %s", e.StatusCode, e.Detail)
	}
	return fmt.Sprintf("rxguard api error (%d %s)", e.StatusCode, http.StatusText(e.StatusCode))
}

// IsNotFound reports whether err is an HTTP 404 APIError.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

// IsUnauthorized reports whether err is an HTTP 401 APIError.
func IsUnauthorized(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized
}

// IsRateLimited reports whether err is an HTTP 429 APIError.
func IsRateLimited(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusTooManyRequests
}

// IsValidationError reports whether err is an HTTP 400 or 422 APIError.
func IsValidationError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusBadRequest || apiErr.StatusCode == http.StatusUnprocessableEntity)
}
