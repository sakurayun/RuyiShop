package database

import (
	"slices"
	"testing"
)

func TestSeededVtubeDeckClient(t *testing.T) {
	var spec *seededPublicOAuthClient
	for i := range seededPublicOAuthClients {
		if seededPublicOAuthClients[i].ClientID == VtubeDeckOAuthClientID {
			spec = &seededPublicOAuthClients[i]
			break
		}
	}
	if spec == nil {
		t.Fatal("psc_vtubedeck missing from seededPublicOAuthClients")
	}
	if spec.ClientID != "psc_vtubedeck" {
		t.Fatalf("client_id %q", spec.ClientID)
	}
	if len(spec.RedirectURIs) != 1 || spec.RedirectURIs[0] != "http://127.0.0.1:18653/auth/callback" {
		t.Fatalf("redirect %v", spec.RedirectURIs)
	}
	want := []string{"profile", "mall:shop", "mall:files"}
	if !slices.Equal(spec.ScopeCodes, want) {
		t.Fatalf("preset scopes %v, want %v", spec.ScopeCodes, want)
	}
}

func TestDefaultOAuthScopesIncludeMallShopAndFiles(t *testing.T) {
	foundShop, foundFiles, foundLicense := false, false, false
	for _, s := range defaultOAuthScopes {
		switch s.Code {
		case "mall:product:read", "mall:order:read":
			t.Fatalf("RBAC %s must not be registered as a personal OAuth scope", s.Code)
		case "mall:shop":
			foundShop = true
			if s.Name != "商品" {
				t.Fatalf("mall:shop name %q", s.Name)
			}
			if s.GroupName != "个人数据" {
				t.Fatalf("mall:shop group %q", s.GroupName)
			}
		case "mall:files":
			foundFiles = true
			if s.Name != "商品文件" {
				t.Fatalf("mall:files name %q", s.Name)
			}
			if s.GroupName != "个人数据" {
				t.Fatalf("mall:files group %q", s.GroupName)
			}
		case "mall:app-license":
			foundLicense = true
			if s.Name != "应用授权期限" {
				t.Fatalf("mall:app-license name %q", s.Name)
			}
			if s.GroupName != "个人数据" {
				t.Fatalf("mall:app-license group %q", s.GroupName)
			}
		}
	}
	if !foundShop {
		t.Fatal("mall:shop missing from defaultOAuthScopes")
	}
	if !foundFiles {
		t.Fatal("mall:files missing from defaultOAuthScopes")
	}
	if !foundLicense {
		t.Fatal("mall:app-license missing from defaultOAuthScopes")
	}
}

// 种子合并：库里已有的 scope 在前、缺的补在后，去重；已移除的 owl:sync 不再种入；profile:write 仍是个人数据 scope。
func TestSeedClientMergeAndScopes(t *testing.T) {
	got := unionCodes(`["profile","mall:app-license","custom:admin"]`, []string{"profile", "mall:shop", "mall:files"})
	want := []string{"profile", "mall:app-license", "custom:admin", "mall:shop", "mall:files"}
	if !slices.Equal(got, want) {
		t.Fatalf("union = %v, want %v", got, want)
	}
	if u := unionCodes(`not json`, []string{"a", "a", ""}); len(u) != 1 || u[0] != "a" {
		t.Fatalf("union with bad stored json = %v", u)
	}
	for _, s := range defaultOAuthScopes {
		if s.Code == "owl:sync" {
			t.Fatal("owl:sync must not be seeded any more")
		}
	}
	if !slices.Contains(removedOAuthScopeCodes, "owl:sync") {
		t.Fatal("owl:sync should be pruned from existing databases")
	}
	found := false
	for _, s := range defaultOAuthScopes {
		found = found || s.Code == "profile:write"
	}
	if !found {
		t.Fatal("profile:write scope not seeded")
	}
	for _, c := range seededPublicOAuthClients {
		if c.ClientID == "psc_owl_filter" {
			t.Fatalf("%s must not be seeded any more", c.ClientID)
		}
	}
}
