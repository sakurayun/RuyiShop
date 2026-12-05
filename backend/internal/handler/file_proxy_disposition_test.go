package handler

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// NV-43：服务端转发下载时，能执行脚本或未知的类型（SVG / HTML / XML 等）一律 attachment 并带 CSP sandbox；
// 栅格图片、PDF 这类可以安全 inline 的类型照常 inline。
func TestFileProxyDispositionForActiveTypes(t *testing.T) {
	fx := newFileScopeFixture(t)
	f := fx.store("adminB", "mall-attachment", "doc.pdf", scopePDF("proxy"), fx.shopB.ID)

	w := fx.do("adminB", http.MethodGet, fileURL(f), nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("pdf download = %d %s", w.Code, w.Body.String())
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "inline") {
		t.Fatalf("pdf must stay inline, got %q", cd)
	}
	if strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("pdf must not be sandboxed (browsers refuse to render sandboxed PDFs)")
	}

	for _, mime := range []string{"image/svg+xml", "text/html; charset=utf-8", "application/xml", "application/octet-stream"} {
		if err := fx.db.Model(&model.File{}).Where("id = ?", f.ID).Update("mime", mime).Error; err != nil {
			t.Fatal(err)
		}
		w := fx.do("adminB", http.MethodGet, fileURL(f), nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s download = %d", mime, w.Code)
		}
		if cd := w.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
			t.Fatalf("%s must be attachment, got %q", mime, cd)
		}
		if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
			t.Fatalf("%s must carry a sandbox CSP, got %q", mime, csp)
		}
	}
}
