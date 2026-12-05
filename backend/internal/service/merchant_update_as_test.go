package service

import (
	"context"
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 店铺成员改店铺资料时不能顺带启停店铺；回传原值不算改；超管可以。
func TestMerchantUpdateAsEnabledSuperOnly(t *testing.T) {
	_, db, super, merchantUser, _ := newListingReviewTest(t)
	var m model.Merchant
	if err := db.Joins("JOIN merchant_members mm ON mm.merchant_id = merchants.id").
		Where("mm.user_id = ?", merchantUser).First(&m).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewMallMerchant(db)
	off, on := false, true

	if _, err := svc.UpdateAs(context.Background(), merchantUser, m.ID, MerchantInput{Name: "改名", IsEnabled: &off}); !errors.Is(err, ErrMerchantEnabledSuperOnly) {
		t.Fatalf("merchant disabling = %v", err)
	}
	row, err := svc.UpdateAs(context.Background(), merchantUser, m.ID, MerchantInput{Name: "改名", IsEnabled: &on})
	if err != nil || row.Name != "改名" || !row.IsEnabled {
		t.Fatalf("same value is ignored: %+v %v", row, err)
	}
	if row, err = svc.UpdateAs(context.Background(), super, m.ID, MerchantInput{Name: "改名", IsEnabled: &off}); err != nil || row.IsEnabled {
		t.Fatalf("super disables = %+v %v", row, err)
	}
	// 已被停用的店铺不能自己重新开张。
	if _, err := svc.UpdateAs(context.Background(), merchantUser, m.ID, MerchantInput{Name: "改名", IsEnabled: &on}); !errors.Is(err, ErrMerchantEnabledSuperOnly) {
		t.Fatalf("merchant re-enabling = %v", err)
	}
	if err := db.First(&m, m.ID).Error; err != nil || m.IsEnabled {
		t.Fatalf("still disabled: %+v", m)
	}
}
