package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestUpdateProfileInputIgnoresUsernameAndID(t *testing.T) {
	var in UpdateProfileInput
	err := json.Unmarshal([]byte(`{"username":"hacker","id":99,"nickname":"云儿","avatar":"/api/v1/files/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`), &in)
	if err != nil {
		t.Fatal(err)
	}
	if in.Nickname == nil || *in.Nickname != "云儿" {
		t.Fatalf("nickname: %+v", in.Nickname)
	}
	updates, err := normalizeProfileUpdate(in)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := updates["username"]; ok {
		t.Fatal("username must not be written")
	}
	if _, ok := updates["id"]; ok {
		t.Fatal("id must not be written")
	}
	if updates["nickname"] != "云儿" {
		t.Fatalf("nickname=%v", updates["nickname"])
	}
}

func TestNormalizeProfileUpdate(t *testing.T) {
	t.Run("trim nickname", func(t *testing.T) {
		u, err := normalizeProfileUpdate(UpdateProfileInput{Nickname: ptr("  云儿  ")})
		if err != nil {
			t.Fatal(err)
		}
		if u["nickname"] != "云儿" {
			t.Fatalf("got %v", u["nickname"])
		}
	})
	t.Run("empty nickname allowed", func(t *testing.T) {
		u, err := normalizeProfileUpdate(UpdateProfileInput{Nickname: ptr("   ")})
		if err != nil {
			t.Fatal(err)
		}
		if u["nickname"] != "" {
			t.Fatalf("got %v", u["nickname"])
		}
	})
	t.Run("nickname too long", func(t *testing.T) {
		_, err := normalizeProfileUpdate(UpdateProfileInput{Nickname: ptr(strings.Repeat("啊", 65))})
		if !errors.Is(err, ErrNicknameTooLong) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("64 runes ok", func(t *testing.T) {
		nick := strings.Repeat("啊", 64)
		u, err := normalizeProfileUpdate(UpdateProfileInput{Nickname: ptr(nick)})
		if err != nil {
			t.Fatal(err)
		}
		if u["nickname"] != nick {
			t.Fatal("expected 64-rune nickname")
		}
	})
	t.Run("omit fields", func(t *testing.T) {
		u, err := normalizeProfileUpdate(UpdateProfileInput{})
		if err != nil {
			t.Fatal(err)
		}
		if len(u) != 0 {
			t.Fatalf("got %v", u)
		}
	})
	t.Run("reject javascript avatar", func(t *testing.T) {
		_, err := normalizeProfileUpdate(UpdateProfileInput{Avatar: ptr("javascript:alert(1)")})
		if !errors.Is(err, ErrAvatarInvalid) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("reject data avatar", func(t *testing.T) {
		_, err := normalizeProfileUpdate(UpdateProfileInput{Avatar: ptr("data:image/png;base64,xx")})
		if !errors.Is(err, ErrAvatarInvalid) {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("allow https and file url", func(t *testing.T) {
		for _, av := range []string{
			"",
			"https://i0.hdslb.com/bfs/face/x.png",
			"/api/v1/files/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		} {
			u, err := normalizeProfileUpdate(UpdateProfileInput{Avatar: ptr(av)})
			if err != nil {
				t.Fatalf("%s: %v", av, err)
			}
			if u["avatar"] != av {
				t.Fatalf("%s stored as %v", av, u["avatar"])
			}
		}
	})
	t.Run("avatar too long", func(t *testing.T) {
		_, err := normalizeProfileUpdate(UpdateProfileInput{Avatar: ptr("https://x/" + strings.Repeat("a", 520))})
		if !errors.Is(err, ErrAvatarTooLong) {
			t.Fatalf("err=%v", err)
		}
	})
}
