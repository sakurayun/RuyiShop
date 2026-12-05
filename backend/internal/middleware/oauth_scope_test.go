package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRequireScopeIfOAuth_JWTPassThrough(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/x", RequireScopeIfOAuth("mall:shop"), func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("JWT path: got %d %s", w.Code, w.Body.String())
	}
}

func TestRequireScopeIfOAuth_OAuthMissingScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/x",
		func(c *gin.Context) {
			c.Set(CtxIsOAuth, true)
			c.Set(CtxOAuthScopes, []string{"profile"})
			c.Next()
		},
		RequireScopeIfOAuth("mall:shop"),
		func(c *gin.Context) { c.String(http.StatusOK, "ok") },
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing mall:shop: got %d %s", w.Code, w.Body.String())
	}
}

func TestRequireScopeIfOAuth_OAuthGranted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/x",
		func(c *gin.Context) {
			c.Set(CtxIsOAuth, true)
			c.Set(CtxOAuthScopes, []string{"profile", "mall:shop"})
			c.Next()
		},
		RequireScopeIfOAuth("mall:shop"),
		func(c *gin.Context) { c.String(http.StatusOK, "ok") },
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("granted mall:shop: got %d %s", w.Code, w.Body.String())
	}
}

func TestRequireScopeIfOAuth_AppearsInHandlerNames(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	var names []string
	r.GET("/x", RequireScopeIfOAuth("mall:shop"), func(c *gin.Context) {
		names = append([]string(nil), c.HandlerNames()...)
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	found := false
	for _, n := range names {
		if strings.Contains(n, "RequireScope") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("HandlerNames %v should contain RequireScope so OAuthOrJWT opens the gate", names)
	}
}

func TestRequireScope_AppLicenseNotOpenedByShop(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/license",
		func(c *gin.Context) {
			c.Set(CtxIsOAuth, true)
			c.Set(CtxOAuthScopes, []string{"profile", "mall:shop"})
			c.Next()
		},
		RequireScope("mall:app-license"),
		func(c *gin.Context) { c.String(http.StatusOK, "ok") },
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/license", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("mall:shop must not open mall:app-license: got %d %s", w.Code, w.Body.String())
	}
}

func TestRequireScopeIfOAuth_ShopDoesNotOpenFiles(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/files",
		func(c *gin.Context) {
			c.Set(CtxIsOAuth, true)
			c.Set(CtxOAuthScopes, []string{"profile", "mall:shop"})
			c.Next()
		},
		RequireScopeIfOAuth("mall:files"),
		func(c *gin.Context) { c.String(http.StatusOK, "ok") },
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/files", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("mall:shop must not open mall:files: got %d %s", w.Code, w.Body.String())
	}
}

func TestRequireScopeIfOAuth_FilesDoesNotOpenShop(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/products",
		func(c *gin.Context) {
			c.Set(CtxIsOAuth, true)
			c.Set(CtxOAuthScopes, []string{"profile", "mall:files"})
			c.Next()
		},
		RequireScopeIfOAuth("mall:shop"),
		func(c *gin.Context) { c.String(http.StatusOK, "ok") },
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/products", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("mall:files must not open mall:shop: got %d %s", w.Code, w.Body.String())
	}
}

func TestChainHasScopeGate_GroupUse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/mall")
	g.Use(func(c *gin.Context) {
		if !chainHasScopeGate(c) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"msg": "no gate"})
			return
		}
		c.Next()
	})
	g.Use(RequireScopeIfOAuth("mall:shop"))
	g.GET("/products", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/mall/products", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("group Use(RequireScopeIfOAuth) should be visible to chainHasScopeGate: %d %s", w.Code, w.Body.String())
	}
}

func TestRequireVtubeDeckDesktopClient_JWTForbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/x", RequireVtubeDeckDesktopClient(), func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("JWT: got %d %s", w.Code, w.Body.String())
	}
}

func TestRequireVtubeDeckDesktopClient_OtherOAuthForbidden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/x",
		func(c *gin.Context) {
			c.Set(CtxIsOAuth, true)
			c.Set(CtxOAuthClientID, "psc_vupnews_live_assistant")
			c.Next()
		},
		RequireVtubeDeckDesktopClient(),
		func(c *gin.Context) { c.String(http.StatusOK, "ok") },
	)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("other oauth: got %d %s", w.Code, w.Body.String())
	}
}

func TestRequireVtubeDeckDesktopClient_Granted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/x",
		func(c *gin.Context) {
			c.Set(CtxIsOAuth, true)
			c.Set(CtxOAuthClientID, "psc_vtubedeck")
			c.Next()
		},
		RequireVtubeDeckDesktopClient(),
		func(c *gin.Context) { c.String(http.StatusOK, "ok") },
	)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("vtubedeck desktop: got %d %s", w.Code, w.Body.String())
	}
}
