// Package retryhttp provides an *http.Client that retries failed requests,
// with the default policy and backoff of hashicorp/go-retryablehttp, which it
// replaces.
//
// A request is retried after a network error (except a TLS certificate
// error, an unsupported scheme, an invalid header or too many redirects),
// after 429 Too Many Requests and after a 5xx status other than 501. The
// wait before retry n (counted from 0) is 2^n * MinBackoff, at most MaxBackoff;
// for 429 and 503 a Retry-After header is followed instead. When the
// attempts are used up the client returns an error, not the last response.
package retryhttp

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"time"
)

const (
	// DefaultMinBackoff and DefaultMaxBackoff bound the exponential backoff.
	DefaultMinBackoff = 1 * time.Second
	DefaultMaxBackoff = 30 * time.Second

	// respReadLimit is how much of a response is read to reuse the
	// connection before a retry.
	respReadLimit = 4096
)

var (
	redirectsErrorRe     = regexp.MustCompile(`stopped after \d+ redirects\z`)
	schemeErrorRe        = regexp.MustCompile(`unsupported protocol scheme`)
	invalidHeaderErrorRe = regexp.MustCompile(`invalid header`)
	notTrustedErrorRe    = regexp.MustCompile(`certificate is not trusted`)
)

// NewClient returns a client that makes at most retryMax retries, each
// attempt with the given timeout.
func NewClient(retryMax int, timeout time.Duration) *http.Client {
	return &http.Client{Transport: &Transport{
		Client:     &http.Client{Timeout: timeout, Transport: pooledTransport()},
		RetryMax:   retryMax,
		MinBackoff: DefaultMinBackoff,
		MaxBackoff: DefaultMaxBackoff,
	}}
}

// pooledTransport is http.DefaultTransport with connections kept per host
// as go-cleanhttp does.
func pooledTransport() *http.Transport {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Transport{}
	}

	transport = transport.Clone()
	transport.MaxIdleConnsPerHost = runtime.GOMAXPROCS(0) + 1

	return transport
}

// Transport is an http.RoundTripper that sends each attempt through Client.
type Transport struct {
	Client     *http.Client
	RetryMax   int
	MinBackoff time.Duration
	MaxBackoff time.Duration
}

// RoundTrip sends req, retrying as described in the package documentation.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte

	if req.Body != nil && req.Body != http.NoBody {
		var err error

		body, err = io.ReadAll(req.Body)
		_ = req.Body.Close()

		if err != nil {
			return nil, err
		}
	}

	ctx := req.Context()

	var (
		resp        *http.Response
		doErr       error
		checkErr    error
		shouldRetry bool
		attempt     int
	)

	for i := 0; ; i++ {
		attempt++

		attemptReq := req.Clone(ctx)
		if body != nil {
			attemptReq.Body = io.NopCloser(bytes.NewReader(body))
			attemptReq.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		}

		resp, doErr = t.Client.Do(attemptReq) //nolint:gosec // the caller chooses the URL
		shouldRetry, checkErr = retryPolicy(ctx, resp, doErr)

		if !shouldRetry {
			break
		}

		remain := t.RetryMax - i
		if remain <= 0 {
			break
		}

		if doErr == nil {
			drainBody(resp.Body)
		}

		timer := time.NewTimer(backoff(t.MinBackoff, t.MaxBackoff, i, resp))
		select {
		case <-ctx.Done():
			timer.Stop()
			t.Client.CloseIdleConnections()

			return nil, ctx.Err()
		case <-timer.C:
		}
	}

	if doErr == nil && checkErr == nil && !shouldRetry {
		return resp, nil
	}

	defer t.Client.CloseIdleConnections()

	err := doErr
	if checkErr != nil {
		err = checkErr
	}

	if resp != nil {
		drainBody(resp.Body)
	}

	if err == nil {
		return nil, fmt.Errorf("%s %s giving up after %d attempt(s)", req.Method, redactURL(req.URL), attempt)
	}

	return nil, fmt.Errorf("%s %s giving up after %d attempt(s): %w", req.Method, redactURL(req.URL), attempt, err)
}

// retryPolicy reports whether to retry; it returns the context error if the
// request was cancelled.
func retryPolicy(ctx context.Context, resp *http.Response, err error) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}

	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			msg := urlErr.Error()

			if redirectsErrorRe.MatchString(msg) || schemeErrorRe.MatchString(msg) ||
				invalidHeaderErrorRe.MatchString(msg) || notTrustedErrorRe.MatchString(msg) {
				return false, nil
			}

			var certErr *tls.CertificateVerificationError
			if errors.As(urlErr.Err, &certErr) {
				return false, nil
			}
		}

		return true, nil
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return true, nil
	}

	if resp.StatusCode == 0 || (resp.StatusCode >= 500 && resp.StatusCode != http.StatusNotImplemented) {
		return true, nil
	}

	return false, nil
}

// backoff returns the wait before retry attemptNum (counted from 0).
func backoff(minBackoff, maxBackoff time.Duration, attemptNum int, resp *http.Response) time.Duration {
	if resp != nil && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) {
		if sleep, ok := parseRetryAfter(resp.Header.Get("Retry-After")); ok {
			return sleep
		}
	}

	mult := math.Pow(2, float64(attemptNum)) * float64(minBackoff)

	sleep := time.Duration(mult)
	if float64(sleep) != mult || sleep > maxBackoff {
		sleep = maxBackoff
	}

	return sleep
}

// parseRetryAfter parses Retry-After in seconds or as an HTTP date.
func parseRetryAfter(header string) (time.Duration, bool) {
	if header == "" {
		return 0, false
	}

	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil {
		if seconds < 0 {
			return 0, false
		}

		return time.Duration(seconds) * time.Second, true
	}

	retryTime, err := time.Parse(time.RFC1123, header)
	if err != nil {
		return 0, false
	}

	return max(time.Until(retryTime), 0), true
}

func drainBody(body io.ReadCloser) {
	defer body.Close()

	_, _ = io.Copy(io.Discard, io.LimitReader(body, respReadLimit))
}

func redactURL(u *url.URL) string {
	if u == nil {
		return ""
	}

	redacted := *u
	if _, has := redacted.User.Password(); has {
		redacted.User = url.UserPassword(redacted.User.Username(), "xxxxx")
	}

	return redacted.String()
}
