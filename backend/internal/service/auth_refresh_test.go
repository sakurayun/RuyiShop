package service

import (
	"context"
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
)

// 刷新令牌：令牌本身失效（用户不存在 / 停用）是「登录失效」；数据库临时出错是 ErrRefreshUnavailable（503），
// 前端据此保留登录状态，不把用户登出。
func TestRefreshDistinguishesInvalidFromUnavailable(t *testing.T) {
	db := newSchemaTestDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	jm := jwt.New(config.JWT{Secret: "refresh-test-secret", AccessTTLMin: 15, RefreshTTLHour: 24})
	ctx := context.Background()
	u := model.User{Username: "refresh-tester", Email: "refresh-tester@test.local", Status: model.UserStatusActive}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	pair, err := jm.Issue(u.ID, u.Username, u.TokenVersion)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewAuth(db, jm)

	next, err := svc.Refresh(ctx, pair.RefreshToken)
	if err != nil || next.AccessToken == "" {
		t.Fatalf("refresh = %v", err)
	}
	ghost, _ := jm.Issue(u.ID+999, "ghost", 0)
	if _, err := svc.Refresh(ctx, ghost.RefreshToken); err == nil || errors.Is(err, ErrRefreshUnavailable) {
		t.Fatalf("unknown user should be an invalid token, got %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close() // 模拟数据库连不上
	if _, err := svc.Refresh(ctx, next.RefreshToken); !errors.Is(err, ErrRefreshUnavailable) {
		t.Fatalf("database outage should be ErrRefreshUnavailable, got %v", err)
	}
}
