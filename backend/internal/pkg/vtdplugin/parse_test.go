package vtdplugin

import (
	"archive/zip"
	"bytes"
	"testing"
)

func zipFiles(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseZipRootManifest(t *testing.T) {
	pkg, err := ParseZip(zipFiles(t, map[string][]byte{
		"plugin.json": []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"0.1.0","icon":"icon.png"}`),
		"readme.md":   []byte("# Hello\n\n首次发布\n"),
		"icon.png":    []byte("png-bytes"),
		"ui.js":       []byte("/* ui */"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if pkg.ID != "com.example.pack" || pkg.Version != "0.1.0" {
		t.Fatalf("%+v", pkg)
	}
	if pkg.Readme == "" || pkg.Icon != "icon.png" || len(pkg.IconBytes) == 0 {
		t.Fatalf("readme/icon missing: %+v", pkg)
	}
	name, data := pkg.MallCover()
	if name != "icon.png" || string(data) != "png-bytes" {
		t.Fatalf("mall cover fallback: %s %q", name, data)
	}
}

func TestParseZipNestedManifest(t *testing.T) {
	pkg, err := ParseZip(zipFiles(t, map[string][]byte{
		"com.example.pack/plugin.json":     []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"2.0.0","icon":"assets/icon.svg"}`),
		"com.example.pack/README.md":       []byte("## 2.0.0\n- 更新\n"),
		"com.example.pack/assets/icon.svg": []byte("<svg/>"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Version != "2.0.0" || pkg.Icon != "assets/icon.svg" {
		t.Fatalf("%+v", pkg)
	}
	name, data := pkg.MallCover()
	if name != "icon.svg" || string(data) != "<svg/>" {
		t.Fatalf("mall cover from plugin.json icon: %s %q", name, data)
	}
}

func TestParseZipRejectsTwoManifests(t *testing.T) {
	_, err := ParseZip(zipFiles(t, map[string][]byte{
		"plugin.json":        []byte(`{"apiVersion":1,"id":"com.example.a","name":"A","version":"1.0.0","icon":"a.png"}`),
		"nested/plugin.json": []byte(`{"apiVersion":1,"id":"com.example.b","name":"B","version":"1.0.0","icon":"b.png"}`),
	}))
	if err == nil {
		t.Fatal("two manifests should fail")
	}
}

func TestParseZipRejectsMissingReadme(t *testing.T) {
	_, err := ParseZip(zipFiles(t, map[string][]byte{
		"plugin.json": []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"0.1.0","icon":"icon.png"}`),
		"icon.png":    []byte("png"),
	}))
	if err == nil {
		t.Fatal("missing readme should fail")
	}
}

func TestParseZipRejectsMissingIconFile(t *testing.T) {
	_, err := ParseZip(zipFiles(t, map[string][]byte{
		"plugin.json": []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"0.1.0","icon":"icon.png"}`),
		"readme.md":   []byte("# x\n"),
	}))
	if err == nil {
		t.Fatal("missing icon file should fail")
	}
}

func TestParseZipRejectsEmptyReadme(t *testing.T) {
	_, err := ParseZip(zipFiles(t, map[string][]byte{
		"plugin.json": []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"0.1.0","icon":"icon.png"}`),
		"readme.md":   []byte("  \n"),
		"icon.png":    []byte("png"),
	}))
	if err == nil {
		t.Fatal("empty readme should fail")
	}
}

func TestParseZipRejectsMissingIconField(t *testing.T) {
	_, err := ParseZip(zipFiles(t, map[string][]byte{
		"plugin.json": []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"0.1.0"}`),
		"readme.md":   []byte("# x\n"),
		"icon.png":    []byte("png"),
	}))
	if err == nil {
		t.Fatal("missing icon field should fail")
	}
}

func TestParseZipDefaultCoverPrefersExplicitCover(t *testing.T) {
	pkg, err := ParseZip(zipFiles(t, map[string][]byte{
		"plugin.json":      []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"0.1.0","icon":"icon.svg","defaultCover":"assets/cover.png","covers":["assets/cover.png"]}`),
		"readme.md":        []byte("# Hello\n"),
		"icon.svg":         []byte("<svg/>"),
		"assets/cover.png": []byte("cover-bytes"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Cover != "assets/cover.png" || string(pkg.CoverBytes) != "cover-bytes" {
		t.Fatalf("cover: %+v", pkg)
	}
	name, data := pkg.MallCover()
	if name != "cover.png" || string(data) != "cover-bytes" {
		t.Fatalf("mall cover: %s %q", name, data)
	}
	if pkg.Icon != "icon.svg" || string(pkg.IconBytes) != "<svg/>" {
		t.Fatalf("icon should stay: %+v", pkg)
	}
}

func TestParseZipCoversFirstIsDefault(t *testing.T) {
	pkg, err := ParseZip(zipFiles(t, map[string][]byte{
		"plugin.json": []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"0.1.0","icon":"icon.png","covers":["hero.webp","extra.jpg"]}`),
		"readme.md":   []byte("# Hello\n"),
		"icon.png":    []byte("icon"),
		"hero.webp":   []byte("hero"),
		"extra.jpg":   []byte("extra"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if pkg.Cover != "hero.webp" || string(pkg.CoverBytes) != "hero" {
		t.Fatalf("%+v", pkg)
	}
}

func TestParseZipRejectsMissingDefaultCoverFile(t *testing.T) {
	_, err := ParseZip(zipFiles(t, map[string][]byte{
		"plugin.json": []byte(`{"apiVersion":1,"id":"com.example.pack","name":"P","version":"0.1.0","icon":"icon.png","defaultCover":"missing.png"}`),
		"readme.md":   []byte("# Hello\n"),
		"icon.png":    []byte("png"),
	}))
	if err == nil {
		t.Fatal("missing default cover should fail")
	}
}

func TestParseManifestRejectsUnsafeCover(t *testing.T) {
	_, err := ParseManifest([]byte(`{"apiVersion":1,"id":"com.example.hello","name":"Hi","version":"1.0.0","icon":"icon.png","defaultCover":"../x.png"}`))
	if err == nil {
		t.Fatal("unsafe defaultCover should fail")
	}
	_, err = ParseManifest([]byte(`{"apiVersion":1,"id":"com.example.hello","name":"Hi","version":"1.0.0","icon":"icon.png","covers":["ok.png","..\\x.png"]}`))
	if err == nil {
		t.Fatal("unsafe covers item should fail")
	}
}
