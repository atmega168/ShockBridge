// Package secrets keeps account API keys in the system keyring
// (Windows Credential Manager, macOS Keychain, Linux Secret Service).
package secrets

import (
	"errors"
	"os"
	"strings"

	"github.com/zalando/go-keyring"
)

// Service is the keyring service name all entries live under.
const Service = "ShockBridge"

// ErrNotFound is returned when an entry has no secret.
var ErrNotFound = errors.New("secret not found")

// Store reads and writes secrets by entry name, such as "account:home".
type Store interface {
	Get(entry string) (string, error)
	Set(entry, secret string) error
	Delete(entry string) error
}

// Keyring is the system keyring.
type Keyring struct{}

func (Keyring) Get(entry string) (string, error) {
	s, err := keyring.Get(Service, entry)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	return s, err
}

func (Keyring) Set(entry, secret string) error { return keyring.Set(Service, entry, secret) }

func (Keyring) Delete(entry string) error {
	err := keyring.Delete(Service, entry)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// EnvName is the environment variable Env reads for an entry:
// "account:home" -> SHOCKBRIDGE_SECRET_ACCOUNT_HOME.
func EnvName(entry string) string {
	var b strings.Builder
	b.WriteString("SHOCKBRIDGE_SECRET_")
	for _, r := range strings.ToUpper(entry) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// Fallback reads from the keyring first, then from the environment, for
// headless machines without a keyring. Writes go to the keyring only.
type Fallback struct{ Primary Store }

func (f Fallback) Get(entry string) (string, error) {
	s, err := f.Primary.Get(entry)
	if err == nil {
		return s, nil
	}
	if v, ok := os.LookupEnv(EnvName(entry)); ok && v != "" {
		return v, nil
	}
	return "", err
}

func (f Fallback) Set(entry, secret string) error { return f.Primary.Set(entry, secret) }
func (f Fallback) Delete(entry string) error      { return f.Primary.Delete(entry) }

// Mask shows only the last four characters, for display.
func Mask(s string) string {
	if len(s) <= 4 {
		return "..."
	}
	return "..." + s[len(s)-4:]
}
