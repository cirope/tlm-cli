# Changelog

What changed in each release of `tlm`, for the people who use it.

## Unreleased

- `tlm members invite <email>...` invites people by email (admins), with
  `--role admin` and `--local-access`. `tlm invitations list`, `send`
  (again, for another seven days) and `cancel` manage the ones waiting.
  Past Tlm's email limit for the hour, inviting says how long to wait and
  stops, naming the addresses left; a run that stops when Tlm fails says
  which address may have been invited all the same. Under `--json`, such
  an error carries `retry_after` (seconds), `not_invited` and, when it
  applies, `uncertain`.
- `tlm audit` says what happened to an invitation (sent, sent again,
  accepted, declined, cancelled or expired) instead of "create" and
  "destroy".
- New `tlm server-key`: shows the project's server key, whether it's
  required, and which key each environment's servers use; `create` and
  `rotate` print a new key's secret once, `require` and `optional` say
  whether only that key counts as a server, and `remove` deletes it.
  Replacing a leaked key at once (`rotate --stop-now`), requiring and
  removing it ask first. Admins.
- `tlm test` sends the project's server key (`TLM_SERVER_KEY`) in place
  of the DSN's key, as the Ruby, Node and Elixir packages do, and says so
  when Tlm refuses it. A `TLM_SERVER_KEY` that isn't a server key is a
  usage mistake.
- `tlm test` and `tlm upload` don't follow redirects: Go would have
  carried the key, or the upload token and the maps, to the same host on
  another port or scheme. A redirect is reported instead.
- Built with Go 1.27.5, which fixes security problems in Go's standard
  library.
- `tlm speed --json` prints Tlm's numbers rounded, as Tlm now answers:
  `cls` and `nav_cls` to at most three decimals, shares (`good`,
  `needs_work`, `poor`, `failed`, `share`) to at most four. Scripts that
  compared those exactly see the rounded values; the tables don't change.

## 0.5.1

- `tlm speed` shows `NAV CLS`, the layout shifts in the 500 ms after the
  click that started an in-app navigation (which CLS leaves out), as a
  score next to `NAV`: in the overview, in `speed page` and as a column
  of `speed pages`.

## 0.5.0

- `tlm guide --stack <id>` shows the general steps and one stack's part
  only (`elixir`, `node`, `javascript`, `ruby`, `other`; several with
  commas). Without the flag, the stack is read from the current
  directory (`Gemfile`, `mix.exs`, `package.json`); with several or none,
  the whole guide.
- `tlm origins --help` explains wildcard origins and what happens to
  events from an origin nobody answered yet.

## 0.4.0

- `issues delete <id>` deletes an issue and all its events, for good
  (admins), for when an event brought something that must not be kept.
  It shows the issue and asks first, or takes `--yes`.

## 0.3.1

- `tlm api --help` links to Tlm's API docs.

## 0.3.0

- A repository names its project in `.tlm.toml` (`tlm use --here
  acme/shop` writes it), found from the current directory up. It wins
  over `tlm use`'s machine-wide default; `--org`, `--project`, `TLM_ORG`
  and `TLM_PROJECT` still win over it.
- `projects create --origin <host>` allows the app's domains as the
  project is created (repeatable).
- `upload-tokens create --gh-secret <name>` stores the new token as a
  GitHub Actions secret through `gh secret set` (`--gh-env`,
  `--gh-repo`), so it never shows or goes through a shell.
- `upload --sources` maps scripts that have no source map line for line,
  from their own code, for apps that serve JavaScript as written
  (importmap). Minified ones are skipped with a warning.

## 0.2.0

- `tlm guide` prints Tlm's step-by-step guide for AI agents to add Tlm
  to an app, without signing in. `tlm --help`, `login` and
  `projects create` point to it.
- `upload` sends to the DSN without its key, path included, as `test`
  does: a Tlm served under a path gets its source maps there. It needs a
  DSN (`--dsn` or `TLM_DSN`), except with `--dry-run`, instead of
  falling back to tlm.hullop.com.
- `test` sends its event as platform `other`, so it no longer shows a
  project as Node.
- `issues list --platform` mentions `ruby`.

## 0.1.0

The first release of the Tlm CLI: one binary, for macOS, Linux and
Windows.

- `login`, `logout`, `whoami`, signing in by approving a code in the
  browser. The token is kept in the system keychain (or a file only you
  can read where there's none); `TLM_TOKEN` for CI and agents.
- `use acme/shop` sets the organization and project commands use when
  nothing else says.
- `projects list|create|show|edit|mute|unmute`, `dsn`, `upload-tokens`
  and `origins`.
- `issues list|show|events|event|resolve|ignore|reopen|assign`, with
  `--markdown` for an AI. An issue's id or its page's URL is enough.
- `speed` (Web Vitals, the slowest pages and requests, one page, one
  endpoint) and `signals` (when each environment was last heard from).
- `orgs list|show|edit`, `members list|role|remove` and `audit`, the
  organization's audit log.
- `upload` sends a build's source maps with an upload token, and `test`
  sends one test event.
- `open` opens the web app's page for a project or an issue; `api` makes
  a raw, authenticated request; `version` checks for a newer release;
  `completion` for bash, zsh, fish and PowerShell.
- Install with `curl -fsSL https://packages.hullop.com/tlm/install.sh | sh`,
  Homebrew (`cirope/tap/tlm`), `go install`, or Hullop's apt and dnf
  repositories at packages.hullop.com.
