package service

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSignAppArtifactStableAndDistinct(t *testing.T) {
	secret := []byte("unit-test-secret-key-32bytes!!")
	a := signAppArtifact(secret, 12, 1700000000)
	b := signAppArtifact(secret, 12, 1700000000)
	if a == "" || a != b {
		t.Fatalf("stable sig %q %q", a, b)
	}
	c := signAppArtifact(secret, 12, 1700000001)
	if c == a {
		t.Fatal("expiry must change signature")
	}
	d := signAppArtifact(secret, 13, 1700000000)
	if d == a {
		t.Fatal("asset id must change signature")
	}
}

func TestAppArtifactTTL(t *testing.T) {
	if appArtifactTTL != time.Hour {
		t.Fatalf("ttl=%s", appArtifactTTL)
	}
}

func TestTauriUpdateResponseIsNakedJSON(t *testing.T) {
	raw, err := json.Marshal(TauriUpdateResponse{
		Version: "1.1.0", Notes: "n", PubDate: "2026-01-02T03:04:05Z",
		URL: "https://shop.test/api/v1/mall/apps/x/artifacts/1", Signature: "sig",
	})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["data"]; ok {
		t.Fatalf("wrapped: %s", raw)
	}
	if m["version"] != "1.1.0" || m["signature"] != "sig" || m["url"] == "" {
		t.Fatalf("shape=%s", raw)
	}
}
