package secrets

import (
	"errors"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestKeyringAndFallback(t *testing.T) {
	keyring.MockInit()
	k := Keyring{}
	if _, err := k.Get("account:a"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := k.Set("account:a", "s3cret"); err != nil {
		t.Fatal(err)
	}
	if s, _ := k.Get("account:a"); s != "s3cret" {
		t.Fatal(s)
	}
	t.Setenv("SHOCKBRIDGE_SECRET_ACCOUNT_B_2", "from-env")
	f := Fallback{Primary: k}
	if s, err := f.Get("account:b-2"); err != nil || s != "from-env" {
		t.Fatal(s, err)
	}
	if Mask("abcdef1234") != "...1234" || Mask("ab") != "..." {
		t.Fatal("mask")
	}
}
