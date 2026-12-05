package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/hash"
	"github.com/pointshop/backend/internal/pkg/mailcode"
	rds "github.com/pointshop/backend/internal/redis"
	redisclient "github.com/redis/go-redis/v9"
)

// 仅使用显式提供的测试数据库和 Redis；不会连接生产库或投递真实邮件。
func TestEmailRegistrationIntegration(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("REDIS_TEST_ADDR unset; skipping integration test")
	}
	ctx := context.Background()
	previous := rds.Client
	client := redisclient.NewClient(&redisclient.Options{Addr: addr, Password: os.Getenv("REDIS_TEST_PASSWORD")})
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	rds.Client = client
	t.Cleanup(func() { rds.Client = previous; _ = client.Close() })
	svc.SetSMTP(mailcode.Config{Enabled: true, Host: "smtp.example.com", Port: 465, Username: "sender", Password: "test", From: "sender@example.com"})
	suffix := fmt.Sprint(time.Now().UnixNano())
	in := EmailRegisterInput{Email: "email_" + suffix + "@example.com", Username: "email_" + suffix, Password: "test-password", Code: "123456", AgreeTerms: true}
	// 已初始化的商城才能创建普通邮箱账号。
	seed := model.User{Username: "seed_" + suffix, Email: "seed_" + suffix + "@example.com", PasswordHash: "unused", Status: model.UserStatusActive}
	if err := svc.db.Create(&seed).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		svc.db.Unscoped().Where("username IN ?", []string{seed.Username, in.Username}).Delete(&model.User{})
		client.Del(ctx, emailKey(in.Email), emailKey(in.Email)+":cooldown")
	})
	plant := func() {
		t.Helper()
		if err := rds.PutEphemeral(ctx, emailKey(in.Email), in.Code, emailTTL); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.RegisterEmail(ctx, in); !errors.Is(err, ErrEmailCode) {
		t.Fatalf("missing code: %v", err)
	}
	plant()
	wrong := in
	wrong.Code = "000000"
	if err := svc.RegisterEmail(ctx, wrong); !errors.Is(err, ErrEmailCode) {
		t.Fatalf("wrong code: %v", err)
	}
	if err := svc.RegisterEmail(ctx, in); err != nil {
		t.Fatal(err)
	}
	if n, err := client.Exists(ctx, emailKey(in.Email)).Result(); err != nil || n != 0 {
		t.Fatalf("successful code was not consumed: %v", err)
	}
	if err := svc.RegisterEmail(ctx, in); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("duplicate: %v", err)
	}
	for _, native := range []bool{false, true} {
		user, err := svc.AuthenticatePassword(ctx, in.Email, in.Password, native)
		if err != nil || user == nil || user.ProfileIncomplete() {
			t.Fatalf("email login native=%v: %v", native, err)
		}
	}
	if _, err := svc.AuthenticatePassword(ctx, in.Email, "wrong-password", false); !errors.Is(err, ErrLoginInvalid) {
		t.Fatalf("wrong password: %v", err)
	}
}

func TestEmailLoginPreservesLegacyUsername(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	suffix := fmt.Sprint(time.Now().UnixNano())
	hp, err := hash.Password("legacy-password")
	if err != nil {
		t.Fatal(err)
	}
	u := model.User{Username: "old_" + suffix + "@example.com", Email: "other_" + suffix + "@example.com", PasswordHash: hp, PasswordSet: true, Status: model.UserStatusActive}
	if err := svc.db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.db.Unscoped().Delete(&u) })
	for _, account := range []string{u.Username, strings.ToUpper(u.Email)} {
		got, err := svc.AuthenticatePassword(context.Background(), account, "legacy-password", false)
		if err != nil || got == nil || got.ID != u.ID {
			t.Fatalf("lookup failed: %v", err)
		}
	}
}

func TestEmailCodeAtomicConsumption(t *testing.T) {
	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("REDIS_TEST_ADDR unset")
	}
	client := redisclient.NewClient(&redisclient.Options{Addr: addr, Password: os.Getenv("REDIS_TEST_PASSWORD")})
	defer client.Close()
	ctx := context.Background()
	key := emailKey(fmt.Sprint(time.Now().UnixNano()) + "@example.com")
	defer client.Del(ctx, key)
	if err := client.Set(ctx, key, "123456", emailTTL).Err(); err != nil {
		t.Fatal(err)
	}
	if n, err := client.Eval(ctx, consumeEmailCodeScript, []string{key}, "000000").Int64(); err != nil || n != 0 {
		t.Fatalf("wrong code: %v", err)
	}
	var wg sync.WaitGroup
	results := make(chan int64, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := client.Eval(ctx, consumeEmailCodeScript, []string{key}, "123456").Int64()
			if err != nil {
				t.Error(err)
			}
			results <- n
		}()
	}
	wg.Wait()
	close(results)
	var total int64
	for n := range results {
		total += n
	}
	if total != 1 {
		t.Fatalf("expected exactly one successful consume, got %d", total)
	}
}
