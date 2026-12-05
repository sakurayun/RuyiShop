package mailcode

import (
	"context"
	"errors"
	"testing"
)

func TestNormalize(t *testing.T) {
	for _, raw := range []string{"", "bad", "Name <a@example.com>", "a@example.com\r\nBcc: x@y.com", "a@localhost"} {
		if _, err := Normalize(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	got, err := Normalize(" Test@Example.COM ")
	if err != nil || got != "test@example.com" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestCode(t *testing.T) {
	for range 100 {
		code, err := Code()
		if err != nil || len(code) != 6 {
			t.Fatalf("invalid code: %v", err)
		}
		for _, c := range code {
			if c < '0' || c > '9' {
				t.Fatal("non-digit")
			}
		}
	}
}

func TestSendValidationAndCancellation(t *testing.T) {
	cfg := Config{Enabled: true, Host: "smtp.example.com", Port: 465, Username: "sender@example.com", From: "sender@example.com", Password: "test-only"}
	if !cfg.Configured() {
		t.Fatal("valid configuration rejected")
	}
	if err := cfg.Send(context.Background(), "invalid", "123456"); !errors.Is(err, ErrAddress) {
		t.Fatalf("recipient: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := cfg.Send(ctx, "user@example.com", "123456"); err == nil {
		t.Fatal("cancelled send succeeded")
	}
	for _, port := range []int{0, 587, -1} {
		changed := cfg
		changed.Port = port
		if changed.Configured() {
			t.Fatalf("unsupported port %d", port)
		}
	}
	cfg.Enabled = false
	if cfg.Configured() {
		t.Fatal("disabled SMTP reported available")
	}
}
