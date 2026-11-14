package linux

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// The secret goes on stdin, never in argv; "not found", "unavailable" and a
// real error are different. No real secret-tool call is made.
func TestSecretToolMapping(t *testing.T) {
	var gotStdin string
	var gotArgs []string
	reply := struct {
		out, errOut string
		exit        int
		err         error
	}{}
	st := &SecretTool{Run: func(_ context.Context, stdin string, args ...string) (string, string, int, error) {
		gotStdin, gotArgs = stdin, args
		return reply.out, reply.errOut, reply.exit, reply.err
	}}
	ctx := context.Background()
	if err := st.Set(ctx, "rclone-config-key", "S3CRET"); err != nil {
		t.Fatal(err)
	}
	if gotStdin != "S3CRET" || strings.Contains(strings.Join(gotArgs, " "), "S3CRET") ||
		!strings.Contains(strings.Join(gotArgs, " "), "application cloudferry kind rclone-config-key") {
		t.Fatalf("stdin %q args %v", gotStdin, gotArgs)
	}
	reply.out = "S3CRET\n"
	if v, err := st.Get(ctx, "k"); err != nil || v != "S3CRET" {
		t.Fatalf("get %q %v", v, err)
	}
	reply.out, reply.exit = "", 1
	if _, err := st.Get(ctx, "k"); !errors.Is(err, platform.ErrSecretNotFound) {
		t.Fatalf("not found: %v", err)
	}
	reply.errOut = "secret-tool: Could not connect: No such file or directory"
	if _, err := st.Get(ctx, "k"); !errors.Is(err, platform.ErrSecretsUnavailable) {
		t.Fatalf("unavailable: %v", err)
	}
	reply.err = exec.ErrNotFound
	if _, err := st.Get(ctx, "k"); !errors.Is(err, platform.ErrSecretsUnavailable) {
		t.Fatalf("no binary: %v", err)
	}
	reply.err, reply.errOut, reply.exit = errors.New("boom"), "", 0
	if _, err := st.Get(ctx, "k"); err == nil || errors.Is(err, platform.ErrSecretsUnavailable) || errors.Is(err, platform.ErrSecretNotFound) {
		t.Fatalf("real error: %v", err)
	}
}
