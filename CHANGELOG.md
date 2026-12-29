# Changelog

## v0.2.0

New header families. Additions only: limits that parsed before still parse the same way.

- Linear: `x-ratelimit-{name}-{limit,remaining,reset}` with the bucket name first (`requests`,
  `complexity`, `endpoint-requests`), resets in Unix milliseconds. New scheme `XRateLimitNamed`.
  Other APIs that put the bucket name first are read the same way.
- X API: `x-rate-limit-{limit,remaining,reset}` plus the 24-hour `x-app-limit-24hour-*` and
  `x-user-limit-24hour-*` caps on posting endpoints. New scheme `XRateLimitDashed`.
- HubSpot: `X-HubSpot-RateLimit-Max`, `-Remaining` and `-Interval-Milliseconds` as the `interval`
  limit, `-Daily` and `-Daily-Remaining` as `daily`. New scheme `HubSpot`.
- Shopify REST: `X-Shopify-Shop-Api-Call-Limit` (`32/40`) with `Used`, `Max` and `Remaining`. New
  scheme `Shopify`.
- Before this release all four were dropped, so `WaitFor` on a successful response could miss an
  empty X daily cap or Linear endpoint limit.

## v0.1.1

- RFC 850 dates (`Sunday, 06-Nov-94 08:49:37 GMT`) in `Retry-After` and reset headers now read the
  two-digit year the way RFC 9110 asks: the nearest matching year no more than 50 years after the
  `now` passed to `Parse`. Before, `http.ParseTime`'s fixed 1969 pivot was used, so in 2026 a year
  like `70` was read as 1970 instead of 2070. The other two date forms are unchanged.

## v0.1.0

First release.

- `Parse` reads `Retry-After`, `retry-after-ms`, IETF `RateLimit`/`RateLimit-Policy` (draft 12,
  plus the `r`/`t` form from drafts 08 to 11), the draft 06 `RateLimit-*` trio, OpenAI-style
  `x-ratelimit-*-{name}`, Anthropic `anthropic-ratelimit-*`, and GitHub/OpenRouter `x-ratelimit-*`.
- `Info.WaitFor` and `Info.WaitForRetry` say how long to wait before retrying.
- `Transport` retries 429 and 503 with header-based waits or capped, jittered backoff.
