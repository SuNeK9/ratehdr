# ratehdr

[![Go Reference](https://pkg.go.dev/badge/github.com/happyx94/ratehdr.svg)](https://pkg.go.dev/github.com/happyx94/ratehdr)
[![CI](https://github.com/happyx94/ratehdr/actions/workflows/ci.yml/badge.svg)](https://github.com/happyx94/ratehdr/actions/workflows/ci.yml)

Parse rate limit headers (Retry-After, IETF RateLimit, OpenAI, Anthropic, GitHub, GitLab, X, Linear,
HubSpot, Shopify) and retry politely in Go.

Every API spells its limits differently: OpenAI sends `6m0s`, Anthropic sends an RFC 3339 time,
GitHub sends Unix seconds, OpenRouter sends Unix milliseconds, Cloudflare sends an IETF structured field.
This package reads all of them into one struct, and ships an `http.RoundTripper` that waits the right
amount of time on 429 and 503. No dependencies outside the standard library.

```
go get github.com/happyx94/ratehdr
```

Requires Go 1.22 or later.

## Parse

```go
resp, err := http.DefaultClient.Do(req)
if err != nil {
	return err
}
defer resp.Body.Close()

info := ratehdr.Parse(resp.Header, time.Now())
for _, l := range info.Limits {
	fmt.Printf("%s %s: %d of %d left, resets %v\n", info.Source, l.Name, l.Remaining, l.Max, l.Reset)
}
if tok, ok := info.Find(ratehdr.Tokens); ok && tok.Remaining >= 0 && tok.Remaining < 1000 {
	// slow down before the server makes you
}
if wait, ok := info.WaitFor(); ok {
	fmt.Println("safe to retry in", wait)
}
```

`Limit` has `Name`, `Kind` (`requests`, `tokens`, `input_tokens`, `output_tokens`,
`concurrent_requests`, or the raw unit), `Max`, `Remaining`, `Used`, `Reset` (absolute time) and
`Window`. Numbers the server did not send are -1.

`WaitFor` uses `Retry-After` when present, otherwise the latest reset among limits with nothing
remaining. It returns false when the headers do not say, so you can fall back to your own backoff.
`WaitForRetry` is for a response that was already a 429 or 503: if `WaitFor` has no answer it uses
the earliest future reset of any limit, since OpenAI often rejects without showing an empty bucket.

## Retry

```go
client := &http.Client{
	Transport: &ratehdr.Transport{
		MaxRetries: 3,                // default 2; negative disables
		MaxWait:    30 * time.Second, // longer server waits are returned to you, not slept
		OnWait: func(req *http.Request, resp *http.Response, retry int, wait time.Duration) {
			log.Printf("%s %d: retry %d in %v", req.URL.Host, resp.StatusCode, retry, wait)
		},
	},
}
```

- Retries 429 and 503 by default. Set `RetryOn` to change that (for example GitHub's 403 with
  `x-ratelimit-remaining: 0`).
- Waits what the headers say (`WaitForRetry`), plus up to 10% jitter (at most 1s). If
  `Retry-After` or an empty bucket asks for more than `MaxWait`, the response is returned. A wait
  guessed from the earliest reset is capped at `MaxWait` instead.
- With no usable header, or a wait of zero, it backs off exponentially from 500ms, capped at 30s and
  at `MaxWait`, with jitter.
- Retries any request whose body can be replayed, POST included: no body, or `GetBody` set.
  `http.NewRequest` sets `GetBody` for `*bytes.Reader`, `*bytes.Buffer` and `*strings.Reader`. If a
  duplicate POST would be a problem, send an idempotency key, narrow `RetryOn`, or set
  `MaxRetries: -1`.
- Stops waiting when the request context is canceled, and does not start a wait that would run past
  the context deadline (you get the 429 back instead).
- Network errors are passed through untouched.

## Supported headers

| Scheme | Headers | Reset format | Docs |
| --- | --- | --- | --- |
| `RetryAfter` | `Retry-After`, `retry-after-ms` | seconds, HTTP-date, ms | [RFC 9110](https://www.rfc-editor.org/rfc/rfc9110#section-10.2.3), [Azure OpenAI](https://learn.microsoft.com/en-us/azure/ai-foundry/openai/how-to/quota) |
| `IETF` | `RateLimit`, `RateLimit-Policy` | seconds | [draft 12](https://www.ietf.org/archive/id/draft-ietf-httpapi-ratelimit-headers-12.html), [Cloudflare](https://developers.cloudflare.com/fundamentals/api/reference/limits/) |
| `IETFLegacy` | `RateLimit-Limit`, `-Remaining`, `-Reset`, plus GitLab's `-Name`, `-Observed`, `-ResetTime` | seconds, Unix s (GitLab) | [draft 06](https://datatracker.ietf.org/doc/html/draft-ietf-httpapi-ratelimit-headers-06), [GitLab](https://docs.gitlab.com/administration/settings/user_and_ip_rate_limits/) |
| `OpenAI` | `x-ratelimit-{limit,remaining,reset}-{name}` | `1s`, `6m0s`, `20ms`, or seconds | [OpenAI](https://developers.openai.com/api/docs/guides/rate-limits), [Azure OpenAI](https://learn.microsoft.com/en-us/azure/ai-foundry/openai/how-to/quota), [Groq](https://console.groq.com/docs/rate-limits), [Mistral](https://docs.mistral.ai/resources/known-limitations) |
| `Anthropic` | `anthropic-ratelimit-{name}-{limit,remaining,reset}`, `anthropic-priority-*`, `anthropic-fast-*` | RFC 3339 | [Anthropic](https://platform.claude.com/docs/en/api/rate-limits) |
| `XRateLimit` | `x-ratelimit-{limit,remaining,used,reset,resource}` | Unix s or ms | [GitHub](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api), [OpenRouter](https://openrouter.ai/docs/api-reference/limits) |
| `XRateLimitNamed` | `x-ratelimit-{name}-{limit,remaining,reset}` | Unix ms (Linear), or by size | [Linear](https://linear.app/developers/rate-limiting) |
| `XRateLimitDashed` | `x-rate-limit-{limit,remaining,reset}`, `x-app-limit-24hour-*`, `x-user-limit-24hour-*` | Unix s | [X](https://docs.x.com/x-api/fundamentals/rate-limits) |
| `HubSpot` | `X-HubSpot-RateLimit-{Max,Remaining,Interval-Milliseconds}`, `-Daily`, `-Daily-Remaining` | none | [HubSpot](https://developers.hubspot.com/docs/developer-tooling/platform/usage-guidelines) |
| `Shopify` | `X-Shopify-Shop-Api-Call-Limit` (`32/40`) | none | [Shopify](https://shopify.dev/docs/api/admin-rest/usage/rate-limits) |

`Info.Source` is a bit set, since one response often carries several schemes (`Retry-After` plus
`x-ratelimit-*`).

### Notes

- **Reset values without a unit.** A bare number is read by size: 1e12 and up is Unix milliseconds,
  1e9 and up is Unix seconds, anything smaller is seconds from now. 1e9 seconds is September 2001 and
  1e9 seconds from now is the year 2058, so real values do not overlap. Values above 1e14 (Unix ms
  for the year 5138) are dropped, since they are likely microseconds or nanoseconds. Duration
  strings, RFC 3339 and HTTP-dates are accepted in any reset header.
- **Two-digit years.** The old RFC 850 date form (`Sunday, 06-Nov-94 08:49:37 GMT`) reads its year
  the way RFC 9110 asks: the nearest matching year no more than 50 years after `now`. So in 2026,
  `70` is 2070, not 1970 as `http.ParseTime` would say.
- **Huge waits.** A `Retry-After` too large for `time.Duration` is clamped to the maximum, so
  `Transport` returns the response instead of retrying.
- **IETF draft versions.** Draft 12 renamed the `RateLimit` parameters `r`/`t` to `a`/`w`. Both are
  read, because Cloudflare still sends `r`/`t`. Per the draft, a field that is not a valid structured
  field is ignored as a whole. The draft 06 integer form of `RateLimit-Policy` is not parsed; its
  window is taken from `RateLimit-Limit` instead.
- **Mistral** OCR puts the window in the header name (`x-ratelimit-limit-ocr-pages-minute`) and
  sends no reset. `Window` is set; `Reset` stays zero.
- **Groq** `-requests` headers count per day and `-tokens` per minute, but the headers do not say so.
- **Anthropic** rounds token `remaining` to the nearest thousand, so 0 does not always mean empty.
  The undocumented `anthropic-ratelimit-unified-*` headers are skipped.
- **Linear** sends `requests`, `complexity` and, when one endpoint has its own limit,
  `endpoint-requests` buckets. `X-RateLimit-Endpoint-Name` and `X-Complexity` are not read. Other
  APIs that put the bucket name first are read the same way.
- **X** gives the per-endpoint window (15 minutes on most endpoints) the name `default` and the posting caps `app-24hour` and
  `user-24hour`. When the daily user cap is spent, `WaitFor` returns the time until it resets, which
  can be hours; `Transport` hands that response back instead of sleeping past `MaxWait`.
- **HubSpot** sends no reset time. The rolling window is `interval` (its `Window` comes from
  `-Interval-Milliseconds`) and the daily cap is `daily`, which resets at midnight in the account's
  time zone. Search endpoints send none of these headers. On a 429 without `Retry-After`, `Transport` falls back to backoff. The deprecated
  `-Secondly` pair is skipped.
- **GitLab** sends the draft 06 trio with a Unix-seconds reset, plus `RateLimit-Name` (used as the
  limit's `Name`, for example `throttle_authenticated_api`) and `RateLimit-Observed` (`Used`). It
  rounds `RateLimit-Limit` to a per-minute figure but counts `Remaining` against the real limit, so on
  a self-managed instance with a one-hour window the headers can say 120 max and 7150 remaining.
  When `Observed` is sent and something remains, `Max` is `Remaining + Used` instead. When
  `Remaining` is 0 the real limit can't be recovered, so `Max` stays the per-minute figure and `Used`
  may be larger than it. Only the most restrictive throttle is reported, and per-action limits such
  as issue creation are not in these headers at all.
- **Shopify** REST reports a leaky bucket as `used/size`. `Used` and `Max` come from it and
  `Remaining` is the difference. There is no reset time; the bucket drains at a rate set by the plan.
- **Clock skew.** Absolute resets (Anthropic, GitHub, GitLab, OpenRouter, Linear, X) are compared with
  your clock. If your clock is off, so is the wait.
- Header names are matched case-insensitively, so a hand-built `http.Header` with lower-case keys
  works too.

## License

Apache 2.0. Copyright 2026 happyx94.
