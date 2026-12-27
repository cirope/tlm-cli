package sourcemaps

import (
	"net/http"
	"net/url"
	"strconv"
)

// unfollowing is client with redirects left alone. Go would carry a
// request, its key included, to the same host on another port or scheme,
// or to a subdomain, and nothing Tlm answers gives a reason to go
// elsewhere: a redirect is reported instead.
func unfollowing(client *http.Client) *http.Client {
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// redirectTarget is where a redirect answer wanted to send a request to
// base, without its query and fragment; "" when it doesn't say.
func redirectTarget(resp *http.Response, base *url.URL) string {
	location := resp.Header.Get("Location")
	if location == "" {
		return ""
	}
	target, err := base.Parse(location)
	if err != nil || target.Host == "" {
		return ""
	}
	return target.Scheme + "://" + target.Host + target.EscapedPath()
}

// redirectClause names a redirect answer: "(HTTP 307) to <where>", or
// "(HTTP 302) without saying where".
func redirectClause(resp *http.Response, base *url.URL) string {
	text := "(HTTP " + strconv.Itoa(resp.StatusCode) + ")"
	if target := redirectTarget(resp, base); target != "" {
		return text + " to " + neutralize(target)
	}
	return text + " without saying where"
}
