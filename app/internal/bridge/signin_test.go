package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// loginDaemon answers every POST and DELETE with what step holds now: an
// api.LoginStep, or an *api.APIError.
func loginDaemon(t *testing.T, step *any) *Service {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/status" {
			json.NewEncoder(w).Encode(api.Status{Pairs: []api.Pair{{Name: "a", State: "idle"}}})
			return
		}
		switch a := (*step).(type) {
		case *api.APIError:
			w.WriteHeader(a.HTTPStatus)
			json.NewEncoder(w).Encode(api.Error{Error: api.ErrorBody{Code: a.Code, Message: a.Message}})
		default:
			json.NewEncoder(w).Encode(a)
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return New(sock, &rec{})
}

func TestSignInIsBusy(t *testing.T) {
	var answer any
	s := loginDaemon(t, &answer)
	apiErr := func(status int, code string) *api.APIError {
		return &api.APIError{HTTPStatus: status, Code: code, Message: "no"}
	}
	question := api.LoginStep{State: "s1", Question: &api.LoginQuestion{Name: "2fa"}}
	waiting := api.LoginStep{State: "browser", Waiting: true}

	start := func(a any) func() {
		return func() { answer = a; s.LoginStart("a", api.LoginStartRequest{}) }
	}
	next := func(state string, a any) func() {
		return func() { answer = a; s.LoginContinue("a", api.LoginContinueRequest{State: state}) }
	}
	steps := []struct {
		name string
		do   func()
		busy bool
	}{
		{"nothing", func() {}, false},
		{"a question", start(question), true},
		{"wrong code, asked again", next("s1", api.LoginStep{State: "s1", Error: "wrong", Question: question.Question}), true},
		{"wrong code, refused", next("s1", apiErr(400, api.CodeBadRequest)), true},
		{"keyring locked", next("s1", apiErr(503, api.CodeKeyringLocked)), true},
		{"done", next("s1", api.LoginStep{Done: true}), false},
		{"done at once", start(api.LoginStep{Done: true}), false},
		{"failed start", start(apiErr(400, api.CodeBadRequest)), false},
		{"again", start(question), true},
		{"the step failed", next("s1", apiErr(500, api.CodeInternal)), false},
		{"browser", start(waiting), true},
		{"still waiting", next("browser", waiting), true},
		// The browser sign-in has ended, also when the user can correct the reason.
		{"not approved", next("browser", apiErr(400, "browser_denied")), false},
		{"browser again", start(waiting), true},
		{"cancel", func() { answer = api.Pair{}; s.LoginCancel("a") }, false},
		{"open", start(question), true},
		{"sign out", func() { answer = api.Pair{}; s.SignOut("a") }, false},
		{"open", start(question), true},
		{"switch cloud", func() { answer = api.Pair{}; s.SwitchProvider("a", "onedrive") }, false},
		{"open", start(question), true},
		{"a refused switch", func() { answer = apiErr(409, api.CodeConflict); s.SwitchProvider("a", "onedrive") }, true},
		{"new key", func() { answer = api.Pair{}; s.SetProviderKey("a", "i", "s") }, false},
		{"other pair", func() { answer = question; s.LoginStart("b", api.LoginStartRequest{}) }, true},
	}
	for _, st := range steps {
		st.do()
		if got := Busy(s); got != st.busy {
			t.Fatalf("%s: Busy = %v, want %v", st.name, got, st.busy)
		}
	}
}

func TestSignInExpires(t *testing.T) {
	var answer any = api.LoginStep{State: "s1"}
	s := loginDaemon(t, &answer)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	if _, err := s.LoginStart("a", api.LoginStartRequest{}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(9 * time.Minute)
	if !Busy(s) {
		t.Fatal("expired after 9 minutes")
	}
	if _, err := s.LoginContinue("a", api.LoginContinueRequest{State: "s1"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(9 * time.Minute) // counted from the last step
	if !Busy(s) {
		t.Fatal("expired 9 minutes after the last step")
	}
	now = now.Add(2 * time.Minute)
	if Busy(s) {
		t.Fatal("still busy 11 minutes after the last step")
	}
}

// A late answer of a cancelled sign-in does not open it again.
func TestSignInCancelledWhileAsking(t *testing.T) {
	var answer any = api.LoginStep{State: "browser", Waiting: true}
	s := loginDaemon(t, &answer)
	late := s.openSignIn("a", true)
	s.closeSignIn("a")
	s.signInStep("a", late, true)
	if Busy(s) {
		t.Error("Busy after a cancel")
	}
}

// A call that only timed out may still run in the daemon.
func TestSignInStillOpenAfterTimeout(t *testing.T) {
	timedOut := &url.Error{Op: "Post", URL: "http://cloudferry", Err: context.DeadlineExceeded}
	if !stillOpen(api.LoginStep{}, timedOut, false) {
		t.Error("a timeout closed the sign-in")
	}
	if stillOpen(api.LoginStep{}, api.ErrNoDaemon, true) || stillOpen(api.LoginStep{}, errors.New("reset"), true) {
		t.Error("a lost daemon left the sign-in open")
	}
}
