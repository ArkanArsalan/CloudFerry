package platform

import (
	"context"
	"errors"
)

// Secret service errors. A caller tells them apart with errors.Is.
var (
	// ErrSecretNotFound means the store works and holds no secret of that name.
	ErrSecretNotFound = errors.New("secret not found")
	// ErrSecretsUnavailable means there is no usable credential store: no
	// secret service, the keyring is locked, or the OS has no implementation.
	// It is not a failure of the secret itself.
	ErrSecretsUnavailable = errors.New("no usable credential store (secret service missing or keyring locked)")
)

// Secrets is the OS credential store (the Secret Service on Linux). A secret
// is addressed by a short name; its value goes in and out as text and is
// never put on a command line.
type Secrets interface {
	// Get returns the value, ErrSecretNotFound, ErrSecretsUnavailable or another error.
	Get(ctx context.Context, name string) (string, error)
	// Set stores or replaces the value.
	Set(ctx context.Context, name, value string) error
	// Delete removes the secret; a missing secret is not an error.
	Delete(ctx context.Context, name string) error
}

type unsupportedSecrets struct{}

func (unsupportedSecrets) Get(context.Context, string) (string, error) {
	return "", errors.Join(ErrSecretsUnavailable, ErrUnsupported)
}
func (unsupportedSecrets) Set(context.Context, string, string) error {
	return errors.Join(ErrSecretsUnavailable, ErrUnsupported)
}
func (unsupportedSecrets) Delete(context.Context, string) error {
	return errors.Join(ErrSecretsUnavailable, ErrUnsupported)
}
