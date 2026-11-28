package retry

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"time"
)

const (
	DefaultMaxRetries = 4
	DefaultBaseDelay  = 500 * time.Millisecond
	DefaultMaxDelay   = 30 * time.Second
)

// Do retries fn up to maxRetries times with exponential backoff and jitter.
// It retries on any error returned by fn.
func Do(ctx context.Context, maxRetries int, fn func() error) error {
	if maxRetries <= 0 {
		maxRetries = DefaultMaxRetries
	}
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		lastErr = fn()
		if lastErr == nil {
			return nil
		}
		if attempt == maxRetries {
			break
		}
		delay := backoffDelay(attempt)
		select {
		case <-ctx.Done():
			return fmt.Errorf("retry cancelled: %w (last error: %v)", ctx.Err(), lastErr)
		case <-time.After(delay):
		}
	}
	return fmt.Errorf("after %d retries: %w", maxRetries, lastErr)
}

// DoHTTP executes an HTTP request with retries on transient failures (429, 5xx, timeouts).
func DoHTTP(ctx context.Context, client *http.Client, req *http.Request, maxRetries int) (*http.Response, error) {
	if maxRetries <= 0 {
		maxRetries = DefaultMaxRetries
	}
	var lastErr error
	var lastResp *http.Response
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			delay := backoffDelay(attempt - 1)
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("retry cancelled: %w (last error: %v)", ctx.Err(), lastErr)
			case <-time.After(delay):
			}
			// Reset request body if possible.
			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					return nil, fmt.Errorf("reset request body: %w", err)
				}
				req.Body = body
			}
		}

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if !isRetryableStatus(resp.StatusCode) {
			return resp, nil
		}
		lastResp = resp
		lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if lastResp != nil {
		return lastResp, lastErr
	}
	return nil, fmt.Errorf("after %d retries: %w", maxRetries, lastErr)
}

func isRetryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= 500
}

func backoffDelay(attempt int) time.Duration {
	base := float64(DefaultBaseDelay) * math.Pow(2, float64(attempt))
	if base > float64(DefaultMaxDelay) {
		base = float64(DefaultMaxDelay)
	}
	jitter := base * (0.5 + rand.Float64()*0.5)
	return time.Duration(jitter)
}
