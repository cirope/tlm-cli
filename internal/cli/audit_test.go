package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/cirope/tlm-cli/internal/api"
)

func TestAuditWhoAndVia(t *testing.T) {
	viaAPI := "api"
	laptop := "laptop"
	tests := []struct {
		name     string
		entry    api.Audit
		who, via string
	}{
		{"a person on the web", api.Audit{Actor: &api.User{Name: "Ada", LastName: "Lovelace"}, Origin: "user"}, "Ada Lovelace", "web"},
		{"a person with a token", api.Audit{Actor: &api.User{Name: "Ada"}, Origin: "user", Via: &viaAPI, TokenName: &laptop}, "Ada", "API: laptop"},
		{"Tlm itself", api.Audit{Origin: "system"}, "System", ""},
		{"an account since deleted", api.Audit{Origin: "user", Via: &viaAPI}, "—", "API"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := actorText(&tt.entry); got != tt.who {
				t.Errorf("actorText = %q, want %q", got, tt.who)
			}
			if got := viaText(&tt.entry); got != tt.via {
				t.Errorf("viaText = %q, want %q", got, tt.via)
			}
		})
	}
}

// An invitation is sent, sent again, or ends in an outcome: the trail says
// so, in Tlm's audit page's words, rather than "create" and "destroy".
// Other items keep their event.
func TestAuditSaysWhatHappenedToAnInvitation(t *testing.T) {
	entry := func(event, itemType, outcome string) string {
		return `{"id":"Adt9Pq4ZrCd4","item_type":"` + itemType + `","item_id":"x","event":"` + event + `","actor":null,"origin":"system","changes":{},"created_at":"2026-11-13T12:00:00Z"` +
			map[bool]string{true: `,"outcome":"` + outcome + `"`, false: ""}[outcome != ""] + `}`
	}
	srv := newTlmServer(t, map[string]func(string) (int, string){
		"GET /orgs/acme/audits": func(string) (int, string) {
			return http.StatusOK, `{"data":[` + strings.Join([]string{
				entry("create", "invitation", ""), entry("update", "invitation", ""),
				entry("destroy", "invitation", "accepted"), entry("destroy", "invitation", "expired"),
				entry("destroy", "invitation", ""), entry("destroy", "project", ""),
			}, ",") + `],"next_cursor":null}`
		},
	})
	_, stdout, stderr := runWith(t, srv.URL, "audit")
	if stderr != "" {
		t.Fatalf("stderr = %q", stderr)
	}
	for i, want := range []struct{ event, item string }{
		{"sent", "invitation"}, {"sent again", "invitation"}, {"accepted", "invitation"},
		{"expired", "invitation"}, {"cancelled", "invitation"}, {"destroy", "project"},
	} {
		lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
		const rows = 6
		row := lines[len(lines)-rows+i]
		if !strings.Contains(row, " "+want.event+" ") || !strings.Contains(row, " "+want.item+" x") {
			t.Errorf("row %d = %q, want %q of %q", i, row, want.event, want.item)
		}
	}
}

func TestChangesText(t *testing.T) {
	got := changesText(map[string]json.RawMessage{
		"name":         json.RawMessage(`[null, "Shop"]`),
		"local_access": json.RawMessage(`[true, false]`),
		"slug":         json.RawMessage(`"shop"`),
	})
	want := "local_access: true → false; name: — → Shop; slug: shop"
	if got != want {
		t.Errorf("changesText = %q, want %q", got, want)
	}
}
