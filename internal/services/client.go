// Package services loads data from the connected services, and removes titles
// there.
package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/krezh/leavarr/internal/config"
	"github.com/krezh/leavarr/internal/store"
)

const (
	requestTimeout = 2 * time.Minute
	maxRateWait    = time.Minute
	maxRateRetries = 10
	maxPages       = 100_000
	libraryPage    = 500
)

var errUnexpectedPage = errors.New("the service keeps returning pages")

// statusError is an unexpected HTTP status.
type statusError struct{ code int }

func (e statusError) Error() string {
	switch e.code {
	case http.StatusTooManyRequests:
		return "too many requests"
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Sprintf("the API key was rejected (HTTP %d)", e.code)
	}
	if e.redirects() {
		return fmt.Sprintf("redirected (HTTP %d), check the url", e.code)
	}
	return fmt.Sprintf("HTTP %d", e.code)
}

func (e statusError) redirects() bool { return e.code >= 300 && e.code < 400 }

// at says which path failed. Without one, the whole address is a secret.
func at(path string, err error) error {
	if path == "" {
		return err
	}
	return fmt.Errorf("%s: %w", path, err)
}

// client talks to one service. The key only travels in a header, so it can't
// end up in a URL or an error.
type client struct {
	base   string
	header http.Header
	http   *http.Client
	// explain can turn the body of a refusal into an error.
	explain func(body io.Reader) error
	// once is true if a change isn't sent again when the service asks to slow
	// down, since what it is based on could be different by then.
	once bool
	// guard can stop a change right before it is sent.
	guard func(ctx context.Context) error
}

func newClient(connection config.Connection, header, format string) (*client, error) {
	key, err := connection.APIKey.Read()
	if err != nil {
		return nil, err
	}
	return &client{
		base:   strings.TrimRight(connection.URL, "/"),
		header: http.Header{header: {fmt.Sprintf(format, key)}, "Accept": {"application/json"}},
		http:   newHTTP(),
	}, nil
}

func newHTTP() *http.Client {
	return &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// get requests a path and decodes the JSON response into out.
func (c *client) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.request(ctx, call{method: http.MethodGet, path: path, query: query}, func(body io.Reader) error {
		if err := json.NewDecoder(body).Decode(out); err != nil {
			return errors.New("unexpected response, check the url")
		}
		return nil
	})
}

// call is a request to a service.
type call struct {
	method, path string
	query        url.Values
	contentType  string
	body         []byte
}

// send changes something. The body is a form or anything that can be JSON.
func (c *client) send(ctx context.Context, method, path string, body any) error {
	request := call{method: method, path: path}
	if form, ok := body.(url.Values); ok {
		request.contentType, request.body = "application/x-www-form-urlencoded", []byte(form.Encode())
	} else if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		request.contentType, request.body = "application/json", data
	}
	return c.request(ctx, request, ignoreBody)
}

func ignoreBody(io.Reader) error { return nil }

// image fetches an image that has at most this many bytes.
func (c *client) image(ctx context.Context, path string, query url.Values, limit int64) (store.Image, error) {
	c.header.Set("Accept", "image/*")
	defer c.header.Set("Accept", "application/json")
	var image store.Image
	err := c.request(ctx, call{method: http.MethodGet, path: path, query: query}, func(body io.Reader) error {
		data, err := io.ReadAll(io.LimitReader(body, limit+1))
		if err != nil {
			return err
		}
		image = store.Image{Type: http.DetectContentType(data), Data: data}
		if int64(len(data)) > limit || !slices.Contains(posterTypes, image.Type) {
			return errors.New("the poster isn't a usable image")
		}
		return nil
	})
	return image, err
}

// post sends JSON and decodes the response into out.
func (c *client) post(ctx context.Context, path string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.request(ctx, call{method: http.MethodPost, path: path, contentType: "application/json", body: data}, func(body io.Reader) error {
		if err := json.NewDecoder(body).Decode(out); err != nil {
			return errors.New("unexpected response")
		}
		return nil
	})
}

// request sends a request and passes the response to read.
func (c *client) request(ctx context.Context, request call, read func(io.Reader) error) error {
	for attempt := 0; ; attempt++ {
		wait, err := c.try(ctx, request, read)
		if wait == 0 || attempt == maxRateRetries || (c.once && request.method != http.MethodGet) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// try returns how long to wait if the service asks to slow down.
func (c *client) try(ctx context.Context, call call, read func(io.Reader) error) (time.Duration, error) {
	target := c.base + call.path
	path, _, _ := strings.Cut(call.path, "?")
	if len(call.query) > 0 {
		target += "?" + call.query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, call.method, target, bytes.NewReader(call.body))
	if err != nil {
		return 0, err
	}
	request.Header = c.header.Clone()
	if call.contentType != "" {
		request.Header.Set("Content-Type", call.contentType)
	}
	if c.guard != nil && call.method != http.MethodGet {
		if err := c.guard(ctx); err != nil {
			return 0, err
		}
	}
	response, err := c.http.Do(request)
	if err != nil {
		if urlError, ok := errors.AsType[*url.Error](err); ok {
			err = urlError.Err
		}
		return 0, fmt.Errorf("can't connect: %w", err)
	}
	defer func() {
		_, _ = io.CopyN(io.Discard, response.Body, 64<<10)
		_ = response.Body.Close()
	}()
	if c.explain != nil && response.StatusCode >= 400 && response.StatusCode != http.StatusTooManyRequests {
		if err := c.explain(io.LimitReader(response.Body, 64<<10)); err != nil {
			return 0, err
		}
	}
	switch code := response.StatusCode; {
	case code == http.StatusTooManyRequests:
		seconds, _ := strconv.Atoi(response.Header.Get("Retry-After"))
		return min(max(time.Duration(seconds)*time.Second, time.Second), maxRateWait), at(path, statusError{code})
	case code != http.StatusOK && (call.method == http.MethodGet || code < 200 || code >= 300):
		return 0, at(path, statusError{code})
	}
	if err := read(response.Body); err != nil {
		return 0, at(path, err)
	}
	return 0, nil
}

// text is a string that some services send as a number or null.
type text string

func (t *text) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*t = ""
		return nil
	}
	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*t = text(s)
		return nil
	}
	*t = text(data)
	return nil
}

func (t text) int() int {
	n, _ := strconv.Atoi(string(t))
	return n
}

func (t text) float() float64 {
	n, _ := strconv.ParseFloat(string(t), 64)
	return n
}

// date parses the date formats of the services. Unset dates are zero.
func date(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			if t.Year() <= 1 {
				return time.Time{}
			}
			return t
		}
	}
	return time.Time{}
}

func unix(seconds int64) time.Time {
	if seconds <= 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0)
}

// plainID removes the differences in how Jellyfin IDs are written.
func plainID(id string) string {
	return strings.ToLower(strings.ReplaceAll(id, "-", ""))
}
