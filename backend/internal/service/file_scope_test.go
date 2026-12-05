package service

import (
	"sort"
	"testing"
)

// 店铺交付场景只有这四个；迁移用的列表与判定用的集合必须一致。商品图（mall）与问卷场景不按店铺归属。
func TestMerchantFileScenes(t *testing.T) {
	codes := MerchantFileSceneCodes()
	if !sort.StringsAreSorted(codes) || len(codes) != len(merchantFileScenes) {
		t.Fatalf("scene list %v out of sync with %v", codes, merchantFileScenes)
	}
	for _, c := range codes {
		if !MerchantScopedScene(c) {
			t.Fatalf("%s listed but not scoped", c)
		}
	}
	for _, c := range []string{"mall", "questionnaire-image", "questionnaire-attachment", "avatar", "image", "attachment"} {
		if MerchantScopedScene(c) {
			t.Fatalf("%s must not be merchant scoped", c)
		}
	}
	if merchantColumn("mall", 3) != nil || merchantColumn("mall-attachment", 0) != nil {
		t.Fatal("merchant_id recorded for an unscoped scene or without a merchant")
	}
	if got := merchantColumn("mall-application", 7); got == nil || *got != 7 {
		t.Fatalf("merchantColumn = %v, want 7", got)
	}
}
