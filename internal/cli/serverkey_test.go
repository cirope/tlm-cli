package cli

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// Fake server keys, as Tlm's contract fixtures name them.
const (
	testServerKey = "tlms_test_server_key" //nolint:gosec // A fake key.
	testKeyHint   = "test"
)

func keyInfoJSON() string {
	return `"key":{"created_at":"2026-11-13T12:00:00Z","created_by":{"id":"UsrAda7Kq2Xp","last_name":"Lovelace","name":"Ada"},"hint":"` + testKeyHint + `"}`
}

// serverKeyState is GET …/server-key's answer: whether the key is
// required, the key ("" without one) and the environments that used it.
func serverKeyState(required bool, key string, environments ...string) string {
	if key == "" {
		key = `"key":null`
	}
	return `{"required":` + strconv.FormatBool(required) + `,"environments":[` +
		strings.Join(environments, ",") + `],` + key + `}`
}

// serverKeyUse is one environment whose servers use the given key
// lately: server, public or both.
func serverKeyUse(environment, key string) string {
	return `{"environment":"` + environment + `","key":"` + key + `","last_seen_at":"2026-11-13T12:00:00Z"}`
}

func serverKeyStateWithSecret(state string) string {
	return strings.TrimSuffix(state, "}") + `,"secret":"` + testServerKey + `"}`
}

func serverKeyRoute(verb string) string {
	return "/orgs/acme/projects/shop/server-key" + verb
}

// runInProject runs tlm in the acme/shop project, without a terminal.
func runInProject(t *testing.T, url string, args ...string) (int, string, string) {
	t.Helper()
	return runAnswering(t, "", url, args...)
}

// runAnswering runs tlm in the acme/shop project at a terminal, answering
// its question with stdin.
func runAnswering(t *testing.T, stdin, url string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	vars := map[string]string{"TLM_URL": url, "TLM_TOKEN": "tlmp_test_token", "TLM_ORG": "acme", "TLM_PROJECT": "shop"} //nolint:gosec // A fake token.
	code := Run(context.Background(), args, Env{
		Stdout: &stdout, Stderr: &stderr, ConfigDir: t.TempDir(),
		Getenv:          func(k string) string { return vars[k] },
		Stdin:           strings.NewReader(stdin),
		StdinIsTerminal: stdin != "",
	})
	return code, stdout.String(), stderr.String()
}

func lastRequest(srv *tlmServer) string {
	return srv.got[len(srv.got)-1]
}

// The secret goes to stdout alone, for a pipe; what it is and where it
// belongs go to stderr, without it.
func TestServerKeyCreateShowsTheSecretOnce(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"POST " + serverKeyRoute(""): func(string) (int, string) {
			return http.StatusCreated, serverKeyStateWithSecret(serverKeyState(false, keyInfoJSON(), serverKeyUse("prod", "public")))
		},
	})
	code, stdout, stderr := runAnswering(t, "", srv.URL, "server-key", "create")
	if code != ExitOK || stdout != testServerKey+"\n" {
		t.Errorf("exit %d, stdout %q, want the secret alone", code, stdout)
	}
	for _, want := range []string{
		"Server key for shop (tlms_…" + testKeyHint + "):\n",
		"This is the only time it's shown. Set it as TLM_SERVER_KEY next to TLM_DSN, in your servers' environment: never in a web page, the DSN or a URL.\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}
	if strings.Contains(stderr, testServerKey) {
		t.Errorf("the secret is on stderr: %q", stderr)
	}

	code, stdout, _ = runAnswering(t, "", srv.URL, "server-key", "create", "--json")
	if code != ExitOK || !strings.Contains(stdout, `"secret": "`+testServerKey+`"`) || strings.Contains(stdout, "Server key for") {
		t.Errorf("--json: exit %d, stdout %q", code, stdout)
	}
}

// Rotating keeps the current key working, so it asks nothing.
func TestServerKeyRotateKeepsTheCurrentKeyWorking(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"GET " + serverKeyRoute(""): func(string) (int, string) { return http.StatusOK, serverKeyState(false, keyInfoJSON()) },
		"POST " + serverKeyRoute("/rotate"): func(string) (int, string) {
			return http.StatusCreated, serverKeyStateWithSecret(serverKeyState(false, keyInfoJSON()))
		},
	})
	code, stdout, _ := runInProject(t, srv.URL, "server-key", "rotate")
	if code != ExitOK || stdout != testServerKey+"\n" {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
	if got := lastRequest(srv); got != "POST "+serverKeyRoute("/rotate")+" "+`{"stop_now":false}` {
		t.Errorf("request = %q", got)
	}
}

// Stopping the current key at once is for a key that leaked: it asks
// first, and anything but yes changes nothing.
func TestServerKeyRotateAsksBeforeStoppingTheCurrentKey(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"GET " + serverKeyRoute(""): func(string) (int, string) { return http.StatusOK, serverKeyState(false, keyInfoJSON()) },
		"POST " + serverKeyRoute("/rotate"): func(string) (int, string) {
			return http.StatusCreated, serverKeyStateWithSecret(serverKeyState(false, keyInfoJSON()))
		},
	})
	question := "Replace the server key? The current one stops working at once: use this if it leaked. [y/N] "
	code, stdout, stderr := runAnswering(t, "n\n", srv.URL, "server-key", "rotate", "--stop-now")
	if code != ExitError || stdout != "" || !strings.Contains(stderr, question) || !strings.Contains(stderr, "Nothing changed.") {
		t.Errorf("no: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if got := lastRequest(srv); !strings.HasPrefix(got, "GET "+serverKeyRoute("")) {
		t.Errorf("request = %q, want only the state read", got)
	}

	code, stdout, stderr = runAnswering(t, "y\n", srv.URL, "server-key", "rotate", "--stop-now")
	if code != ExitOK || stdout != testServerKey+"\n" {
		t.Errorf("yes: exit %d, stdout %q", code, stdout)
	}
	if got := lastRequest(srv); got != "POST "+serverKeyRoute("/rotate")+" "+`{"stop_now":true}` {
		t.Errorf("request = %q", got)
	}
	if strings.Contains(stderr, testServerKey) || !strings.Contains(stderr, "This is the only time it's shown") {
		t.Errorf("stderr = %q", stderr)
	}
}

// Requiring the key changes what counts as a server: it asks first,
// naming the environments whose servers don't use it yet.
func TestServerKeyRequireAsksNamingTheEnvironmentsNotUsingIt(t *testing.T) {
	waiting := serverKeyState(false, keyInfoJSON(), serverKeyUse("prod", "public"), serverKeyUse("production", "both"))
	allIn := serverKeyState(false, keyInfoJSON(), serverKeyUse("production", "server"))
	for name, tc := range map[string]struct{ state, question string }{
		"some wait":  {waiting, "Require the server key? These environments haven't used it, so their servers will stop counting as servers until they do: prod. [y/N] "},
		"none waits": {allIn, "Require the server key? What arrives with the public key will count as a browser's. [y/N] "},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newTlmServer(t, map[string]func(string) (int, string){
				"GET " + serverKeyRoute(""):   func(string) (int, string) { return http.StatusOK, tc.state },
				"PATCH " + serverKeyRoute(""): func(string) (int, string) { return http.StatusOK, serverKeyState(true, keyInfoJSON()) },
			})
			code, _, stderr := runAnswering(t, "n\n", srv.URL, "server-key", "require")
			if code != ExitError || !strings.Contains(stderr, tc.question) {
				t.Errorf("no: exit %d, stderr %q", code, stderr)
			}
			code, stdout, _ := runAnswering(t, "y\n", srv.URL, "server-key", "require")
			if code != ExitOK || stdout != "Only shop's server key counts as a server now.\n" {
				t.Errorf("yes: exit %d, stdout %q", code, stdout)
			}
			if got := lastRequest(srv); got != "PATCH "+serverKeyRoute("")+" "+`{"required":true}` {
				t.Errorf("request = %q", got)
			}
		})
	}
}

func TestServerKeyOptionalStopsRequiringIt(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"GET " + serverKeyRoute(""):   func(string) (int, string) { return http.StatusOK, serverKeyState(true, keyInfoJSON()) },
		"PATCH " + serverKeyRoute(""): func(string) (int, string) { return http.StatusOK, serverKeyState(false, keyInfoJSON()) },
	})
	code, stdout, _ := runInProject(t, srv.URL, "server-key", "optional")
	if code != ExitOK || stdout != "The DSN's public key counts as a server for shop again.\n" {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
	if got := lastRequest(srv); got != "PATCH "+serverKeyRoute("")+" "+`{"required":false}` {
		t.Errorf("request = %q", got)
	}
}

// Removing the key can't be undone: it asks first, and says what
// changes when the key was required.
func TestServerKeyRemoveAsks(t *testing.T) {
	for name, tc := range map[string]struct {
		required bool
		question string
	}{
		"not required": {false, "Remove the server key? It stops working at once. [y/N] "},
		"required":     {true, "Remove the server key? It stops working at once, and anything sent without a web page's domain will count as a server again. [y/N] "},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newTlmServer(t, map[string]func(string) (int, string){
				"GET " + serverKeyRoute(""):    func(string) (int, string) { return http.StatusOK, serverKeyState(tc.required, keyInfoJSON()) },
				"DELETE " + serverKeyRoute(""): func(string) (int, string) { return http.StatusNoContent, "" },
			})
			code, stdout, stderr := runAnswering(t, "n\n", srv.URL, "server-key", "remove")
			if code != ExitError || stdout != "" || !strings.Contains(stderr, tc.question) {
				t.Errorf("no: exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			code, stdout, _ = runAnswering(t, "y\n", srv.URL, "server-key", "remove")
			if code != ExitOK || stdout != "Removed shop's server key.\n" {
				t.Errorf("yes: exit %d, stdout %q", code, stdout)
			}
			if got := lastRequest(srv); got != "DELETE "+serverKeyRoute("")+" " {
				t.Errorf("request = %q", got)
			}
		})
	}
}

// With the key required, only it counts as a server, and there's no
// environments hint to give.
func TestServerKeyShowWhenRequiredAndNoServerReported(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"GET " + serverKeyRoute(""): func(string) (int, string) { return http.StatusOK, serverKeyState(true, keyInfoJSON()) },
	})
	code, stdout, stderr := runInProject(t, srv.URL, "server-key")
	if code != ExitOK || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{
		"shop's server key: tlms_…" + testKeyHint + ", made by Ada Lovelace ",
		"Only this key counts as a server.\n",
		"Servers in the last day:\n",
		"No server has reported in the last day.\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q, want %q", stdout, want)
		}
	}
}

// Nothing to rotate, require, relax or remove: said so, with how to get
// one, and nothing is asked of Tlm beyond reading the state.
func TestServerKeyActionsWithoutOneSendNothing(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"GET " + serverKeyRoute(""): func(string) (int, string) { return http.StatusOK, serverKeyState(false, "") },
	})
	for _, action := range []string{"rotate --yes", "require --yes", "optional", "remove --yes"} {
		code, stdout, stderr := runInProject(t, srv.URL, append([]string{"server-key"}, strings.Fields(action)...)...)
		if code != ExitError || stdout != "" || stderr != "error: shop has no server key. Create one with: tlm server-key create\n" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", action, code, stdout, stderr)
		}
	}
	for _, got := range srv.got {
		if !strings.HasPrefix(got, "GET ") {
			t.Errorf("request = %q, want only state reads", got)
		}
	}
}

// The help says where the key goes, and where it must never go.
func TestServerKeyHelpSaysWhereTheKeyGoes(t *testing.T) {
	_, stdout, stderr := run(t, "server-key", "--help")
	if stderr != "" {
		t.Fatalf("stderr = %q", stderr)
	}
	stdout = strings.Join(strings.Fields(stdout), " ")
	for _, want := range []string{"TLM_SERVER_KEY next to TLM_DSN", "never in a web page, the DSN or a URL", "Admins"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("--help lacks %q:\n%s", want, stdout)
		}
	}
}

// Tlm answers 404 when the key was removed after it was read: each
// action then says so as it does before asking. Creating, which reads
// nothing first, keeps Tlm's answer.
func TestServerKeySaysSoWhenTheKeyIsGoneMeanwhile(t *testing.T) {
	gone := func(string) (int, string) {
		return http.StatusNotFound, `{"error":{"code":"not_found","message":"That doesn't exist, or this token can't see it."}}`
	}
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"GET " + serverKeyRoute(""):         func(string) (int, string) { return http.StatusOK, serverKeyState(true, keyInfoJSON()) },
		"POST " + serverKeyRoute(""):        gone,
		"POST " + serverKeyRoute("/rotate"): gone,
		"PATCH " + serverKeyRoute(""):       gone,
		"DELETE " + serverKeyRoute(""):      gone,
	})
	want := "error: shop has no server key. Create one with: tlm server-key create\n"
	for _, action := range []string{"rotate", "rotate --stop-now --yes", "optional", "remove --yes"} {
		code, stdout, stderr := runInProject(t, srv.URL, append([]string{"server-key"}, strings.Fields(action)...)...)
		if code != ExitError || stdout != "" || stderr != want {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", action, code, stdout, stderr)
		}
	}
	code, _, stderr := runInProject(t, srv.URL, "server-key", "optional", "--json")
	if want := `{"error":{"code":"not_found","message":"shop has no server key. Create one with: tlm server-key create"}}`; code != ExitError || stderr != want+"\n" {
		t.Errorf("--json: exit %d, stderr %q", code, stderr)
	}
	if code, _, stderr := runInProject(t, srv.URL, "server-key", "create"); code != ExitError || stderr != "error: That doesn't exist, or this token can't see it.\n" {
		t.Errorf("create: exit %d, stderr %q", code, stderr)
	}
}

// Anyone with the public DSN can report an environment, so its name is
// Tlm's text like any other: it can't carry terminal escapes, not in the
// table and not in a question.
func TestServerKeyEnvironmentNamesAreMadeSafe(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"GET " + serverKeyRoute(""): func(string) (int, string) {
			return http.StatusOK, serverKeyState(false, keyInfoJSON(), serverKeyUse(`prod\u001b[31m\u001b[0m\nnext`, "public"))
		},
	})
	safe := "prod�[31m�[0m⏎next"
	if _, _, stderr := runAnswering(t, "n\n", srv.URL, "server-key", "require"); strings.Contains(stderr, "\x1b") || !strings.Contains(stderr, safe) {
		t.Errorf("the question lets escapes through, or lacks the name:\n%s", stderr)
	}
	code, stdout, _ := runInProject(t, srv.URL, "server-key")
	if code != ExitOK || strings.Contains(stdout, "\x1b") || !strings.Contains(stdout, safe) {
		t.Errorf("the table lets escapes through, or lacks the name: exit %d, stdout %q", code, stdout)
	}
}

func TestTestHelpMentionsTheServerKey(t *testing.T) {
	_, stdout, stderr := run(t, "test", "--help")
	if stderr != "" {
		t.Fatalf("stderr = %q", stderr)
	}
	stdout = strings.Join(strings.Fields(stdout), " ")
	for _, want := range []string{"TLM_SERVER_KEY, when set, is sent in place of the DSN's key", "refusing it is said, not retried"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("tlm test --help lacks %q:\n%s", want, stdout)
		}
	}
}
