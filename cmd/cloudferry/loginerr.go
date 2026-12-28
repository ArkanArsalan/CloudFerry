package main

import (
	"regexp"
	"slices"
	"strings"
)

// Machine codes of a failed sign-in (api.LoginStep.ErrorCode).
const (
	codeAppleBusy   = "apple_busy"
	codeBadPassword = "bad_password"
	codeBadCode     = "bad_code"
	codeAccount     = "account_check"
	codeOffline     = "offline"
	codeADP         = "adp"
	codeOther       = "other"

	// Browser sign-in.
	codeBrowserTimeout = "browser_timeout"
	codeBrowserDenied  = "browser_denied"
	codePortBusy       = "port_busy"
	codeCancelled      = "cancelled"

	// The user's own Google key (D-077).
	codeGoogleKeyRequired = "google_key_required"
	codeGoogleKeyRefused  = "google_key_refused"
)

// loginFailure is a sign-in that did not work: Msg is plain text for the user
// (no rclone output, no HTML), Raw is the full scrubbed rclone text for the
// journal and the history only.
type loginFailure struct {
	Code string
	Msg  string
	Raw  string
	// notPutBack: the previous sign-in could not be restored (errNotPutBack).
	notPutBack bool
}

func (e *loginFailure) Error() string { return e.Msg }

func (e *loginFailure) Is(target error) bool { return e.notPutBack && target == errNotPutBack }

// fixable reports whether the user can correct it (the API answers 400).
func (e *loginFailure) fixable() bool {
	switch e.Code {
	case codeBadPassword, codeBadCode, codeAccount, codeADP, codeBrowserDenied:
		return true
	}
	return false
}

var (
	httpStatusRe = regexp.MustCompile(`HTTP error (\d{3})`)
	htmlTagRe    = regexp.MustCompile(`<[^>]*>`)
	spaceRe      = regexp.MustCompile(`\s+`)
)

var codeMsgs = map[string]string{
	codeAppleBusy:   "Apple's sign-in service is not answering right now. It may be busy, or limiting sign-ins after several attempts. Nothing was changed. Wait about 30 minutes and try again.",
	codeBadPassword: "Apple did not accept this Apple ID or password.",
	codeBadCode:     "That code was not accepted. Check the newest code on your iPhone and try again.",
	codeAccount:     "Apple asks you to check your account. Sign in once at icloud.com in a browser, then try again.",
	codeOffline:     "CloudFerry could not reach Apple. Check your internet connection and try again.",
	codeADP:         "This account uses Advanced Data Protection, which CloudFerry cannot use yet.",
}

// googleKeyRequired refuses a Google sign-in without the user's own key.
func googleKeyRequired() *loginFailure {
	return &loginFailure{Code: codeGoogleKeyRequired, Raw: "no own Google key in the config",
		Msg: "Google Drive needs your own Google key. Add it first, then sign in."}
}

// googleKeyRefusals are how Google says it does not accept a client ID or secret.
var googleKeyRefusals = []string{"invalid_client", "unauthorized_client", "deleted_client", "the oauth client was not found"}

// scrubSecrets replaces every non-empty secret in s with "***".
func scrubSecrets(s string, secrets ...string) string {
	for _, x := range secrets {
		if x != "" {
			s = strings.ReplaceAll(s, x, "***")
		}
	}
	return s
}

// firstErrorLine is the first meaningful line of rclone's output: no usage or
// help text, no HTML tags, at most 200 characters.
func firstErrorLine(raw string) string {
	for _, l := range strings.Split(raw, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "Usage:") || strings.HasPrefix(l, "Flags:") {
			break
		}
		l = strings.TrimSpace(strings.TrimPrefix(l, "Error:"))
		l = strings.TrimSpace(strings.TrimPrefix(l, "ERROR :"))
		l = spaceRe.ReplaceAllString(htmlTagRe.ReplaceAllString(l, " "), " ")
		if l = strings.TrimSpace(l); l != "" {
			return clip(l, 200)
		}
	}
	return "unknown error"
}

// classifyLogin turns rclone's failure text into a plain message and a code.
// answering is true while a 2FA code is being checked (a refusal then means
// a wrong code). The result's Raw is raw; callers scrub secrets before.
func classifyLogin(raw string, answering bool) *loginFailure {
	low := strings.ToLower(raw)
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(low, s) {
				return true
			}
		}
		return false
	}
	status := 0
	if m := httpStatusRe.FindStringSubmatch(raw); m != nil {
		status = int(m[1][0]-'0')*100 + int(m[1][1]-'0')*10 + int(m[1][2]-'0')
	}
	code := codeOther
	switch {
	case has("advanced data protection"):
		code = codeADP
	case has("2fa", "verification code", "security code") && has("invalid", "incorrect", "wrong", "expired", "not accepted", "failed"):
		code = codeBadCode
	case status == 500 || status == 502 || status == 503 || status == 504 || has("service temporarily unavailable"):
		code = codeAppleBusy
	case status == 409 || status == 421 || has("locked", "account"):
		code = codeAccount
	case status == 401 || status == 403 || has("-20101", "invalid", "incorrect", "unauthorized", "forbidden"):
		code = codeBadPassword
		if answering {
			code = codeBadCode
		}
	case has("no such host", "timeout", "timed out", "connection refused", "network is unreachable", "i/o timeout"):
		code = codeOffline
	}
	msg, ok := codeMsgs[code]
	if !ok {
		msg = "Sign-in did not finish: " + strings.TrimRight(firstErrorLine(raw), ".") + ". Nothing was changed."
	}
	return &loginFailure{Code: code, Msg: msg, Raw: raw}
}

// browserMsgs are the messages of a browser sign-in; rclone's text never
// reaches the user. {company} is who runs the sign-in page.
var browserMsgs = map[string]string{
	codeBrowserTimeout:   "The sign-in was not finished in the browser in time. Nothing was changed. Try again.",
	codeBrowserDenied:    "The sign-in was not approved in the browser. Nothing was changed.",
	codePortBusy:         "Another program is using the sign-in port (53682), perhaps another sign-in. Close it and try again. Nothing was changed.",
	codeCancelled:        "The sign-in was cancelled. Nothing was changed.",
	codeGoogleKeyRefused: "Google did not accept your Google key. Check the client ID and secret, then try again. Nothing was changed.",
	codeOffline:          "CloudFerry could not reach {company}. Check your internet connection and try again.",
	codeOther:            "The sign-in with {company} did not finish. Nothing was changed. Try again.",
}

// browserFailure builds the failure of a browser sign-in with the cloud of the
// provider name. The cancelled and timeout messages name no cloud.
func browserFailure(cloud, code, raw string) *loginFailure {
	company := "Microsoft"
	if cloud == "gdrive" {
		company = "Google"
	}
	return &loginFailure{Code: code, Msg: strings.ReplaceAll(browserMsgs[code], "{company}", company), Raw: scrubTokens(raw)}
}

var tokenRe = regexp.MustCompile(`(?i)((?:access_token|refresh_token|id_token|client_secret|[?&]code)"?\s*[:=]\s*"?)[^"&\s,}]+`)

// scrubTokens removes OAuth tokens and codes from rclone's text.
func scrubTokens(s string) string { return tokenRe.ReplaceAllString(s, "${1}***") }

// classifyBrowser turns rclone's failure text of a browser sign-in into a code.
func classifyBrowser(cloud, raw string) *loginFailure {
	low := strings.ToLower(raw)
	code := codeOther
	switch {
	case strings.Contains(low, "address already in use") || strings.Contains(low, "only one usage of each socket address"):
		code = codePortBusy
	case strings.Contains(low, "access_denied"):
		code = codeBrowserDenied
	default:
		for _, s := range []string{"no such host", "timed out", "i/o timeout", "connection refused", "network is unreachable"} {
			if strings.Contains(low, s) {
				code = codeOffline
			}
		}
	}
	return browserFailure(cloud, code, raw)
}

// classifyStep is classifyBrowser for one of rclone's configuration steps, the
// only place where Google's refusal of the key is looked for: the listing of the
// root logs file names, and the key was accepted just before it.
func classifyStep(cloud, raw string) *loginFailure {
	lf := classifyBrowser(cloud, raw)
	low := strings.ToLower(raw)
	if cloud == "gdrive" && (lf.Code == codeOther || lf.Code == codeOffline) &&
		slices.ContainsFunc(googleKeyRefusals, func(s string) bool { return strings.Contains(low, s) }) {
		return browserFailure(cloud, codeGoogleKeyRefused, raw)
	}
	return lf
}
