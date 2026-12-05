package dypns

import (
	"context"
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/config"
)

func TestNewDisabledWhenIncomplete(t *testing.T) {
	c := New(config.Dypns{})
	if c.Configured() {
		t.Fatal("incomplete config must not be configured")
	}
	if err := c.Send(context.Background(), "13800138000", "login", "100001"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err=%v", err)
	}
	ok, err := c.Check(context.Background(), "13800138000", "login", "123456")
	if ok || !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestFakeSceneIsolation(t *testing.T) {
	f := NewFake()
	f.Plant("13800138000", "login", "111111")
	f.Plant("13800138000", "bind", "222222")
	ok, err := f.Check(context.Background(), "13800138000", "login", "222222")
	if err != nil || ok {
		t.Fatalf("login must not accept bind code: ok=%v err=%v", ok, err)
	}
	ok, err = f.Check(context.Background(), "13800138000", "bind", "222222")
	if err != nil || !ok {
		t.Fatalf("bind code: ok=%v err=%v", ok, err)
	}
	ok, err = f.Check(context.Background(), "13800138000", "bind", "")
	if err != nil || ok {
		t.Fatalf("empty code must not pass: ok=%v err=%v", ok, err)
	}
	if !f.Configured() {
		t.Fatal("fake must be configured")
	}
}
