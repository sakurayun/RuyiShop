package vtdplugin

import "testing"

func TestSignRoundTrip(t *testing.T) {
	secret := []byte("test-secret-32-bytes-pad-pad-pad")
	sig := Sign(secret, "com.example.hello", "1.2.0", "d41d8cd98f00b204e9800998ecf8427e")
	if len(sig) != 64 {
		t.Fatalf("hex length=%d", len(sig))
	}
	if !Verify(secret, "com.example.hello", "1.2.0", "d41d8cd98f00b204e9800998ecf8427e", sig) {
		t.Fatal("verify failed")
	}
	if Verify(secret, "com.example.hello", "1.2.1", "d41d8cd98f00b204e9800998ecf8427e", sig) {
		t.Fatal("version mismatch should fail")
	}
}

func TestPluginIDMD5Stable(t *testing.T) {
	a := PluginIDMD5("com.vtubedeck.hello")
	b := PluginIDMD5("com.vtubedeck.hello")
	if a != b || len(a) != 32 {
		t.Fatalf("md5=%s", a)
	}
	if PluginIDMD5("com.other") == a {
		t.Fatal("different ids must not collide in this fixture")
	}
}

func TestParseManifest(t *testing.T) {
	m, err := ParseManifest([]byte(`{"apiVersion":1,"id":"com.example.hello","name":"Hi","version":"1.0.0","icon":"icon.png"}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "com.example.hello" || m.Version != "1.0.0" || m.Icon != "icon.png" {
		t.Fatalf("%+v", m)
	}
	m2, err := ParseManifest([]byte(`{"apiVersion":1,"id":"com.example.hello","name":"Hi","version":"1.0.0","icon":"icon.png","defaultCover":"cover.webp","covers":["cover.webp"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if m2.DefaultCover != "cover.webp" || len(m2.Covers) != 1 || m2.Covers[0] != "cover.webp" {
		t.Fatalf("%+v", m2)
	}
	if _, err := ParseManifest([]byte(`{"apiVersion":1,"id":"com.example.hello","name":"Hi","version":"1.0.0"}`)); err == nil {
		t.Fatal("missing icon should fail")
	}
	if _, err := ParseManifest([]byte(`{"apiVersion":2,"id":"com.example.hello","version":"1.0.0"}`)); err == nil {
		t.Fatal("apiVersion 2 should fail")
	}
	if _, err := ParseManifest([]byte(`{"apiVersion":1,"id":"Hello","version":"1.0.0"}`)); err == nil {
		t.Fatal("bad id should fail")
	}
}
