// Package ratehdr parses HTTP rate limit response headers into one shape and
// provides an http.RoundTripper that waits and retries on 429 and 503.
//
// Supported header families:
//
//   - Retry-After (delta-seconds or HTTP-date, RFC 9110 section 10.2.3) and
//     retry-after-ms (OpenAI, Azure OpenAI).
//   - IETF RateLimit and RateLimit-Policy structured fields
//     (draft-ietf-httpapi-ratelimit-headers-12, plus the r/t parameters of
//     drafts 08 to 11, which Cloudflare's API sends).
//   - The older IETF RateLimit-Limit, RateLimit-Remaining, RateLimit-Reset trio.
//   - x-ratelimit-{limit,remaining,reset}-{name}: OpenAI, Azure OpenAI, Groq,
//     Mistral and other OpenAI-compatible APIs.
//   - anthropic-ratelimit-{name}-{limit,remaining,reset} and the
//     anthropic-priority-* and anthropic-fast-* variants.
//   - x-ratelimit-{limit,remaining,used,reset,resource} without a suffix:
//     GitHub, OpenRouter, Discord (with x-ratelimit-reset-after and
//     x-ratelimit-bucket, and x-ratelimit-global and x-ratelimit-scope on a
//     429), Reddit and many others.
//   - x-ratelimit-{name}-{limit,remaining,reset}, with the bucket name first:
//     Linear (requests, complexity and per-endpoint limits).
//   - x-rate-limit-{limit,remaining,reset} with a dash in "rate-limit": the X
//     API, which also sends x-app-limit-24hour-* and x-user-limit-24hour-*,
//     Mapbox (x-rate-limit-interval) and Zendesk (a bare x-rate-limit).
//   - HubSpot's x-hubspot-ratelimit-* headers.
//   - Shopify's x-shopify-shop-api-call-limit ("32/40").
//   - Zendesk's per-endpoint zendesk-ratelimit-* headers.
//
// Header names are matched case-insensitively. Unknown or malformed values are
// skipped; Parse never fails.
package ratehdr

import (
	"sort"
	"strings"
	"time"
)

// Scheme identifies a header family. Info.Source is a bit set of the schemes
// that matched.
type Scheme uint16

const (
	// RetryAfter is Retry-After or retry-after-ms.
	RetryAfter Scheme = 1 << iota
	// IETF is the structured RateLimit / RateLimit-Policy pair.
	IETF
	// IETFLegacy is the RateLimit-Limit / -Remaining / -Reset trio.
	IETFLegacy
	// OpenAI is x-ratelimit-{limit,remaining,reset}-{name}, also used by
	// Azure OpenAI, Groq and Mistral.
	OpenAI
	// Anthropic is anthropic-*-{limit,remaining,reset}.
	Anthropic
	// XRateLimit is x-ratelimit-{limit,remaining,reset} without a suffix,
	// used by GitHub, OpenRouter and others.
	XRateLimit
	// XRateLimitNamed is x-ratelimit-{name}-{limit,remaining,reset}, with the
	// bucket name before the field (Linear).
	XRateLimitNamed
	// XRateLimitDashed is x-rate-limit-{limit,remaining,reset} plus the X
	// API's x-app-limit-24hour-* and x-user-limit-24hour-* families.
	XRateLimitDashed
	// HubSpot is x-hubspot-ratelimit-{max,remaining,interval-milliseconds}
	// and the daily pair.
	HubSpot
	// Shopify is x-shopify-shop-api-call-limit.
	Shopify
	// Zendesk is zendesk-ratelimit-{endpoint} ("total=100; remaining=99;
	// resets=41").
	Zendesk
)

var schemeNames = []struct {
	s    Scheme
	name string
}{
	{RetryAfter, "retry-after"},
	{IETF, "ietf"},
	{IETFLegacy, "ietf-legacy"},
	{OpenAI, "openai"},
	{Anthropic, "anthropic"},
	{XRateLimit, "x-ratelimit"},
	{XRateLimitNamed, "x-ratelimit-named"},
	{XRateLimitDashed, "x-rate-limit"},
	{HubSpot, "hubspot"},
	{Shopify, "shopify"},
	{Zendesk, "zendesk"},
}

// Has reports whether all bits of o are set in s.
func (s Scheme) Has(o Scheme) bool { return o != 0 && s&o == o }

// String returns the scheme names joined with "|", or "none".
func (s Scheme) String() string {
	var parts []string
	for _, n := range schemeNames {
		if s&n.s != 0 {
			parts = append(parts, n.name)
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "|")
}

// Kind is what a limit counts. The constants cover the common values; other
// values are passed through in lower case with "-" replaced by "_" (for
// example IETF quota units such as "content_bytes").
type Kind string

const (
	Requests     Kind = "requests"
	Tokens       Kind = "tokens"
	InputTokens  Kind = "input_tokens"
	OutputTokens Kind = "output_tokens"
	// ConcurrentRequests is the IETF "concurrent-requests" quota unit: a cap
	// on requests in flight, not a count per window.
	ConcurrentRequests Kind = "concurrent_requests"
)

// Limit is one rate limit bucket reported by the server.
//
// Numeric fields are -1 when the server did not send them.
type Limit struct {
	// Name identifies the bucket within its scheme: "requests",
	// "project-tokens", "priority-input-tokens", an IETF policy name, a
	// GitLab throttle, or a GitHub resource such as "core". It is never
	// empty.
	Name string
	// Kind is what the bucket counts.
	Kind Kind
	// Scheme is the header family this limit came from.
	Scheme Scheme

	// Max is the size of the bucket (x-ratelimit-limit, q, and so on).
	Max       int64
	Remaining int64
	// Used is only sent by some APIs (x-ratelimit-used on GitHub,
	// RateLimit-Observed on GitLab, Shopify's call limit).
	Used int64

	// Reset is when the bucket is expected to be full again (or, for IETF
	// RateLimit, the end of the effective window). Zero if unknown.
	Reset time.Time
	// Window is the length of the quota window, if the server says so.
	Window time.Duration
}

// Exhausted reports whether the server says nothing is left in this bucket.
func (l Limit) Exhausted() bool { return l.Remaining == 0 }

// Info is the parsed result.
type Info struct {
	// At is the time passed to Parse. Relative values are resolved against it.
	At time.Time
	// Source is the set of schemes that matched at least one header.
	Source Scheme
	// Limits is sorted by scheme, then name.
	Limits []Limit
	// RetryAfter is the server's requested delay. Only meaningful when
	// HasRetryAfter is true. A Retry-After date in the past gives 0; a value
	// too large for time.Duration is clamped to the maximum Duration.
	RetryAfter    time.Duration
	HasRetryAfter bool
	// Global is true when the server says a 429 came from a limit on all of
	// the caller's requests, not one route: Discord's X-RateLimit-Global:
	// true or X-RateLimit-Scope: global. Pause every queue, not just the one
	// for this route.
	Global bool
	// Scope is Discord's X-RateLimit-Scope in lower case, sent only on a 429:
	// "user" (a per-route limit for this bot or user), "global" (the caller's limit across
	// all routes) or "shared" (a limit on the resource, which doesn't count
	// toward Discord's invalid request limit). Empty when not sent.
	Scope string
}

// Find returns the first limit with the given kind, if any.
func (i Info) Find(k Kind) (Limit, bool) {
	for _, l := range i.Limits {
		if l.Kind == k {
			return l, true
		}
	}
	return Limit{}, false
}

// WaitFor returns how long to wait, measured from Info.At, before a retry is
// expected to succeed. Retry-After wins when present. Otherwise it is the
// latest Reset among exhausted limits (Remaining == 0). The bool is false if
// the headers give no basis for a wait; callers should fall back to their own
// backoff.
//
// Some APIs round remaining counts (Anthropic rounds token counts to the
// nearest thousand), so an exhausted bucket on a successful response is only
// a hint.
func (i Info) WaitFor() (time.Duration, bool) {
	if i.HasRetryAfter {
		return i.RetryAfter, true
	}
	var wait time.Duration
	ok := false
	for _, l := range i.Limits {
		if !l.Exhausted() || l.Reset.IsZero() {
			continue
		}
		d := l.Reset.Sub(i.At)
		if d < 0 {
			d = 0
		}
		if !ok || d > wait {
			wait = d
		}
		ok = true
	}
	return wait, ok
}

// WaitForRetry is WaitFor for a response that was already rejected (429 or
// 503). If WaitFor has no answer, it falls back to the earliest future Reset
// among all limits: a server that refused the request without saying which
// bucket is empty (OpenAI often does this) will usually accept it again once
// the next bucket refills. The bool is false if no limit has a future reset.
func (i Info) WaitForRetry() (time.Duration, bool) {
	d, _, ok := i.waitForRetry()
	return d, ok
}

// waitForRetry also reports whether the wait was stated by the server
// (Retry-After or an exhausted bucket) rather than guessed.
func (i Info) waitForRetry() (d time.Duration, stated, ok bool) {
	if d, ok := i.WaitFor(); ok {
		return d, true, true
	}
	for _, l := range i.Limits {
		if l.Reset.IsZero() || !l.Reset.After(i.At) {
			continue
		}
		if w := l.Reset.Sub(i.At); !ok || w < d {
			d, ok = w, true
		}
	}
	return d, false, ok
}

func sortLimits(ls []Limit) {
	sort.SliceStable(ls, func(a, b int) bool {
		if ls[a].Scheme != ls[b].Scheme {
			return ls[a].Scheme < ls[b].Scheme
		}
		return ls[a].Name < ls[b].Name
	})
}
