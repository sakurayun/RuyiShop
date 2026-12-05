package service

import (
	"net/http"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

func TestSniffUploadMIME_SVGNotHTML(t *testing.T) {
	samples := []struct {
		name string
		data []byte
	}{
		{"bare", []byte(`<svg width="512" height="512" xmlns="http://www.w3.org/2000/svg"></svg>`)},
		{"xml", []byte(`<?xml version="1.0" encoding="UTF-8"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
		{"folia", []byte(`<svg width="512" height="512" viewBox="0 0 512 512" fill="none" xmlns="http://www.w3.org/2000/svg">
  <rect width="512" height="512" fill="#48828E"/>
</svg>`)},
	}
	scene := &model.FileScene{
		AllowedMimes: "image/png,image/jpeg,image/webp,image/gif,image/svg+xml",
		AllowedExts:  ".png,.jpg,.jpeg,.webp,.gif,.svg",
	}
	for _, sample := range samples {
		got := sniffUploadMIME("icon.svg", sample.data)
		if got != "image/svg+xml" {
			t.Fatalf("%s: sniff=%q detect=%q", sample.name, got, http.DetectContentType(sample.data))
		}
		if !mimeAllowed(scene, got) {
			t.Fatalf("%s: mime %q not allowed", sample.name, got)
		}
		if !extAllowed(scene, ".svg") {
			t.Fatal("ext .svg should be allowed")
		}
	}
}
