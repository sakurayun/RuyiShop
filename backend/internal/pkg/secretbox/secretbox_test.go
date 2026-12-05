package secretbox

import (
	"bytes"
	"errors"
	"testing"
)

func TestSealOpen(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	sealed, err := Seal(key, "AKIA-secret", "storage.config")
	if err != nil || !IsSealed(sealed) {
		t.Fatalf("seal = %q %v", sealed, err)
	}
	if got, err := Open(key, sealed, "storage.config"); err != nil || got != "AKIA-secret" {
		t.Fatalf("open = %q %v", got, err)
	}
	if _, err := Open(key, sealed, "other"); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong aad err = %v", err)
	}
	if _, err := Open(bytes.Repeat([]byte{8}, 32), sealed, "storage.config"); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong key err = %v", err)
	}
	if v, err := Seal(key, "", "x"); v != "" || err != nil {
		t.Fatal("empty stays empty")
	}
	if _, err := Seal(nil, "x", "x"); !errors.Is(err, ErrNoKey) {
		t.Fatal("no key")
	}
}
