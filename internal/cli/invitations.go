package cli

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cirope/tlm-cli/internal/api"
	"github.com/cirope/tlm-cli/internal/render"
	"github.com/spf13/cobra"
)

func invitationsPath(org string) string { return api.OrgPath(org) + "/invitations" }

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func newInvitationsCmd(a *app) *cobra.Command {
	return group(a, "invitations", "Pending invitations to the organization (admins)",
		"  tlm invitations list\n  tlm invitations send Jnv7Kq2XpAb2\n  tlm invitations cancel Jnv7Kq2XpAb2",
		newInvitationsListCmd(a), newInvitationsSendCmd(a), newInvitationsCancelCmd(a))
}

func newInvitationsListCmd(a *app) *cobra.Command {
	var l listFlags
	c := &cobra.Command{
		Use:   "list [<org>]",
		Short: "Pending invitations, newest first",
		Long: "The invitations waiting to be accepted or declined, newest first. One\n" +
			"lasts seven days; past that it can't be accepted, and stays listed for\n" +
			"30 days so it can be sent again.",
		Example: "  tlm invitations list\n  tlm invitations list --org acme --json",
		Args:    argsBetween(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cl, org, err := a.orgArg(ctx, args)
			if err != nil {
				return err
			}
			now, loc := a.env.Now(), a.env.Location
			return printList(ctx, a, cl, &l, invitationsPath(org), nil, func(invitations []api.Invitation) string {
				rows := make([][]string, 0, len(invitations))
				for _, inv := range invitations {
					by := ""
					if inv.InvitedBy != nil {
						by = inv.InvitedBy.FullName()
					}
					rows = append(rows, []string{render.Safe(inv.ID), render.Safe(inv.Email), render.Safe(inv.Role), yesNo(inv.LocalAccess),
						render.Safe(by), expiresText(inv.ExpiresAt, now, loc)})
				}
				return render.Table([]string{"ID", "EMAIL", "ROLE", "WITHOUT SSO", "INVITED BY", "EXPIRES"}, rows)
			}, "No pending invitations in "+render.Safe(org)+".")
		},
	}
	l.add(c)
	return c
}

// expiresText is when an invitation expires; past then, it says so, since
// it can't be accepted any more.
func expiresText(at string, now time.Time, loc *time.Location) string {
	text := render.Time(at, loc, "2006-01-02 15:04")
	if t, err := time.Parse(time.RFC3339Nano, at); err == nil && t.Before(now) {
		text += " (expired)"
	}
	return text
}

// newMembersInviteCmd is under members, where the web app has it.
func newMembersInviteCmd(a *app) *cobra.Command {
	var (
		role        string
		localAccess bool
	)
	c := &cobra.Command{
		Use:   "invite <email>...",
		Short: "Invite people by email (admins)",
		Long: "Invite people to the organization: each gets an email with a link that\n" +
			"lasts seven days, and joins once they accept it in a browser.\n\n" +
			"With single sign-on on, an address off the organization's domains needs\n" +
			"--local-access. Someone who is already a member, or whose invitation\n" +
			"hasn't expired, is refused: send that one again with tlm invitations\n" +
			"send.\n\n" +
			"Tlm emails an address at most 5 times an hour, and an organization 200.\n" +
			"Past either, it says so and the addresses left aren't invited.",
		Example: "  tlm members invite new@example.com\n" +
			"  tlm members invite ana@example.com bo@example.com --role admin\n" +
			"  tlm members invite new@elsewhere.com --local-access",
		Args: argsBetween(1, 100),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkRole(role); err != nil {
				return err
			}
			ctx := cmd.Context()
			cl, org, err := a.orgArg(ctx, nil)
			if err != nil {
				return err
			}
			path := invitationsPath(org)
			code := ExitOK
			for i, email := range args {
				// Only what was set goes: Tlm's defaults, member and
				// signing in through SSO, apply to the rest.
				body := map[string]any{"email": email}
				if cmd.Flags().Changed("role") {
					body["role"] = role
				}
				if localAccess {
					body["local_access"] = true
				}
				var inv api.Invitation
				raw, err := cl.Send(ctx, http.MethodPost, path, nil, body, &inv)
				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					if addressRefused(err) {
						a.reportError(fmt.Errorf("%s: %w", render.Safe(email), err))
						code = ExitError
						continue
					}
					return silentError{a.stoppedInviting(err, email, args[i+1:])}
				}
				if a.flags.json {
					if err := a.printJSON(raw); err != nil {
						return err
					}
					continue
				}
				how := inv.Role
				if inv.LocalAccess {
					how += ", without SSO"
				}
				a.out("Invited %s to %s as %s (%s).", render.Safe(inv.Email), render.Safe(org), render.Safe(how), render.Safe(inv.ID))
			}
			if code != ExitOK {
				return silentError{code}
			}
			return nil
		},
	}
	c.Flags().StringVar(&role, "role", "member", "member or admin")
	c.Flags().BoolVar(&localAccess, "local-access", false, "they can enter without single sign-on: needed, with it on, for an address off the organization's domains")
	return c
}

// addressRefused reports whether err refuses this address: someone
// already a member, already invited, or outside the SSO domains.
func addressRefused(err error) bool {
	var e *api.Error
	return errors.As(err, &e) && e.Status == http.StatusUnprocessableEntity
}

// emailQuota reports whether err is Tlm's email limit for the hour.
func emailQuota(err error) bool {
	var e *api.Error
	return errors.As(err, &e) && e.Code == "too_many_emails"
}

// stoppedInviting reports a run that ended at email, and returns its exit
// code. Tlm may have invited email all the same when it failed or never
// answered: only a refusal says it didn't.
func (a *app) stoppedInviting(err error, email string, rest []string) int {
	uncertain := ""
	if uncertainlyInvited(err) {
		uncertain = email
	} else {
		rest = append([]string{email}, rest...)
	}
	if a.flags.json {
		extra := map[string]any{}
		if len(rest) > 0 {
			extra["not_invited"] = rest
		}
		if uncertain != "" {
			extra["uncertain"] = uncertain
		}
		fmt.Fprintf(a.env.Stderr, "%s\n", jsonError(err, extra))
		return max(exitCode(err), ExitError)
	}
	shown := err
	if emailQuota(err) || uncertain != "" {
		shown = fmt.Errorf("%s: %w", render.Safe(email), err)
	}
	a.reportError(shown)
	if uncertain != "" {
		a.warn("%s may or may not have been invited: check with tlm invitations list.", render.Safe(uncertain))
	}
	a.notInvited(rest, whyStopped(err))
	return max(exitCode(err), ExitError)
}

// uncertainlyInvited reports whether Tlm may have invited the address all
// the same: only a refusal, a 4xx, says it didn't.
func uncertainlyInvited(err error) bool {
	var e *api.Error
	return errors.As(err, &e) && (e.Status < 400 || e.Status >= 500)
}

// whyStopped says why a run ended before its last address, when Tlm gave
// a reason worth knowing.
func whyStopped(err error) string {
	if emailQuota(err) {
		return "since Tlm won't send more emails for now"
	}
	return ""
}

// notInvited names the addresses a run didn't get to.
func (a *app) notInvited(rest []string, why string) {
	if len(rest) == 0 {
		return
	}
	if why != "" {
		why = ", " + why
	}
	a.warn("Not invited%s: %s", why, render.Safe(strings.Join(rest, ", ")))
}

func newInvitationsSendCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "send <id>",
		Short: "Send it again, for another seven days",
		Long: "Send an invitation again, for another seven days: the link they already\n" +
			"have stops working.",
		Example: "  tlm invitations send Jnv7Kq2XpAb2\n  tlm invitations send Jnv7Kq2XpAb2 --json",
		Args:    argsBetween(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cl, org, err := a.orgArg(ctx, nil)
			if err != nil {
				return err
			}
			var inv api.Invitation
			raw, err := cl.Send(ctx, http.MethodPost, invitationsPath(org)+"/"+api.Seg(args[0])+"/send", nil, nil, &inv)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.out("Sent again to %s; it expires %s.", render.Safe(inv.Email), render.Time(inv.ExpiresAt, a.env.Location, "2006-01-02 15:04"))
			return nil
		},
	}
}

func newInvitationsCancelCmd(a *app) *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:   "cancel <id>",
		Short: "Cancel it: its link stops working (asks first)",
		Long: "Cancel an invitation: the link they were sent stops working. Someone\n" +
			"who isn't a member yet can be invited again.",
		Example: "  tlm invitations cancel Jnv7Kq2XpAb2\n  tlm invitations cancel Jnv7Kq2XpAb2 --yes",
		Args:    argsBetween(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cl, org, err := a.orgArg(ctx, nil)
			if err != nil {
				return err
			}
			const question = "Cancel this invitation? Its link stops working."
			const noTerminal = "its link stops working: pass --yes to do it without a terminal to ask at"
			if err := a.ask(yes, question, noTerminal); err != nil {
				return err
			}
			if _, err := cl.Send(ctx, http.MethodDelete, invitationsPath(org)+"/"+api.Seg(args[0]), nil, nil, nil); err != nil {
				return err
			}
			a.out("Cancelled the invitation %s.", render.Safe(args[0]))
			return nil
		},
	}
	addYes(c, &yes)
	return c
}
