package windows

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// Calls golang.org/x/sys/windows does not have (wincred.h).
var (
	advapi32       = windows.NewLazySystemDLL("advapi32.dll")
	procCredRead   = advapi32.NewProc("CredReadW")
	procCredWrite  = advapi32.NewProc("CredWriteW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
)

const (
	credTypeGeneric = 1
	// Kept for this user on this PC: it never roams to another one.
	credPersistLocalMachine = 2
	credMaxBlob             = 5 * 512 // CRED_MAX_CREDENTIAL_BLOB_SIZE
)

// credential is CREDENTIALW.
type credential struct {
	Flags, Type         uint32
	TargetName, Comment *uint16
	LastWritten         windows.Filetime
	BlobSize            uint32
	Blob                *byte
	Persist, Attributes uint32
	AttributeList       uintptr
	TargetAlias, User   *uint16
}

// Credentials is platform.Secrets on Windows Credential Manager: one generic
// credential "CloudFerry/<name>" per secret.
type Credentials struct{}

var _ platform.Secrets = Credentials{}

type unavailableError struct{ err error }

func (e unavailableError) Error() string {
	return "Windows Credential Manager cannot be used here: " + e.err.Error()
}

func (e unavailableError) Unwrap() []error { return []error{platform.ErrSecretsUnavailable, e.err} }

// credError turns a failed call into an error of platform.Secrets. Only
// ERROR_NOT_FOUND means that there is no such secret.
func credError(what string, err error) error {
	switch {
	case errors.Is(err, windows.ERROR_NOT_FOUND):
		return platform.ErrSecretNotFound
	case errors.Is(err, windows.ERROR_NO_SUCH_LOGON_SESSION): // for example a network sign-in
		return unavailableError{err}
	}
	return fmt.Errorf("Windows Credential Manager: %s failed: %w", what, err)
}

func target(ctx context.Context, name string) (*uint16, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return windows.UTF16PtrFromString("CloudFerry/" + name)
}

// readCredential returns the stored credential; the caller frees it.
func readCredential(name string) (*credential, error) {
	t, err := windows.UTF16PtrFromString("CloudFerry/" + name)
	if err != nil {
		return nil, err
	}
	var c *credential
	if r, _, err := procCredRead.Call(uintptr(unsafe.Pointer(t)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&c))); r == 0 {
		return nil, credError("read", err)
	}
	return c, nil
}

// Get implements platform.Secrets.
func (Credentials) Get(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	c, err := readCredential(name)
	if err != nil {
		return "", err
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(c)))
	if c.BlobSize == 0 {
		return "", platform.ErrSecretNotFound // as on Linux
	}
	return string(unsafe.Slice(c.Blob, c.BlobSize)), nil
}

// Set implements platform.Secrets.
func (Credentials) Set(ctx context.Context, name, value string) error {
	if value == "" {
		return errors.New("refusing to store an empty secret")
	}
	if len(value) > credMaxBlob {
		return fmt.Errorf("the secret is %d bytes long, Windows Credential Manager holds at most %d", len(value), credMaxBlob)
	}
	t, err := target(ctx, name)
	if err != nil {
		return err
	}
	blob := []byte(value)
	c := credential{Type: credTypeGeneric, TargetName: t, BlobSize: uint32(len(blob)), Blob: &blob[0], Persist: credPersistLocalMachine}
	if r, _, err := procCredWrite.Call(uintptr(unsafe.Pointer(&c)), 0); r == 0 {
		return credError("write", err)
	}
	return nil
}

// Delete implements platform.Secrets.
func (Credentials) Delete(ctx context.Context, name string) error {
	t, err := target(ctx, name)
	if err != nil {
		return err
	}
	r, _, err := procCredDelete.Call(uintptr(unsafe.Pointer(t)), credTypeGeneric, 0)
	if r != 0 || errors.Is(err, windows.ERROR_NOT_FOUND) {
		return nil
	}
	return credError("delete", err)
}
