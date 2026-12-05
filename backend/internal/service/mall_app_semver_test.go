package service

import "testing"

func TestCompareSemver(t *testing.T) {
	if CompareSemver("1.2.0", "1.2.0") != 0 {
		t.Fatal("eq")
	}
	if CompareSemver("v1.2.1", "1.2.0") <= 0 {
		t.Fatal("newer")
	}
	if CompareSemver("1.1.9", "1.2.0") >= 0 {
		t.Fatal("older")
	}
	if CompareSemver("1.2", "1.2.0") != 0 {
		t.Fatal("missing patch")
	}
	if CompareSemver("2.0.0-beta", "1.9.9") <= 0 {
		t.Fatal("pre suffix ignored on last numeric")
	}
}

func TestSemverLooksValid(t *testing.T) {
	if !semverLooksValid("1.0.0") || !semverLooksValid("v0.1.0") {
		t.Fatal("valid")
	}
	if semverLooksValid("") || semverLooksValid("v") || semverLooksValid("abc") {
		t.Fatal("invalid")
	}
}
