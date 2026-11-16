package main

import (
	"regexp"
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
)

// loginFailure is a sign-in that did not work: Msg is plain text for the user
// (no rclone output, no HTML), Raw is the full scrubbed rclone text for the
// journal and the history only.
type loginFailure struct {
	Code string
	Msg  string
	Raw  string
}

func (e *loginFailure) Error() string { return e.Msg }

// fixable reports whether the user can correct it (the API answers 400).
func (e *loginFailure) fixable() bool {
	switch e.Code {
	case codeBadPassword, codeBadCode, codeAccount, codeADP:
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
