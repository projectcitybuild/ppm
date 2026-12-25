package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"golang.org/x/time/rate"
)

const (
	userAgent   = "ppm-plugin-manager/0.1.0"
	maxAttempts = 4
	maxWait     = 2 * time.Minute
)

var errNotFound = errors.New("not found")

// client is an HTTP client for one source. It paces requests so we stay under
// the limit, and backs off when the server tells us to. Requests are made one
// at a time, so it needs no locking.
type client struct {
	http    *http.Client
	limiter *rate.Limiter
	resume  time.Time // no requests before this time
	sleep   func(context.Context, time.Duration) error

	token     string // sent as a bearer token, if set
	limitHint string // advice to add to rate limit errors
}

func newClient(perSecond float64) *client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &client{
		http:    &http.Client{Transport: transport, Timeout: 10 * time.Minute},
		limiter: rate.NewLimiter(rate.Limit(perSecond), 1),
		sleep:   sleep,
	}
}

func (c *client) getJSON(ctx context.Context, url string, out any) error {
	resp, err := c.get(ctx, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("reading response from %s: %w", url, err)
	}
	return nil
}

// Download copies the file at url to w.
func (c *client) Download(ctx context.Context, url string, w io.Writer) error {
	resp, err := c.get(ctx, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(w, resp.Body); err != nil {
		return fmt.Errorf("downloading %s: %w", url, err)
	}
	return nil
}

// get returns a 200 response, retrying rate limits and server errors.
func (c *client) get(ctx context.Context, url string) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		if wait := time.Until(c.resume); wait > 0 {
			// Never retry early: if the wait is too long, give up instead.
			if wait > maxWait {
				err := fmt.Errorf("rate limited, try again in %s: %s", wait.Round(time.Second), url)
				if c.limitHint != "" {
					err = fmt.Errorf("%w (%s)", err, c.limitHint)
				}
				return nil, err
			}
			if wait > 3*time.Second {
				fmt.Fprintf(os.Stderr, "waiting %s before the next request...\n", wait.Round(time.Second))
			}
			if err := c.sleep(ctx, wait); err != nil {
				return nil, err
			}
			c.resume = time.Time{}
		}
		if err := c.limiter.Wait(ctx); err != nil {
			return nil, err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", userAgent)
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, err
		}

		usedUp := resp.Header.Get("X-Ratelimit-Remaining") == "0"
		// GitHub also reports rate limits as 403.
		limited := resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode == http.StatusForbidden && (usedUp || resp.Header.Get("Retry-After") != "")
		if limited || usedUp {
			c.resume = time.Now().Add(retryDelay(resp.Header, attempt))
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		resp.Body.Close()

		if resp.StatusCode == http.StatusNotFound {
			return nil, errNotFound
		}
		if !limited && resp.StatusCode < 500 || attempt == maxAttempts {
			return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
		}
		if !c.resume.After(time.Now()) {
			c.resume = time.Now().Add(retryDelay(resp.Header, attempt))
		}
	}
}

// retryDelay reads how long the server wants us to wait, falling back to
// exponential backoff (2s, 4s, 8s).
func retryDelay(h http.Header, attempt int) time.Duration {
	for _, name := range []string{"Retry-After", "X-Ratelimit-Reset"} {
		value := h.Get(name)
		if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
			// GitHub sends the time of the reset, not the seconds until it.
			if seconds > 1_000_000_000 {
				return max(time.Until(time.Unix(int64(seconds), 0)), time.Second)
			}
			return time.Duration(seconds) * time.Second
		}
		if at, err := http.ParseTime(value); err == nil {
			return max(time.Until(at), time.Second)
		}
	}
	return time.Second << attempt
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
