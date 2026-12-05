package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/pkg/mailcode"
)

func TestEmailRegisterValidation(t *testing.T) {
	valid := EmailRegisterInput{Email: " Test@Example.COM ", Code: " 123456 ", Username: " owl_test ", Password: "test-password", AgreeTerms: true}
	normalized := valid
	if err := validateEmailRegister(&normalized); err != nil {
		t.Fatal(err)
	}
	if normalized.Email != "test@example.com" || normalized.Username != "owl_test" || normalized.Code != "123456" {
		t.Fatal("normalization failed")
	}
	cases := []struct {
		name   string
		change func(*EmailRegisterInput)
	}{
		{"invalid email", func(v *EmailRegisterInput) { v.Email = "bad" }},
		{"terms", func(v *EmailRegisterInput) { v.AgreeTerms = false }},
		{"short username", func(v *EmailRegisterInput) { v.Username = "ab" }},
		{"phone username", func(v *EmailRegisterInput) { v.Username = "13800138000" }},
		{"short password", func(v *EmailRegisterInput) { v.Password = "12345" }},
		{"bcrypt limit", func(v *EmailRegisterInput) { v.Password = strings.Repeat("密", 25) }},
		{"code length", func(v *EmailRegisterInput) { v.Code = "12345" }},
		{"code characters", func(v *EmailRegisterInput) { v.Code = "12345a" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := valid
			tc.change(&v)
			if validateEmailRegister(&v) == nil {
				t.Fatal("invalid input accepted")
			}
		})
	}
}

func TestEmailRegistrationDisabled(t *testing.T) {
	svc := NewAuth(nil, nil)
	if svc.EmailEnabled() {
		t.Fatal("enabled without config")
	}
	if err := svc.SendEmailCode(context.Background(), "test@example.com"); !errors.Is(err, ErrEmailUnavailable) {
		t.Fatalf("%v", err)
	}
	in := EmailRegisterInput{Email: "test@example.com", Code: "123456", Username: "owl_test", Password: "test-password", AgreeTerms: true}
	if err := svc.RegisterEmail(context.Background(), in); !errors.Is(err, ErrEmailUnavailable) {
		t.Fatalf("%v", err)
	}
	svc.SetSMTP(mailcode.Config{Enabled: true, Host: "smtp.example.com", Port: 465, Username: "sender", Password: "test", From: "sender@example.com"})
	if !svc.EmailEnabled() {
		t.Fatal("valid config disabled")
	}
}

func TestEmailKeyDoesNotExposeAddress(t *testing.T) {
	if strings.Contains(emailKey("a@example.com"), "@") {
		t.Fatal("raw email in key")
	}
	if emailKey("a@example.com") == emailKey("b@example.com") {
		t.Fatal("keys collide")
	}
}
