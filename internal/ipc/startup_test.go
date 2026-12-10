package ipc

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

type startupFake struct {
	*fakeBackend
	on   bool
	fail error
}

func (f *startupFake) Startup() api.Startup { return api.Startup{StartAtLogin: f.on, Note: "n"} }
func (f *startupFake) SetStartup(on bool) (api.Startup, error) {
	if f.fail != nil {
		return api.Startup{}, f.fail
	}
	f.on = on
	return f.Startup(), nil
}

func TestStartupRoutes(t *testing.T) {
	f := &startupFake{fakeBackend: newFake(), on: true}
	call := func(b Backend, method, body string) (int, string) {
		w := httptest.NewRecorder()
		newHandler(b, time.Time{}).ServeHTTP(w, httptest.NewRequest(method, "/v1/startup", strings.NewReader(body)))
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	const on = `{"start_at_login":true,"enabled":false,"managed":false,"note":"n"}`
	if code, body := call(f, "GET", ""); code != http.StatusOK || body != on {
		t.Errorf("get: %d %s", code, body)
	}
	for _, bad := range []string{"", "{", "{}", `{"start_at_login":"no"}`} {
		if code, _ := call(f, "PUT", bad); code != http.StatusBadRequest || !f.on {
			t.Errorf("body %q: %d, on=%v", bad, code, f.on)
		}
	}
	if code, _ := call(f, "PUT", `{"start_at_login":false}`); code != http.StatusOK || f.on {
		t.Errorf("put: %d, on=%v", code, f.on)
	}
	f.fail = errors.New("disk full")
	if code, _ := call(f, "PUT", `{"start_at_login":true}`); code != http.StatusInternalServerError {
		t.Errorf("write failure: %d", code)
	}
	if code, _ := call(newFake(), "GET", ""); code != http.StatusNotImplemented {
		t.Errorf("without support: %d", code)
	}
}
