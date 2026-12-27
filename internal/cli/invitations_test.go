package cli

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// invitationJSON is an invitation as Tlm answers it, in the acme
// organization.
const invitationJSON = `{"created_at":"2026-11-13T12:00:00Z","email":"carol@example.com",` +
	`"expires_at":"2026-11-20T12:00:00Z","id":"Jnv7Kq2XpAb2",` +
	`"invited_by":{"id":"UsrAda7Kq2Xp","last_name":"Lovelace","name":"Ada"},"local_access":false,"role":"member"}`

const invitationsRoute = "/orgs/acme/invitations"

// invited is Tlm's answer to inviting the address in the request's body,
// with the role and the access it asked for.
func invited(body string) (int, string) {
	email, _, _ := strings.Cut(strings.TrimPrefix(body, `{"email":"`), `"`)
	out := strings.Replace(invitationJSON, "carol@example.com", email, 1)
	if strings.Contains(body, `"role":"admin"`) {
		out = strings.Replace(out, `"role":"member"`, `"role":"admin"`, 1)
	}
	if strings.Contains(body, `"local_access":true`) {
		out = strings.Replace(out, `"local_access":false`, `"local_access":true`, 1)
	}
	return http.StatusCreated, out
}

func quotaBody() string {
	return `{"error":{"code":"too_many_emails","message":"Your organization has sent too many emails. Try again in an hour."}}`
}

// Only what the person set goes in the request: Tlm's defaults, member
// and signing in through SSO, apply to the rest.
func TestMembersInviteSendsOnlyWhatWasSet(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"POST " + invitationsRoute: invited,
	})
	code, stdout, stderr := runWith(t, srv.URL, "members", "invite", "carol@example.com")
	if code != ExitOK || stdout != "Invited carol@example.com to acme as member (Jnv7Kq2XpAb2).\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = runWith(t, srv.URL, "members", "invite", "carol@example.com", "--role", "admin", "--local-access")
	if code != ExitOK || stdout != "Invited carol@example.com to acme as admin, without SSO (Jnv7Kq2XpAb2).\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	want := []string{
		`POST ` + invitationsRoute + ` {"email":"carol@example.com"}`,
		`POST ` + invitationsRoute + ` {"email":"carol@example.com","local_access":true,"role":"admin"}`,
	}
	if !reflect.DeepEqual(srv.got, want) {
		t.Errorf("requests = %q, want %q", srv.got, want)
	}
	if code, _, stderr := runWith(t, srv.URL, "members", "invite", "carol@example.com", "--role", "owner"); code != ExitUsage || !strings.Contains(stderr, `unknown role "owner"`) {
		t.Errorf("a role that isn't one: exit %d, stderr %q", code, stderr)
	}
}

// Past the email limit Tlm says so for most of an hour: the person is
// told how long, and the addresses after aren't tried.
func TestMembersInviteStopsAtTheEmailLimit(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"POST " + invitationsRoute: func(body string) (int, string) {
			if strings.Contains(body, "limit@example.com") {
				return http.StatusTooManyRequests, quotaBody()
			}
			return invited(body)
		},
	})
	srv.retryAfter = map[int]string{http.StatusTooManyRequests: "1800"}
	code, stdout, stderr := runWith(t, srv.URL, "members", "invite", "ok@example.com", "limit@example.com", "last@example.com")
	if code != ExitError || !strings.Contains(stdout, "Invited ok@example.com") {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
	for _, want := range []string{
		"error: limit@example.com: Your organization has sent too many emails. Try again in an hour.\n",
		"Tlm won't send more invitation emails for 30 minutes: try again then.\n",
		"Not invited, since Tlm won't send more emails for now: limit@example.com, last@example.com\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}
	if len(srv.got) != 2 {
		t.Errorf("requests = %q, want two: the limit must stop the rest", srv.got)
	}
}

// A 422 refuses that one address: it's reported, and the rest still go.
func TestMembersInviteGoesOnPastOtherRefusals(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"POST " + invitationsRoute: func(body string) (int, string) {
			if strings.Contains(body, "bad@example.com") {
				return http.StatusUnprocessableEntity, `{"error":{"code":"invalid","fields":{"email":["is already a member of this organization"]},"message":"Some values aren't valid."}}`
			}
			return invited(body)
		},
	})
	code, stdout, stderr := runWith(t, srv.URL, "members", "invite", "bad@example.com", "good@example.com")
	// Only the one Tlm accepted is announced as invited.
	if code != ExitError || stdout != "Invited good@example.com to acme as member (Jnv7Kq2XpAb2).\n" ||
		!strings.Contains(stderr, "error: bad@example.com: Some values aren't valid.") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if len(srv.got) != 2 {
		t.Errorf("requests = %q, want both addresses tried", srv.got)
	}
	code, stdout, _ = runWith(t, srv.URL, "members", "invite", "bad@example.com", "good@example.com", "--json")
	if code != ExitError || strings.Count(stdout, `"id": "Jnv7Kq2XpAb2"`) != 1 {
		t.Errorf("--json: exit %d, stdout %q, want only the accepted invitation", code, stdout)
	}
}

// A refusal of the person, not of the address, ends the run: it is said
// once, and the addresses left are named as not invited.
func TestMembersInviteStopsWhenTlmRefusesThePerson(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"POST " + invitationsRoute: func(string) (int, string) {
			return http.StatusForbidden, `{"error":{"code":"forbidden","message":"Your role here doesn't allow it."}}`
		},
	})
	code, stdout, stderr := runWith(t, srv.URL, "members", "invite", "first@example.com", "second@example.com")
	if code != ExitError || stdout != "" {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
	for _, want := range []string{"error: Your role here doesn't allow it.\n", "Not invited: first@example.com, second@example.com\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}
	if strings.Count(stderr, "Your role here") != 1 || len(srv.got) != 1 {
		t.Errorf("stderr mentions the refusal %d times over %d requests; want once, one request", strings.Count(stderr, "Your role here"), len(srv.got))
	}
}

func TestInvitationsSendSaysWhenItExpires(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"POST " + invitationsRoute + "/Jnv7Kq2XpAb2/send": func(string) (int, string) { return http.StatusOK, invitationJSON },
	})
	code, stdout, stderr := runWith(t, srv.URL, "invitations", "send", "Jnv7Kq2XpAb2")
	if code != ExitOK || !strings.HasPrefix(stdout, "Sent again to carol@example.com; it expires ") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if got := srv.got[0]; got != "POST "+invitationsRoute+"/Jnv7Kq2XpAb2/send " {
		t.Errorf("request = %q", got)
	}
}

// Cancelling stops the link they were sent: it asks first.
func TestInvitationsCancelAsks(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"DELETE " + invitationsRoute + "/Jnv7Kq2XpAb2": func(string) (int, string) { return http.StatusNoContent, "" },
	})
	question := "Cancel this invitation? Its link stops working. [y/N] "
	code, stdout, stderr := runAnswering(t, "n\n", srv.URL, "invitations", "cancel", "Jnv7Kq2XpAb2")
	if code != ExitError || stdout != "" || !strings.Contains(stderr, question) || !strings.Contains(stderr, "Nothing changed.") {
		t.Errorf("no: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if len(srv.got) != 0 {
		t.Errorf("requests = %q, want none", srv.got)
	}
	code, stdout, _ = runAnswering(t, "y\n", srv.URL, "invitations", "cancel", "Jnv7Kq2XpAb2")
	if code != ExitOK || stdout != "Cancelled the invitation Jnv7Kq2XpAb2.\n" {
		t.Errorf("yes: exit %d, stdout %q", code, stdout)
	}
	if got := srv.got[0]; got != "DELETE "+invitationsRoute+"/Jnv7Kq2XpAb2 " {
		t.Errorf("request = %q", got)
	}
}

func TestInvitationsListShowsWhoIsWaiting(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"GET " + invitationsRoute: func(string) (int, string) {
			return http.StatusOK, `{"data":[` + invitationJSON + `],"next_cursor":null}`
		},
	})
	code, stdout, stderr := runWith(t, srv.URL, "invitations", "list")
	if code != ExitOK {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{"ID", "EMAIL", "ROLE", "WITHOUT SSO", "INVITED BY", "EXPIRES", "Jnv7Kq2XpAb2", "carol@example.com", "member", "no", "Ada Lovelace"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if code, _, stderr := runWith(t, srv.URL, "invitations", "list", "--json"); code != ExitOK {
		t.Errorf("--json: exit %d, stderr %q", code, stderr)
	}
}

// Under --json the error says how long to wait, and which addresses a
// stopped run didn't get to: nothing is left to plain-text warnings.
func TestInviteJSONErrorsCarryWhatTheRunLeft(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"POST " + invitationsRoute: func(body string) (int, string) {
			if strings.Contains(body, "gone@example.com") {
				return http.StatusInternalServerError, ""
			}
			return http.StatusTooManyRequests, quotaBody()
		},
	})
	srv.retryAfter = map[int]string{http.StatusTooManyRequests: "1800"}
	for name, tc := range map[string]struct {
		addresses []string
		want      string
	}{
		"the email limit": {
			[]string{"limit@example.com", "last@example.com"},
			`{"error":{"code":"too_many_emails","message":"Your organization has sent too many emails. Try again in an hour.",` +
				`"not_invited":["limit@example.com","last@example.com"],"retry_after":1800}}`,
		},
		"a 5xx": {
			[]string{"gone@example.com", "last@example.com"},
			`{"error":{"code":"http_error","message":"HTTP 500 Internal Server Error",` +
				`"not_invited":["last@example.com"],"uncertain":"gone@example.com"}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, stdout, stderr := runWith(t, srv.URL, append([]string{"members", "invite"}, append(tc.addresses, "--json")...)...)
			if stdout != "" || stderr != tc.want+"\n" {
				t.Errorf("stdout %q, stderr %q, want %q", stdout, stderr, tc.want)
			}
		})
	}
}

// Past a 5xx or with no answer, Tlm may have invited the address: it is
// named as uncertain, with how to check, and the rest as not invited.
func TestMembersInviteNamesTheUncertainAddress(t *testing.T) {
	const check = " may or may not have been invited: check with tlm invitations list.\n"
	t.Run("a 5xx", func(t *testing.T) {
		srv := newTlmServer(t, map[string]func(string) (int, string){
			"POST " + invitationsRoute: func(body string) (int, string) {
				if strings.Contains(body, "flaky@example.com") {
					return http.StatusInternalServerError, ""
				}
				return invited(body)
			},
		})
		code, stdout, stderr := runWith(t, srv.URL, "members", "invite", "ok@example.com", "flaky@example.com", "last@example.com")
		for _, want := range []string{
			"error: flaky@example.com: HTTP 500 Internal Server Error\n",
			"warning: flaky@example.com" + check,
			"warning: Not invited: last@example.com\n",
		} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr = %q, want %q", stderr, want)
			}
		}
		if code != ExitError || stdout != "Invited ok@example.com to acme as member (Jnv7Kq2XpAb2).\n" || len(srv.got) != 2 {
			t.Errorf("exit %d, stdout %q, requests %q", code, stdout, srv.got)
		}
	})
	t.Run("no answer", func(t *testing.T) {
		srv := newTlmServer(t, map[string]func(string) (int, string){})
		srv.Close()
		code, _, stderr := runWith(t, srv.URL, "members", "invite", "gone@example.com", "last@example.com")
		for _, want := range []string{"error: gone@example.com: couldn't reach ", "warning: gone@example.com" + check, "warning: Not invited: last@example.com\n"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr = %q, want %q", stderr, want)
			}
		}
		if code != ExitError {
			t.Errorf("exit %d, stderr %q", code, stderr)
		}
	})
}

// A refused token in the middle of a run is about the person, said once:
// the addresses left, the one being tried included, are not invited.
func TestMembersInviteStopsWhenTheTokenIsRefusedMidway(t *testing.T) {
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"POST " + invitationsRoute: func(body string) (int, string) {
			if strings.Contains(body, "revoked@example.com") {
				return http.StatusUnauthorized, `{"error":{"code":"unauthorized","message":"This token is unknown, was revoked or expired. Sign in again."}}`
			}
			return invited(body)
		},
	})
	code, stdout, stderr := runWith(t, srv.URL, "members", "invite", "ok@example.com", "revoked@example.com", "last@example.com")
	for _, want := range []string{
		"error: This token is unknown, was revoked or expired. Sign in again.\n",
		"run: tlm login\n",
		"warning: Not invited: revoked@example.com, last@example.com\n",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	}
	if strings.Contains(stderr, "may or may not") {
		t.Errorf("a refused token leaves nothing uncertain: %q", stderr)
	}
	if code != ExitAuth || stdout != "Invited ok@example.com to acme as member (Jnv7Kq2XpAb2).\n" || len(srv.got) != 2 {
		t.Errorf("exit %d, stdout %q, requests %q", code, stdout, srv.got)
	}
}
