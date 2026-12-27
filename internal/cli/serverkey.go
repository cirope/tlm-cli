package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/cirope/tlm-cli/internal/api"
	"github.com/cirope/tlm-cli/internal/render"
	"github.com/spf13/cobra"
)

const serverKeyLong = `A project's server key proves that events and heartbeats come from one of
its servers. The DSN's key is public: anyone who copies it from a web page
can pass for one. With a server key, only your servers can, once it's
required. Admins.

The key is secret: set it as TLM_SERVER_KEY next to TLM_DSN, in your
servers' environment, never in a web page, the DSN or a URL. The SDKs read
it and send it in place of the DSN's key, and so does tlm test.

Without an action, it shows the key, whether it's required, and which key
each environment's servers used lately.`

const serverKeyKept = "This is the only time it's shown. Set it as TLM_SERVER_KEY next to TLM_DSN, in your servers' environment: never in a web page, the DSN or a URL."

// serverKeyUseText is how Tlm's settings page words each environment's key.
var serverKeyUseText = map[string]string{
	"server": "Uses the server key",
	"public": "Still uses the public key",
	"both":   "Some servers still use the public key",
}

func serverKeyPath(org, project string) string {
	return api.ProjectPath(org, project) + "/server-key"
}

// arg is the project named after the action, when it is.
func arg(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

func newServerKeyCmd(a *app) *cobra.Command {
	c := &cobra.Command{
		Use:     "server-key [<project>]",
		Short:   "The project's server key, and which servers use it",
		Long:    serverKeyLong,
		Example: "  tlm server-key\n  tlm server-key create\n  tlm server-key rotate\n  tlm server-key require",
		Args:    argsBetween(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cl, org, project, err := a.project(ctx, arg(args))
			if err != nil {
				return err
			}
			s, raw, err := readServerKey(ctx, cl, org, project)
			if err != nil {
				return err
			}
			if a.flags.json {
				return a.printJSON(raw)
			}
			a.printServerKey(s, project)
			return nil
		},
	}
	c.AddCommand(newServerKeyCreateCmd(a), newServerKeyRotateCmd(a), newServerKeyRequireCmd(a),
		newServerKeyOptionalCmd(a), newServerKeyRemoveCmd(a))
	return c
}

// readServerKey is the project's server key state.
func readServerKey(ctx context.Context, cl *api.Client, org, project string) (*api.ServerKey, []byte, error) {
	var s api.ServerKey
	raw, err := cl.Get(ctx, serverKeyPath(org, project), nil, &s)
	if err != nil {
		return nil, nil, err
	}
	return &s, raw, nil
}

// currentServerKey is readServerKey when the project has a key.
func currentServerKey(ctx context.Context, cl *api.Client, org, project string) (*api.ServerKey, error) {
	s, _, err := readServerKey(ctx, cl, org, project)
	if err != nil {
		return nil, err
	}
	if s.Key == nil {
		return nil, noServerKey(project)
	}
	return s, nil
}

// noServerKey is Tlm's 404 without a key, said with how to get one.
func noServerKey(project string) error {
	return &api.Error{Status: http.StatusNotFound, Code: "not_found",
		Message: fmt.Sprintf("%s has no server key. Create one with: tlm server-key create", render.Safe(project))}
}

// goneMeanwhile is err from changing a key that was just read, said as
// when there was none: Tlm answers 404 once it has been removed.
func goneMeanwhile(err error, project string) error {
	var e *api.Error
	if errors.As(err, &e) && e.Status == http.StatusNotFound {
		return noServerKey(project)
	}
	return err
}

func (a *app) printServerKey(s *api.ServerKey, project string) {
	if s.Key == nil {
		a.out("%s has no server key.", render.Safe(project))
		a.progress("The DSN's key is public: anyone who copies it can pass for one of %s's servers. Create one with: tlm server-key create", render.Safe(project))
		return
	}
	by := ""
	if s.Key.CreatedBy != nil {
		by = " by " + s.Key.CreatedBy.FullName()
	}
	a.out("%s's server key: tlms_…%s, made%s %s", render.Safe(project), render.Safe(s.Key.Hint), render.Safe(by),
		render.Ago(s.Key.CreatedAt, a.env.Now()))
	if s.Required {
		a.out("Only this key counts as a server.")
	} else {
		a.out("Not required: the DSN's public key counts as a server too.")
		a.progress("Once every server uses it: tlm server-key require")
	}
	a.out("Servers in the last day:")
	if len(s.Environments) == 0 {
		a.out("No server has reported in the last day.")
		return
	}
	now := a.env.Now()
	rows := make([][]string, 0, len(s.Environments))
	for _, e := range s.Environments {
		used, ok := serverKeyUseText[e.Key]
		if !ok {
			used = render.Safe(e.Key)
		}
		rows = append(rows, []string{render.Safe(environmentName(e.Environment)), used, render.Ago(e.LastSeenAt, now)})
	}
	a.out("%s", render.Table([]string{"ENVIRONMENT", "KEY", "LAST SEEN"}, rows))
}

func environmentName(environment string) string {
	if environment == "" {
		return "—"
	}
	return environment
}

// showNewServerKey prints a new key's secret, this once: alone on stdout,
// for a pipe; what it is and where it belongs on stderr.
func (a *app) showNewServerKey(raw []byte, s *api.ServerKey, project string) error {
	if a.flags.json {
		return a.printJSON(raw)
	}
	hint := ""
	if s.Key != nil {
		hint = s.Key.Hint
	}
	a.progress("Server key for %s (tlms_…%s):", render.Safe(project), render.Safe(hint))
	a.out("%s", render.Safe(s.Secret))
	fmt.Fprintln(a.env.Stderr, serverKeyKept)
	return nil
}

func newServerKeyCreateCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "create [<project>]",
		Short: "Create one; prints the secret once",
		Long: "Create the project's server key and print its secret, this once. Set it as\n" +
			"TLM_SERVER_KEY next to TLM_DSN, in your servers' environment.",
		Example: "  tlm server-key create",
		Args:    argsBetween(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cl, org, project, err := a.project(ctx, arg(args))
			if err != nil {
				return err
			}
			var s api.ServerKey
			raw, err := cl.Send(ctx, http.MethodPost, serverKeyPath(org, project), nil, nil, &s)
			if err != nil {
				return err
			}
			return a.showNewServerKey(raw, &s, project)
		},
	}
}

func newServerKeyRotateCmd(a *app) *cobra.Command {
	var yes, stopNow bool
	c := &cobra.Command{
		Use:   "rotate [<project>]",
		Short: "A new key; the current one keeps working for 24 hours",
		Long: "Replace the project's server key with a new one, and print its secret, this\n" +
			"once. The current one keeps working for 24 hours, so servers can move to\n" +
			"the new one in that time. --stop-now ends it at once, for one that\n" +
			"leaked: that asks first.",
		Example: "  tlm server-key rotate\n  tlm server-key rotate --stop-now --yes",
		Args:    argsBetween(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cl, org, project, err := a.project(ctx, arg(args))
			if err != nil {
				return err
			}
			if _, err := currentServerKey(ctx, cl, org, project); err != nil {
				return err
			}
			if stopNow {
				const question = "Replace the server key? The current one stops working at once: use this if it leaked."
				const noTerminal = "the current one stops working at once: pass --yes to do it without a terminal to ask at"
				if err := a.ask(yes, question, noTerminal); err != nil {
					return err
				}
			}
			var s api.ServerKey
			raw, err := cl.Send(ctx, http.MethodPost, serverKeyPath(org, project)+"/rotate", nil,
				map[string]bool{"stop_now": stopNow}, &s)
			if err != nil {
				return goneMeanwhile(err, project)
			}
			return a.showNewServerKey(raw, &s, project)
		},
	}
	c.Flags().BoolVar(&stopNow, "stop-now", false, "the current one stops working at once, for one that leaked (asks first)")
	addYes(c, &yes)
	return c
}

// requireQuestion is Tlm's settings page's: naming the environments whose
// servers don't use the key, since they stop counting as servers.
func requireQuestion(s *api.ServerKey) string {
	var waiting []string
	for _, e := range s.Environments {
		if e.Key == "public" {
			waiting = append(waiting, render.Safe(environmentName(e.Environment)))
		}
	}
	if len(waiting) == 0 {
		return "Require the server key? What arrives with the public key will count as a browser's."
	}
	return fmt.Sprintf("Require the server key? These environments haven't used it, so their servers will stop counting as servers until they do: %s.",
		strings.Join(waiting, ", "))
}

func newServerKeyRequireCmd(a *app) *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:   "require [<project>]",
		Short: "Only this key counts as a server (asks first)",
		Long: "Require the server key: from then on, what arrives with the DSN's public\n" +
			"key counts as a web page's. Turn it on once every environment's servers\n" +
			"use the key. Errors sent with the public key are still kept, within the\n" +
			"web pages' limits.",
		Example: "  tlm server-key require\n  tlm server-key require --yes",
		Args:    argsBetween(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.setServerKeyRequired(cmd, args, true, yes)
		},
	}
	addYes(c, &yes)
	return c
}

func newServerKeyOptionalCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "optional [<project>]",
		Short: "Stop requiring it: the public key counts as a server again",
		Long: "Stop requiring the server key: what arrives with the DSN's public key\n" +
			"counts as a server again.",
		Example: "  tlm server-key optional",
		Args:    argsBetween(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.setServerKeyRequired(cmd, args, false, true)
		},
	}
}

func (a *app) setServerKeyRequired(cmd *cobra.Command, args []string, required, yes bool) error {
	ctx := cmd.Context()
	cl, org, project, err := a.project(ctx, arg(args))
	if err != nil {
		return err
	}
	s, err := currentServerKey(ctx, cl, org, project)
	if err != nil {
		return err
	}
	if required {
		const noTerminal = "it changes what counts as a server: pass --yes to do it without a terminal to ask at"
		if err := a.ask(yes, requireQuestion(s), noTerminal); err != nil {
			return err
		}
	}
	var out api.ServerKey
	raw, err := cl.Send(ctx, http.MethodPatch, serverKeyPath(org, project), nil, map[string]bool{"required": required}, &out)
	if err != nil {
		return goneMeanwhile(err, project)
	}
	if a.flags.json {
		return a.printJSON(raw)
	}
	if required {
		a.out("Only %s's server key counts as a server now.", render.Safe(project))
	} else {
		a.out("The DSN's public key counts as a server for %s again.", render.Safe(project))
	}
	return nil
}

func newServerKeyRemoveCmd(a *app) *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:   "remove [<project>]",
		Short: "Remove it (asks first)",
		Long: "Remove the project's server key, and stop requiring it. It stops working\n" +
			"at once: servers go on with the DSN's key, and say so in their logs.",
		Example: "  tlm server-key remove --yes",
		Args:    argsBetween(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cl, org, project, err := a.project(ctx, arg(args))
			if err != nil {
				return err
			}
			s, err := currentServerKey(ctx, cl, org, project)
			if err != nil {
				return err
			}
			question := "Remove the server key? It stops working at once."
			if s.Required {
				question = "Remove the server key? It stops working at once, and anything sent without a web page's domain will count as a server again."
			}
			if err := a.confirm(yes, question); err != nil {
				return err
			}
			if _, err := cl.Send(ctx, http.MethodDelete, serverKeyPath(org, project), nil, nil, nil); err != nil {
				return goneMeanwhile(err, project)
			}
			a.out("Removed %s's server key.", render.Safe(project))
			return nil
		},
	}
	addYes(c, &yes)
	return c
}
