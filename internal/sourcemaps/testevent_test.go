package sourcemaps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// Exit codes are the command's: SendTestEvent returns a *UsageError (exit
// 2), a *RejectedError or another error (exit 1), or a result (exit 0).

type gotEvent struct {
	URL      string
	RawQuery string
	Header   http.Header
	Body     map[string]any
}

type eventServer struct {
	*httptest.Server
	mu  sync.Mutex
	got []gotEvent
}

func (s *eventServer) events() []gotEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]gotEvent(nil), s.got...)
}

func (s *eventServer) dsn(key string) string {
	return strings.Replace(s.URL, "http://", "http://"+key+"@", 1)
}

func startEventServer(t *testing.T, status int) *eventServer {
	t.Helper()
	s := &eventServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(data, &body); err != nil {
			t.Errorf("body isn't JSON: %v", err)
		}
		s.mu.Lock()
		s.got = append(s.got, gotEvent{URL: r.URL.Path, RawQuery: r.URL.RawQuery, Header: r.Header.Clone(), Body: body})
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusAccepted {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": body["uuid"]})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid key"})
	}))
	t.Cleanup(s.Close)
	return s
}

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestSendTestEventSendsABearerEventAndPrintsTheID(t *testing.T) {
	srv := startEventServer(t, http.StatusAccepted)
	res, err := SendTestEvent(context.Background(), TestEventOptions{
		DSN: srv.dsn("tlm_k"), HTTPClient: srv.Client(), Hostname: "box", Version: "1.2.3", UserAgent: "tlm/1.2.3",
	})
	if err != nil {
		t.Fatal(err)
	}
	events := srv.events()
	if len(events) != 1 {
		t.Fatalf("%d events", len(events))
	}
	ev := events[0]
	if ev.URL != "/api/events" || ev.Header.Get("Authorization") != "Bearer tlm_k" || ev.Header.Get("Origin") != "" ||
		ev.Header.Get("Content-Type") != "application/json" || ev.Header.Get("User-Agent") != "tlm/1.2.3" {
		t.Errorf("request = %+v", ev)
	}
	b := ev.Body
	exception, _ := b["exception"].(map[string]any)
	tags, _ := b["tags"].(map[string]any)
	sdk, _ := b["sdk"].(map[string]any)
	fp, _ := b["fingerprint"].([]any)
	if b["v"] != 1.0 || b["platform"] != "other" || b["level"] != "error" || b["server"] != "box" ||
		exception["type"] != "TlmTest" ||
		exception["message"] != "Test event from tlm test. If you can see it in Tlm, your setup works." ||
		tags["tlm.test"] != "true" || len(fp) != 1 || fp[0] != "tlm.test" ||
		sdk["name"] != "tlm-cli" || sdk["version"] != "1.2.3" {
		t.Errorf("body = %+v", b)
	}
	if _, ok := b["environment"]; ok {
		t.Errorf("environment sent without one: %+v", b)
	}
	if _, ok := b["release"]; ok {
		t.Errorf("release sent without one: %+v", b)
	}
	ts, _ := b["timestamp"].(string)
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", ts); err != nil {
		t.Errorf("timestamp = %q: %v", ts, err)
	}
	if !uuidV4.MatchString(res.UUID) || b["uuid"] != res.UUID {
		t.Errorf("uuid = %q, sent %v", res.UUID, b["uuid"])
	}
	if res.Status != 202 {
		t.Errorf("status = %d", res.Status)
	}
	want := `Test event sent (202). Look for "TlmTest" in your project: ` + res.UUID
	if res.String() != want {
		t.Errorf("message = %q, want %q", res.String(), want)
	}
}

func TestSendTestEventCarriesEnvironmentAndRelease(t *testing.T) {
	srv := startEventServer(t, http.StatusAccepted)
	if _, err := SendTestEvent(context.Background(), TestEventOptions{
		DSN: srv.dsn("tlm_k"), HTTPClient: srv.Client(), Environment: "staging", Release: "v7",
	}); err != nil {
		t.Fatal(err)
	}
	if b := srv.events()[0].Body; b["environment"] != "staging" || b["release"] != "v7" {
		t.Errorf("body = %+v", b)
	}
}

func TestSendTestEventKeepsTheDSNPath(t *testing.T) {
	srv := startEventServer(t, http.StatusAccepted)
	if _, err := SendTestEvent(context.Background(), TestEventOptions{
		DSN: srv.dsn("tlm_k") + "/tlm//?x=1#y", HTTPClient: srv.Client(),
	}); err != nil {
		t.Fatal(err)
	}
	if got := srv.events()[0].URL; got != "/tlm/api/events" {
		t.Errorf("url = %q", got)
	}
}

func TestSendTestEventRejected(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{401, "Tlm rejected the key (HTTP 401). Check the DSN on your project's setup page."},
		{429, "Tlm asked to slow down (HTTP 429). Try again in a minute."},
		{500, "Tlm had an error (HTTP 500). Try again in a minute."},
		{503, "Tlm had an error (HTTP 503). Try again in a minute."},
		{400, "Tlm rejected the event (HTTP 400)."},
		{301, "Tlm redirected the test event (HTTP 301) without saying where; tlm didn't follow it, so the key isn't sent elsewhere. Check the DSN."},
	} {
		srv := startEventServer(t, tc.status)
		dsn := srv.dsn("tlm_supersecret")
		client := srv.Client()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		_, err := SendTestEvent(context.Background(), TestEventOptions{DSN: dsn, HTTPClient: client})
		var rejected *RejectedError
		if !errors.As(err, &rejected) || rejected.Status != tc.status || err.Error() != tc.want {
			t.Errorf("%d: err = %v, want %q", tc.status, err, tc.want)
		}
		if errors.Is(err, ErrUsage) {
			t.Errorf("%d: a rejection is not a usage error", tc.status)
		}
		if strings.Contains(err.Error(), "supersecret") {
			t.Errorf("key shown: %q", err)
		}
	}
}

func TestSendTestEventUnreachable(t *testing.T) {
	srv := startEventServer(t, http.StatusAccepted)
	dsn := srv.dsn("tlm_supersecret")
	host := strings.TrimPrefix(srv.URL, "http://")
	srv.Close()
	_, err := SendTestEvent(context.Background(), TestEventOptions{DSN: dsn})
	if err == nil || errors.Is(err, ErrUsage) {
		t.Fatalf("err = %v, want a failure", err)
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "couldn't reach Tlm at "+host+" (") ||
		!strings.HasSuffix(msg, "). Check the DSN's host and your network.") {
		t.Errorf("err = %q", msg)
	}
	if strings.Contains(msg, "supersecret") {
		t.Errorf("key shown: %q", msg)
	}
}

func TestSendTestEventTimesOut(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(block)
	_, err := SendTestEvent(context.Background(), TestEventOptions{
		DSN: strings.Replace(srv.URL, "http://", "http://tlm_k@", 1), HTTPClient: srv.Client(), Timeout: 50 * time.Millisecond,
	})
	if err == nil || !strings.HasPrefix(err.Error(), "couldn't reach Tlm at") || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}

func TestSendTestEventUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		name, dsn, want string
	}{
		{"without a DSN", "", "missing --dsn (or TLM_DSN). Copy the DSN from your project's setup page."},
		{"a malformed % in the DSN", "http://tlm_%zz@127.0.0.1:9", "invalid DSN: expected something like https://tlm_…@tlm.hullop.com (copy it from your project's setup page)."},
		{"no key", "http://127.0.0.1:9", "invalid DSN"},
		{"not a URL", "nope", "invalid DSN"},
		{"another scheme", "ftp://tlm_k@127.0.0.1:9", "invalid DSN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := SendTestEvent(context.Background(), TestEventOptions{DSN: tc.dsn})
			if !errors.Is(err, ErrUsage) || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("err = %v, want a usage error %q", err, tc.want)
			}
		})
	}
}

// The project's server key goes in place of the DSN's key, in the header
// only: never in the URL, which a page or a log could show.
func TestSendTestEventSendsTheServerKeyInPlaceOfTheDSNKey(t *testing.T) {
	srv := startEventServer(t, http.StatusAccepted)
	res, err := SendTestEvent(context.Background(), TestEventOptions{
		DSN: srv.dsn("tlm_public"), ServerKey: "tlms_test_server_key", HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	events := srv.events()
	if len(events) != 1 {
		t.Fatalf("%d events, want 1", len(events))
	}
	ev := events[0]
	if ev.Header.Get("Authorization") != "Bearer tlms_test_server_key" {
		t.Errorf("Authorization = %q, want the server key", ev.Header.Get("Authorization"))
	}
	if ev.URL != "/api/events" || ev.RawQuery != "" {
		t.Errorf("url = %q?%s, want /api/events with no query", ev.URL, ev.RawQuery)
	}
	if ev.Header.Get("Origin") != "" {
		t.Errorf("Origin = %q, want none", ev.Header.Get("Origin"))
	}
	if !res.ServerKey {
		t.Errorf("result = %+v, want ServerKey", res)
	}
	want := `Test event sent (202) with the server key. Look for "TlmTest" in your project: ` + res.UUID
	if res.String() != want {
		t.Errorf("message = %q, want %q", res.String(), want)
	}
}

// A test says when the server key is refused: it doesn't try again with
// the DSN's key, as a server would.
func TestSendTestEventReportsARefusedServerKeyWithoutFallingBack(t *testing.T) {
	srv := startEventServer(t, http.StatusUnauthorized)
	_, err := SendTestEvent(context.Background(), TestEventOptions{
		DSN: srv.dsn("tlm_public"), ServerKey: "tlms_test_server_key", HTTPClient: srv.Client(),
	})
	var rejected *RejectedError
	want := "Tlm refused the server key (HTTP 401). Check TLM_SERVER_KEY against your project's settings: it may have been removed or replaced."
	if !errors.As(err, &rejected) || rejected.Status != 401 || !rejected.ServerKey || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if events := srv.events(); len(events) != 1 || events[0].Header.Get("Authorization") != "Bearer tlms_test_server_key" {
		t.Errorf("events = %+v, want one, with the server key", events)
	}
	if errors.Is(err, ErrUsage) {
		t.Error("a refusal is not a usage error")
	}
}

// Any other refusal reads as it does without a server key, and is not
// retried either.
func TestSendTestEventOtherRefusalsWithAServerKey(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{403, "Tlm rejected the event (HTTP 403)."},
		{429, "Tlm asked to slow down (HTTP 429). Try again in a minute."},
		{500, "Tlm had an error (HTTP 500). Try again in a minute."},
	} {
		srv := startEventServer(t, tc.status)
		_, err := SendTestEvent(context.Background(), TestEventOptions{
			DSN: srv.dsn("tlm_public"), ServerKey: "tlms_test_server_key", HTTPClient: srv.Client(),
		})
		if err == nil || err.Error() != tc.want {
			t.Errorf("%d: err = %v, want %q", tc.status, err, tc.want)
		}
		if len(srv.events()) != 1 {
			t.Errorf("%d: %d requests, want 1", tc.status, len(srv.events()))
		}
	}
}

// The SDKs take a server key for what it is only in this shape, and
// otherwise ignore it: so a key of another shape is refused here, with
// nothing sent, and without showing it.
func TestSendTestEventServerKeyShape(t *testing.T) {
	for _, key := range []string{"tlms_ABC-xyz_019", "tlms_a"} {
		srv := startEventServer(t, http.StatusAccepted)
		if _, err := SendTestEvent(context.Background(), TestEventOptions{
			DSN: srv.dsn("tlm_public"), ServerKey: Token(key), HTTPClient: srv.Client(),
		}); err != nil || srv.events()[0].Header.Get("Authorization") != "Bearer "+key {
			t.Errorf("%q: err = %v, sent %+v", key, err, srv.events())
		}
	}
	want := "TLM_SERVER_KEY isn't a server key (expected tlms_…): check it against your project's settings. Your servers ignore it and send with the DSN's key."
	for _, key := range []string{"tlms_", "tlms_a.b", "tlms_a b", "Bearer tlms_a", "tlm_public", "https://tlm_public@tlm.test"} {
		srv := startEventServer(t, http.StatusAccepted)
		_, err := SendTestEvent(context.Background(), TestEventOptions{
			DSN: srv.dsn("tlm_public"), ServerKey: Token(key), HTTPClient: srv.Client(),
		})
		if !errors.Is(err, ErrUsage) || err.Error() != want {
			t.Errorf("%q: err = %v, want a usage error %q", key, err, want)
		}
		if key != "tlms_" && strings.Contains(err.Error(), key) {
			t.Errorf("%q: the key is shown: %q", key, err)
		}
		if len(srv.events()) != 0 {
			t.Errorf("%q: %d requests, want none", key, len(srv.events()))
		}
	}
}

// A server key belongs in TLM_SERVER_KEY, never in a DSN.
func TestSendTestEventRefusesAServerKeyInTheDSN(t *testing.T) {
	srv := startEventServer(t, http.StatusAccepted)
	_, err := SendTestEvent(context.Background(), TestEventOptions{DSN: srv.dsn("tlms_test_server_key"), HTTPClient: srv.Client()})
	want := "invalid DSN: its key is a server key (tlms_…). A DSN holds the public key; set the server key as TLM_SERVER_KEY instead."
	if !errors.Is(err, ErrUsage) || err.Error() != want {
		t.Errorf("err = %v, want a usage error %q", err, want)
	}
	if len(srv.events()) != 0 {
		t.Errorf("%d requests, want none", len(srv.events()))
	}
}

// A transport may echo the headers in its error: the server key, like the
// DSN's key, never survives into the message.
func TestSendTestEventNeverShowsTheServerKeyInAnError(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("proxy refused %s for %s", r.Header.Get("Authorization"), r.URL)
	})}
	_, err := SendTestEvent(context.Background(), TestEventOptions{
		DSN: "https://tlm_public@tlm.test", ServerKey: "tlms_test_server_key", HTTPClient: client,
	})
	if err == nil {
		t.Fatal("want an error")
	}
	if msg := err.Error(); strings.Contains(msg, "tlms_test_server_key") || strings.Contains(msg, "tlm_public") || !strings.Contains(msg, redacted) {
		t.Errorf("err = %q", msg)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Tlm has no reason to send a test event anywhere else, and Go would
// carry the key along to the same host on another port or scheme, or to a
// subdomain: a redirect is a failure, never followed.
func TestSendTestEventDoesNotFollowARedirect(t *testing.T) {
	elsewhere := startEventServer(t, http.StatusAccepted)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/api/events?x=1#y", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	_, err := SendTestEvent(context.Background(), TestEventOptions{
		DSN: dsnOf(srv.URL), ServerKey: "tlms_test_server_key", HTTPClient: srv.Client(),
	})
	var rejected *RejectedError
	want := "Tlm redirected the test event (HTTP 307) to " + elsewhere.URL + "/api/events; tlm didn't follow it, so the key isn't sent elsewhere. Check the DSN."
	if !errors.As(err, &rejected) || rejected.Status != 307 || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	if events := elsewhere.events(); len(events) != 0 {
		t.Errorf("%d requests followed the redirect: the key reached another server (%+v)", len(events), events)
	}
}

func TestSendTestEventReportsARedirectWithoutSayingWhere(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	_, err := SendTestEvent(context.Background(), TestEventOptions{
		DSN: dsnOf(srv.URL), HTTPClient: srv.Client(),
	})
	want := "Tlm redirected the test event (HTTP 302) without saying where; tlm didn't follow it, so the key isn't sent elsewhere. Check the DSN."
	if err == nil || err.Error() != want || errors.Is(err, ErrUsage) {
		t.Errorf("err = %v, want %q", err, want)
	}
}

// dsnOf is a DSN with the public key tlm_public on the Tlm at url.
func dsnOf(url string) string {
	return strings.Replace(url, "http://", "http://tlm_public@", 1)
}
