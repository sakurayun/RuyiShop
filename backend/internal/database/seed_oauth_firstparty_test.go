package database

import (
	"slices"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

// NV-07：种入的公共客户端都是官方客户端，回调全是本机回环；合并时丢弃库里的非本机回调。
func TestSeededClientsFirstPartyLoopbackOnly(t *testing.T) {
	for _, spec := range seededPublicOAuthClients {
		if !service.IsFirstPartyClient(&model.OAuthClient{ClientID: spec.ClientID}) {
			t.Fatalf("%s not recognised as first-party", spec.ClientID)
		}
		for _, u := range spec.RedirectURIs {
			if err := service.ValidateRedirectURI(u, true); err != nil {
				t.Fatalf("%s seeded callback %q: %v", spec.ClientID, u, err)
			}
		}
	}
	stored := `["http://127.0.0.1:17915/oauth/callback","https://evil.example/cb","myapp://cb","http://localhost:9000/oauth/callback"]`
	got := loopbackRedirectsOnly(VtubeDeckOAuthClientID, unionCodes(stored, []string{"http://127.0.0.1:17915/oauth/callback"}))
	want := []string{"http://127.0.0.1:17915/oauth/callback", "http://localhost:9000/oauth/callback"}
	if !slices.Equal(got, want) {
		t.Fatalf("merged callbacks = %v, want %v", got, want)
	}
}
