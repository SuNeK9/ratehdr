package ratehdr

import (
	"net/http"
	"reflect"
	"strconv"
	"testing"
	"time"
)

func unixS(d time.Duration) string  { return strconv.FormatInt(after(d).Unix(), 10) }
func unixMs(d time.Duration) string { return strconv.FormatInt(after(d).UnixMilli(), 10) }

func checkLimits(t *testing.T, h http.Header, source Scheme, want []Limit) Info {
	t.Helper()
	got := Parse(h, now)
	if got.Source != source {
		t.Errorf("Source = %v, want %v", got.Source, source)
	}
	if len(got.Limits) != len(want) {
		t.Fatalf("got %d limits, want %d:\n%+v", len(got.Limits), len(want), got.Limits)
	}
	for i := range want {
		g, w := got.Limits[i], want[i]
		if !g.Reset.Equal(w.Reset) {
			t.Errorf("limit %d Reset = %v, want %v", i, g.Reset, w.Reset)
		}
		g.Reset, w.Reset = time.Time{}, time.Time{}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("limit %d =\n %+v\nwant\n %+v", i, g, w)
		}
	}
	return got
}

func TestLinear(t *testing.T) {
	// Header names from https://linear.app/developers/rate-limiting; resets
	// are Unix milliseconds.
	h := hdr(
		"X-RateLimit-Requests-Limit", "2500",
		"X-RateLimit-Requests-Remaining", "2499",
		"X-RateLimit-Requests-Reset", unixMs(time.Hour),
		"X-Complexity", "66",
		"X-RateLimit-Complexity-Limit", "3000000",
		"X-RateLimit-Complexity-Remaining", "2999934",
		"X-RateLimit-Complexity-Reset", unixMs(time.Hour),
	)
	checkLimits(t, h, XRateLimitNamed, []Limit{
		lim("complexity", Kind("complexity"), XRateLimitNamed, 3000000, 2999934, after(time.Hour), 0),
		lim("requests", Requests, XRateLimitNamed, 2500, 2499, after(time.Hour), 0),
	})
}

func TestLinearEndpointLimit(t *testing.T) {
	h := hdr(
		"Retry-After", "30",
		"X-RateLimit-Requests-Limit", "2500",
		"X-RateLimit-Requests-Remaining", "2400",
		"X-RateLimit-Requests-Reset", unixMs(time.Hour),
		"X-RateLimit-Endpoint-Requests-Limit", "10",
		"X-RateLimit-Endpoint-Requests-Remaining", "0",
		"X-RateLimit-Endpoint-Requests-Reset", unixMs(30*time.Second),
		"X-RateLimit-Endpoint-Name", "issueCreate",
	)
	info := checkLimits(t, h, RetryAfter|XRateLimitNamed, []Limit{
		lim("endpoint-requests", Requests, XRateLimitNamed, 10, 0, after(30*time.Second), 0),
		lim("requests", Requests, XRateLimitNamed, 2500, 2400, after(time.Hour), 0),
	})
	if d, ok := info.WaitFor(); !ok || d != 30*time.Second {
		t.Errorf("WaitFor = %v, %v", d, ok)
	}
}

func TestNamedLeavesOtherFormsAlone(t *testing.T) {
	// OpenAI, Mistral, Cerebras, GitHub, Discord and Fireworks keys all start
	// with x-ratelimit- and none of them may show up as a name-first bucket.
	base := []string{
		"x-ratelimit-limit-requests", "60",
		"x-ratelimit-remaining-requests", "59",
		"x-ratelimit-reset-requests", "1s",
		"x-ratelimit-reset-requests-day", "1h",
		"x-ratelimit-limit-ocr-pages-minute", "100",
		"x-ratelimit-remaining-ocr-pages-minute", "90",
		"x-ratelimit-limit", "5000",
		"x-ratelimit-remaining", "4999",
		"x-ratelimit-used", "1",
		"x-ratelimit-reset-after", "12",
		"x-ratelimit-resource", "core",
	}
	extra := []string{
		"x-ratelimit-bucket", "abc",
		"x-ratelimit-global", "true",
		"x-ratelimit-scope", "user",
		"x-ratelimit-over-limit", "1",
		"x-ratelimit-", "1",
		"x-ratelimit--limit", "1",
	}
	want := Parse(hdr(base...), now)
	got := Parse(hdr(append(append([]string{}, base...), extra...)...), now)
	if got.Source.Has(XRateLimitNamed) || got.Source != OpenAI|XRateLimit {
		t.Fatalf("Source = %v, limits %+v", got.Source, got.Limits)
	}
	if !reflect.DeepEqual(got.Limits, want.Limits) {
		t.Errorf("limits changed:\n %+v\nwant\n %+v", got.Limits, want.Limits)
	}
	var names []string
	for _, l := range got.Limits {
		names = append(names, l.Scheme.String()+":"+l.Name)
	}
	wantNames := []string{"openai:ocr-pages-minute", "openai:requests", "openai:requests-day", "x-ratelimit:core"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Errorf("names = %v, want %v", names, wantNames)
	}
	for _, v := range []string{"yes", "1"} {
		if l := Parse(hdr("X-Ratelimit-Over-Limit", v), now).Limits; len(l) != 0 {
			t.Errorf("over-limit %q: %+v", v, l)
		}
	}
}

func TestX(t *testing.T) {
	// X API: per-endpoint window plus the 24-hour app and user limits on posting
	// endpoints. Resets are Unix seconds.
	h := hdr(
		"x-rate-limit-limit", "100",
		"x-rate-limit-remaining", "99",
		"x-rate-limit-reset", unixS(15*time.Minute),
		"x-app-limit-24hour-limit", "10000",
		"x-app-limit-24hour-remaining", "9998",
		"x-app-limit-24hour-reset", unixS(20*time.Hour),
		"x-user-limit-24hour-limit", "100",
		"x-user-limit-24hour-remaining", "0",
		"x-user-limit-24hour-reset", unixS(5*time.Hour),
	)
	info := checkLimits(t, h, XRateLimitDashed, []Limit{
		lim("app-24hour", Requests, XRateLimitDashed, 10000, 9998, after(20*time.Hour), 24*time.Hour),
		lim("default", Requests, XRateLimitDashed, 100, 99, after(15*time.Minute), 0),
		lim("user-24hour", Requests, XRateLimitDashed, 100, 0, after(5*time.Hour), 24*time.Hour),
	})
	// The endpoint window has room, but the daily user cap is spent.
	if d, ok := info.WaitFor(); !ok || d != 5*time.Hour {
		t.Errorf("WaitFor = %v, %v", d, ok)
	}
}

func TestXOnlyResetOrGarbage(t *testing.T) {
	checkLimits(t, hdr("X-Rate-Limit-Reset", unixS(time.Minute)), XRateLimitDashed, []Limit{
		lim("default", Requests, XRateLimitDashed, -1, -1, after(time.Minute), 0),
	})
	checkLimits(t, hdr("X-Rate-Limit-Limit", "lots", "x-app-limit-24hour-reset", "soon"), 0, nil)
}

func TestHubSpot(t *testing.T) {
	// Header names from
	// https://developers.hubspot.com/docs/developer-tooling/platform/usage-guidelines
	// The -Secondly pair is deprecated and skipped.
	h := hdr(
		"X-HubSpot-RateLimit-Daily", "1000000",
		"X-HubSpot-RateLimit-Daily-Remaining", "999999",
		"X-HubSpot-RateLimit-Interval-Milliseconds", "10000",
		"X-HubSpot-RateLimit-Max", "190",
		"X-HubSpot-RateLimit-Remaining", "189",
		"X-HubSpot-RateLimit-Secondly", "19",
		"X-HubSpot-RateLimit-Secondly-Remaining", "18",
	)
	info := checkLimits(t, h, HubSpot, []Limit{
		lim("daily", Requests, HubSpot, 1000000, 999999, time.Time{}, 24*time.Hour),
		lim("interval", Requests, HubSpot, 190, 189, time.Time{}, 10*time.Second),
	})
	if _, ok := info.WaitFor(); ok {
		t.Error("WaitFor should have no answer without reset times")
	}
}

func TestHubSpotOAuthAndBadInterval(t *testing.T) {
	// OAuth responses carry no daily pair.
	checkLimits(t, hdr(
		"X-HubSpot-RateLimit-Max", "110",
		"X-HubSpot-RateLimit-Remaining", "0",
		"X-HubSpot-RateLimit-Interval-Milliseconds", "-5",
	), HubSpot, []Limit{
		lim("interval", Requests, HubSpot, 110, 0, time.Time{}, 0),
	})
	checkLimits(t, hdr("X-HubSpot-RateLimit-Max", "x", "X-HubSpot-RateLimit-Daily", ""), 0, nil)
}

func TestShopify(t *testing.T) {
	// https://shopify.dev/docs/api/admin-rest/usage/rate-limits
	want := lim("default", Requests, Shopify, 40, 8, time.Time{}, 0)
	want.Used = 32
	checkLimits(t, hdr("X-Shopify-Shop-Api-Call-Limit", "32/40"), Shopify, []Limit{want})

	full := lim("default", Requests, Shopify, 40, 0, time.Time{}, 0)
	full.Used = 40
	info := checkLimits(t, hdr("X-Shopify-Shop-Api-Call-Limit", " 40 / 40 ", "Retry-After", "2.0"), RetryAfter|Shopify, []Limit{full})
	if d, ok := info.WaitFor(); !ok || d != 2*time.Second {
		t.Errorf("WaitFor = %v, %v", d, ok)
	}

	over := lim("default", Requests, Shopify, 40, 0, time.Time{}, 0)
	over.Used = 41
	checkLimits(t, hdr("X-Shopify-Shop-Api-Call-Limit", "41/40"), Shopify, []Limit{over})

	for _, v := range []string{"40", "a/40", "32/", "/40", "-1/40", "32/40/2", "40/0"} {
		if got := Parse(hdr("X-Shopify-Shop-Api-Call-Limit", v), now); len(got.Limits) != 0 {
			t.Errorf("%q: got %+v", v, got.Limits)
		}
	}
}

func TestNewSchemeStrings(t *testing.T) {
	s := XRateLimit | XRateLimitNamed | XRateLimitDashed | HubSpot | Shopify
	if got := s.String(); got != "x-ratelimit|x-ratelimit-named|x-rate-limit|hubspot|shopify" {
		t.Errorf("got %q", got)
	}
}

func TestMixedSortOrder(t *testing.T) {
	// One response with several families: limits come out by scheme, then name.
	h := hdr(
		"X-Shopify-Shop-Api-Call-Limit", "1/40",
		"x-rate-limit-remaining", "5",
		"X-RateLimit-Requests-Remaining", "7",
		"x-ratelimit-remaining", "9",
		"X-HubSpot-RateLimit-Remaining", "3",
	)
	got := Parse(h, now)
	var order []Scheme
	for _, l := range got.Limits {
		order = append(order, l.Scheme)
	}
	want := []Scheme{XRateLimit, XRateLimitNamed, XRateLimitDashed, HubSpot, Shopify}
	if !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}
