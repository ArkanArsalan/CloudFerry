# Spike: iCloud login through rclone (B3 part 1)

Sources: rclone v1.75.2 on this machine (`rclone help backend iclouddrive`, `rclone config create --help`,
`rclone config providers`, `/usr/share/doc/rclone/docs/content/iclouddrive.md`). No network, no real remote, no
login was run. "OBSERVED" = read in those texts. Everything else is UNVERIFIED.

## Options of the `iclouddrive` backend (OBSERVED)
- `service` (drive|photos, default drive), `apple_id` (required), `password` (required, IsPassword: must be
  obscured, so `--obscure` is used), `client_id`, `encoding`, `description` (advanced).
- `trust_token` and `cookies` are in `rclone config providers` with `Hide: 3` (hidden from questions and help) but
  they are real config keys. The interactive example in the docs shows rclone writing both after the 2FA step.

## Non-interactive state machine
- OBSERVED (rclone docs): with `--non-interactive`, when rclone has a question it prints a JSON blob
  `{"State": "...", "Option": {"Name", "Help", "Default", "Examples", "Required", "IsPassword", "Type",
  "Exclusive"}, "Error": "..."}`. The answer goes back with
  `rclone config update <name> --continue --state "<State>" --result "<answer>"` (passwords in the clear on
  `--continue`; defaults must be re-passed). The process ends with a result whose `State` is `""`. If `Error` is
  set it is shown with the question.
- OBSERVED (docs, interactive session): the 2FA question is an option named `config_2fa`:
  "Two-factor authentication: enter your 2FA code or type 'sms' for a text message".
- UNVERIFIED: that `config create ... --non-interactive` returns exactly that option as the JSON question (Name
  `config_2fa`), the `State` string, how a wrong code is reported (Error in the next JSON, or a non-zero exit),
  and whether typing `sms` yields a second `config_2fa` question.
- UNVERIFIED: whether `config create` for an existing name fails (we use `config update` for re-login).
- UNVERIFIED: which of `--continue` calls needs `apple_id`/`password` re-passed (the docs say defaults must be).

## Cookies / trust-token workaround (R1)
- OBSERVED: both keys are ordinary config keys, so `rclone config create name iclouddrive trust_token=... cookies=...`
  or editing the file can set them; no new rclone option is needed to inject them. With ADP the docs say rclone
  requests PCS cookies after 2FA and Apple may need approval on a trusted device; stale `cookies`/`trust_token`
  can be cleared in the config.
- UNVERIFIED: whether the HTTP 400 / invalid-session problem (R1) is fixed in v1.75.2 by the SRP flow, whether a
  browser-obtained cookie set is accepted, and how the webview (v0.5) could reach those cookies.

## Remains unknown until the stakeholder tries a real account
Whether the login completes non-interactively end to end; the exact 2FA JSON; trust-token lifetime in practice
(docs say 30 days); what a sync prints when the token has expired (our classifier maps it to auth-required);
whether `rclone config update` keeps the old tokens on a failed re-login.

## Update: no secrets in argv
`cloudferry login` no longer passes the password to `rclone config create/update` (argv is world-readable in
/proc). It runs `rclone obscure -` (password on stdin), writes `[cf-<pair>]` (type, apple_id, obscured password)
into its own 0600 rclone config, then starts the state machine with `config update cf-<pair> apple_id=<id>
--non-interactive`. UNVERIFIED against the real account: that this start, with the password pre-written in the
config, triggers the 2FA question. If it does not (rclone may need the password re-passed or reports a login
error), the stakeholder test should report rclone's exact output. Fallback: add `--all` to the start call so rclone
asks every option, and answer `password` with the obscured value from the config via `--result` (still not the
plaintext).
