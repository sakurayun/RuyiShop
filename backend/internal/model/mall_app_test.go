package model

import "testing"

func TestAppPlatformValidators(t *testing.T) {
	if !AppTargetAllowed(AppTargetWindows) || AppTargetAllowed("macos") {
		t.Fatal("target")
	}
	if !AppArchAllowed(AppArchAArch64) || AppArchAllowed("arm64") {
		t.Fatal("arch")
	}
	if !AppAssetKindAllowed(AppAssetKindUpdater) || AppAssetKindAllowed("both") {
		t.Fatal("kind")
	}
	if AppPlatformKey("windows", "x86_64") != "windows-x86_64" {
		t.Fatal("platform key")
	}
}
