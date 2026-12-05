package service

import (
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

func TestCheckOAuthFileRead(t *testing.T) {
	paid := &model.FileScene{Code: "mall-virtual-gift", Visibility: model.SceneVisibilityRole}
	att := &model.FileScene{Code: "mall-attachment", Visibility: model.SceneVisibilityRole}
	app := &model.FileScene{Code: "mall-application", Visibility: model.SceneVisibilityRole}
	cover := &model.FileScene{Code: "mall-product", Visibility: model.SceneVisibilityAuthenticated}
	pub := &model.FileScene{Code: "public-asset", Visibility: model.SceneVisibilityPublic}

	if err := CheckOAuthFileRead(paid, []string{"mall:files"}); !errors.Is(err, ErrOAuthUseMallChannel) {
		t.Fatalf("virtual gift raw /files: %v", err)
	}
	if err := CheckOAuthFileRead(att, []string{"mall:files"}); !errors.Is(err, ErrOAuthUseMallChannel) {
		t.Fatalf("attachment raw /files: %v", err)
	}
	if err := CheckOAuthFileRead(app, []string{"mall:files"}); !errors.Is(err, ErrOAuthUseMallChannel) {
		t.Fatalf("application raw /files: %v", err)
	}
	if err := CheckOAuthFileRead(cover, []string{"profile"}); !errors.Is(err, ErrOAuthFileScope) {
		t.Fatalf("cover without mall scope: %v", err)
	}
	if err := CheckOAuthFileRead(cover, []string{"mall:shop"}); err != nil {
		t.Fatalf("cover with mall:shop: %v", err)
	}
	if err := CheckOAuthFileRead(cover, []string{"mall:files"}); err != nil {
		t.Fatalf("cover with mall:files: %v", err)
	}
	if err := CheckOAuthFileRead(cover, []string{"mall:app-license"}); !errors.Is(err, ErrOAuthFileScope) {
		t.Fatalf("mall:app-license must not open cover /files: %v", err)
	}
	if err := CheckOAuthFileRead(app, []string{"mall:app-license"}); !errors.Is(err, ErrOAuthUseMallChannel) {
		t.Fatalf("mall:app-license must not open application /files: %v", err)
	}
	if err := CheckOAuthFileRead(pub, []string{"profile"}); err != nil {
		t.Fatalf("public scene: %v", err)
	}

	// Buyer desktop scopes are personal. RBAC mall:product:read / mall:order:read
	// must not punch the raw /files channel for paid delivery (C2).
	rbac := []string{"mall:product:read", "mall:order:read", "mall:files"}
	if err := CheckOAuthFileRead(paid, rbac); !errors.Is(err, ErrOAuthUseMallChannel) {
		t.Fatalf("virtual gift with RBAC scopes: %v", err)
	}
	if err := CheckOAuthFileRead(att, rbac); !errors.Is(err, ErrOAuthUseMallChannel) {
		t.Fatalf("attachment with RBAC scopes: %v", err)
	}
	if err := CheckOAuthFileRead(app, rbac); !errors.Is(err, ErrOAuthUseMallChannel) {
		t.Fatalf("application with RBAC scopes: %v", err)
	}
}
