package windows

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// randomName is a name of this test run only.
func randomName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "test-" + hex.EncodeToString(b)
}

func TestCredentialStructSize(t *testing.T) {
	if got := unsafe.Sizeof(credential{}); got != 80 {
		t.Fatalf("CREDENTIALW is %d bytes, want 80", got)
	}
}

func TestCredentials(t *testing.T) {
	ctx := context.Background()
	store, name := Credentials{}, randomName(t)
	t.Cleanup(func() { _ = store.Delete(ctx, name) })
	if _, err := store.Get(ctx, name); !errors.Is(err, platform.ErrSecretNotFound) {
		t.Fatalf("Get of a missing secret: %v", err)
	}
	for _, v := range []string{"first+value/=", "second, with ümlaut €", strings.Repeat("k", 2560)} {
		if err := store.Set(ctx, name, v); err != nil {
			t.Fatal(err)
		}
		if got, err := store.Get(ctx, name); err != nil || got != v {
			t.Fatalf("Get after Set: %d bytes, %v; want %d bytes", len(got), err, len(v))
		}
	}
	// Generic, and for this PC only: it never roams with the profile.
	c, err := readCredential(name)
	if err != nil {
		t.Fatal(err)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(c)))
	if c.Type != 1 || c.Persist != 2 || windows.UTF16PtrToString(c.TargetName) != "CloudFerry/"+name {
		t.Fatalf("type %d, persist %d, target %q", c.Type, c.Persist, windows.UTF16PtrToString(c.TargetName))
	}

	for range 2 { // a missing secret is not an error
		if err := store.Delete(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Get(ctx, name); !errors.Is(err, platform.ErrSecretNotFound) {
		t.Fatalf("Get after Delete: %v", err)
	}
}

func TestCredentialsRefuse(t *testing.T) {
	ctx := context.Background()
	store, name := Credentials{}, randomName(t)
	t.Cleanup(func() { _ = store.Delete(ctx, name) })
	long := strings.Repeat("s", 2561)
	err := store.Set(ctx, name, long)
	if err == nil || strings.Contains(err.Error(), "sss") {
		t.Fatalf("Set of 2561 bytes: %v", err)
	}
	if err := store.Set(ctx, name, ""); err == nil {
		t.Fatal("an empty secret was stored")
	}
	if _, err := store.Get(ctx, name); !errors.Is(err, platform.ErrSecretNotFound) {
		t.Fatalf("a refused Set stored something: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.Get(cancelled, name); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get with a cancelled context: %v", err)
	}
}

// Only "not found" means missing: a wrong "missing" sets the sign-in aside.
func TestCredentialErrors(t *testing.T) {
	for _, c := range []struct {
		err                   error
		notFound, unavailable bool
	}{
		{windows.ERROR_NOT_FOUND, true, false},
		{windows.ERROR_NO_SUCH_LOGON_SESSION, false, true},
		{windows.ERROR_ACCESS_DENIED, false, false},
		{windows.ERROR_INVALID_PARAMETER, false, false},
	} {
		got := credError("read", c.err)
		if errors.Is(got, platform.ErrSecretNotFound) != c.notFound || errors.Is(got, platform.ErrSecretsUnavailable) != c.unavailable {
			t.Errorf("%v became %v", c.err, got)
		}
		if strings.Contains(got.Error(), "keyring") || strings.Contains(got.Error(), "secret service") {
			t.Errorf("Linux words on Windows: %v", got)
		}
	}
}

// prefixed keeps even the probe of CheckKey away from the names CloudFerry uses.
type prefixed struct {
	platform.Secrets
	prefix string
}

func (p prefixed) Get(ctx context.Context, n string) (string, error) {
	return p.Secrets.Get(ctx, p.prefix+n)
}
func (p prefixed) Set(ctx context.Context, n, v string) error {
	return p.Secrets.Set(ctx, p.prefix+n, v)
}

func TestCredentialsCheckKey(t *testing.T) {
	ctx := context.Background()
	store := prefixed{Credentials{}, randomName(t) + "-"}
	t.Cleanup(func() {
		for _, n := range []string{"key", "keyring-probe"} {
			_ = store.Secrets.Delete(ctx, store.prefix+n)
		}
	})
	if st := rclonecmd.CheckKey(ctx, store, "key"); st != rclonecmd.KeyMissing {
		t.Fatalf("no key: state %d", st)
	}
	if err := store.Set(ctx, "key", "v"); err != nil {
		t.Fatal(err)
	}
	if st := rclonecmd.CheckKey(ctx, store, "key"); st != rclonecmd.KeyOK {
		t.Fatalf("stored key: state %d", st)
	}
}
