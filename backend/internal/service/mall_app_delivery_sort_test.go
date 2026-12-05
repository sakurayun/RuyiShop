package service

import "testing"

// TestSortBuyerAppAssets 交付页按「平台 → 版本」两级分组，顺序由后端定死。
// 前端只按相邻相同项分桶、不自己比较版本号，所以这里的顺序是两端之间的契约。
func TestSortBuyerAppAssets(t *testing.T) {
	assets := []BuyerAppAsset{
		{ID: 1, ProductCode: "app", Version: "1.2.0", Target: "windows", Arch: "x86_64", Variant: "rtx40"},
		{ID: 2, ProductCode: "app", Version: "1.10.0", Target: "windows", Arch: "x86_64", Variant: ""},
		{ID: 3, ProductCode: "app", Version: "1.2.0", Target: "windows", Arch: "x86_64", Variant: ""},
		{ID: 4, ProductCode: "app", Version: "1.10.0", Target: "darwin", Arch: "aarch64", Variant: ""},
		{ID: 5, ProductCode: "aaa", Version: "0.1.0", Target: "windows", Arch: "x86_64", Variant: ""},
		{ID: 6, ProductCode: "app", Version: "1.10.0", Target: "windows", Arch: "x86_64", Variant: "rtx50"},
	}
	sortBuyerAppAssets(assets)

	got := make([]uint, len(assets))
	for i, a := range assets {
		got[i] = a.ID
	}
	// aaa 在前（商品码升序）；app 内 darwin-aarch64 先于 windows-x86_64（平台键升序）；
	// 同平台内 1.10.0 先于 1.2.0（语义版本倒序，不是字符串序）；同版本内空 variant 先于 rtx*。
	want := []uint{5, 4, 2, 6, 3, 1}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("顺序错误\n got=%v\nwant=%v", got, want)
		}
	}
}

// TestSortBuyerAppAssetsSemverNotLexical 1.10.0 必须排在 1.9.0 前面。
func TestSortBuyerAppAssetsSemverNotLexical(t *testing.T) {
	assets := []BuyerAppAsset{
		{ID: 1, Version: "1.9.0", Target: "linux", Arch: "x86_64"},
		{ID: 2, Version: "1.10.0", Target: "linux", Arch: "x86_64"},
		{ID: 3, Version: "v2.0.0", Target: "linux", Arch: "x86_64"},
	}
	sortBuyerAppAssets(assets)
	if assets[0].Version != "v2.0.0" || assets[1].Version != "1.10.0" || assets[2].Version != "1.9.0" {
		t.Fatalf("语义版本倒序失败: %v %v %v", assets[0].Version, assets[1].Version, assets[2].Version)
	}
}
