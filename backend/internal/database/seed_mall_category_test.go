package database

import "testing"

func TestReservedDeckPluginCategoryCodeMatchesService(t *testing.T) {
	if ReservedDeckPluginCategoryCode != "deck_plugin" {
		t.Fatalf("code=%q", ReservedDeckPluginCategoryCode)
	}
}

func TestIsReservedCategoryCode(t *testing.T) {
	if !IsReservedCategoryCode("deck_plugin") || !IsReservedCategoryCode("application") {
		t.Fatal("reserved codes should be reserved")
	}
	if IsReservedCategoryCode("other") || IsReservedCategoryCode("games") || IsReservedCategoryCode("owl-filter") {
		t.Fatal("unrelated code should not be reserved")
	}
}

func TestReservedApplicationCategoryCode(t *testing.T) {
	if ReservedApplicationCategoryCode != "application" {
		t.Fatalf("code=%q", ReservedApplicationCategoryCode)
	}
}
