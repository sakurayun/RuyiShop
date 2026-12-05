package handler

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gojwt "github.com/golang-jwt/jwt/v5"
	goredis "github.com/redis/go-redis/v9"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/jwt"
	rds "github.com/pointshop/backend/internal/redis"
	"github.com/pointshop/backend/internal/service"
)

// fakeRedis 只实现黑名单用到的 SET / EXISTS（RESP2），够测吊销语义；顺带记下收到的命令。
type fakeRedis struct {
	mu   sync.Mutex
	keys map[string]bool
	cmds []string
}

func startFakeRedis(t *testing.T) *fakeRedis {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRedis{keys: map[string]bool{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	prev := rds.Client
	rds.Client = goredis.NewClient(&goredis.Options{Addr: ln.Addr().String(), Protocol: 2, DisableIndentity: true,
		DialTimeout: time.Second, ReadTimeout: time.Second, MaxRetries: -1})
	t.Cleanup(func() {
		rds.Client.Close()
		rds.Client = prev
		ln.Close()
	})
	return f
}

func (f *fakeRedis) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	for {
		args, err := readRESPArray(r)
		if err != nil {
			return
		}
		cmd := strings.ToUpper(args[0])
		f.mu.Lock()
		f.cmds = append(f.cmds, cmd)
		var reply string
		switch cmd {
		case "SET":
			f.keys[args[1]] = true
			reply = "+OK\r\n"
		case "EXISTS":
			n := 0
			for _, k := range args[1:] {
				if f.keys[k] {
					n++
				}
			}
			reply = ":" + strconv.Itoa(n) + "\r\n"
		case "PING":
			reply = "+PONG\r\n"
		default:
			reply = "-ERR unknown command '" + cmd + "'\r\n"
		}
		f.mu.Unlock()
		if _, err := io.WriteString(c, reply); err != nil {
			return
		}
	}
}

func (f *fakeRedis) count(cmd string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.cmds {
		if c == cmd {
			n++
		}
	}
	return n
}

func readRESPArray(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(line, "*") {
		return nil, fmt.Errorf("unexpected %q", line)
	}
	n, err := strconv.Atoi(strings.TrimSpace(line[1:]))
	if err != nil || n < 1 {
		return nil, fmt.Errorf("bad array %q", line)
	}
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		size, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(hdr, "$")))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, size+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		out = append(out, string(buf[:size]))
	}
	return out, nil
}

// sigVariants 同一个令牌签名段的其他写法：末位字符换掉不参与解码的低位、签名段中间夹换行。
// 都解码出同样的签名字节，旧实现按原始字符串拉黑时它们都漏网。
func sigVariants(t *testing.T, token string) []string {
	t.Helper()
	i := strings.LastIndexByte(token, '.')
	head, sig := token[:i+1], token[i+1:]
	raw, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	for _, ch := range alphabet {
		alt := sig[:len(sig)-1] + string(ch)
		if alt == sig {
			continue
		}
		if b, err := base64.RawURLEncoding.DecodeString(alt); err == nil && string(b) == string(raw) {
			out = append(out, head+alt)
			break
		}
	}
	if len(out) == 0 {
		t.Fatal("no trailing-bits variant for this signature length")
	}
	out = append(out, head+sig[:10]+"\r\n"+sig[10:])
	return out
}

// NV-13：登出 / 刷新轮换按 jti（旧令牌按规范化签名）吊销，同一令牌换一种签名编码仍算已吊销，
// 而且解析本身只接受规范写法。
func TestLogoutRevokesEveryEncodingOfToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fr := startFakeRedis(t)
	secret := "dummy-test-secret-0123456789abcdef"
	jm := jwt.New(config.JWT{Secret: secret, AccessTTLMin: 5, RefreshTTLHour: 1})
	h := NewAuth(service.NewAuth(nil, jm), jm)

	pair, err := jm.Issue(42, "u", 0)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := jm.Parse(pair.AccessToken); err != nil || c.ID == "" {
		t.Fatalf("issued token has no jti: %v %+v", err, c)
	}
	accessAlts, refreshAlts := sigVariants(t, pair.AccessToken), sigVariants(t, pair.RefreshToken)
	for _, alt := range append(append([]string{}, accessAlts...), refreshAlts...) {
		if _, err := jm.Parse(alt); err == nil {
			t.Fatalf("non-canonical encoding accepted: %q", alt)
		}
		if jwt.RevocationKey(alt) == "" {
			t.Fatalf("no revocation key for %q", alt)
		}
	}
	if jwt.RevocationKey(accessAlts[0]) != jwt.RevocationKey(pair.AccessToken) {
		t.Fatal("revocation key depends on signature encoding")
	}

	logout := func(access, refresh string) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout",
			strings.NewReader(`{"refresh_token":"`+refresh+`"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(middleware.CtxRawToken, access)
		h.Logout(c)
		if w.Code != http.StatusOK {
			t.Fatalf("logout status %d", w.Code)
		}
	}
	logout(pair.AccessToken, pair.RefreshToken)

	ctx := context.Background()
	for _, tok := range append([]string{pair.AccessToken, pair.RefreshToken}, append(accessAlts, refreshAlts...)...) {
		if !rds.IsBlacklisted(ctx, tok) {
			t.Fatalf("not revoked after logout: %q", tok)
		}
	}
	// 刷新：原串与其他写法都被拒（被拒在查黑名单处，不碰数据库）。
	svc := service.NewAuth(nil, jm)
	for _, tok := range append([]string{pair.RefreshToken}, refreshAlts...) {
		if _, err := svc.Refresh(ctx, tok); err == nil {
			t.Fatalf("revoked refresh token accepted: %q", tok)
		}
	}
	// 网页鉴权中间件：已登出的 access token 任何写法都 401。
	r := gin.New()
	r.GET("/x", middleware.AuthRequired(jm), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	for _, tok := range append([]string{pair.AccessToken}, accessAlts[0]) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("logged-out access token status %d", w.Code)
		}
	}

	// 升级前签发、没有 jti 的旧令牌：按规范化签名吊销，换写法同样有效。
	legacy, err := gojwt.NewWithClaims(gojwt.SigningMethodHS256, &jwt.Claims{UserID: 42, Type: jwt.TypeRefresh,
		RegisteredClaims: gojwt.RegisteredClaims{ExpiresAt: gojwt.NewNumericDate(time.Now().Add(time.Hour))}}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	if c, err := jm.Parse(legacy); err != nil || c.ID != "" {
		t.Fatalf("legacy token: %v", err)
	}
	legacyAlts := sigVariants(t, legacy)
	logout("", legacy)
	for _, tok := range append([]string{legacy}, legacyAlts...) {
		if !rds.IsBlacklisted(ctx, tok) {
			t.Fatalf("legacy token not revoked: %q", tok)
		}
	}
	// 升级前按原始字符串写入的黑名单仍然生效。
	old, err := gojwt.NewWithClaims(gojwt.SigningMethodHS256, &jwt.Claims{UserID: 43, Type: jwt.TypeRefresh,
		RegisteredClaims: gojwt.RegisteredClaims{ExpiresAt: gojwt.NewNumericDate(time.Now().Add(time.Hour))}}).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	if err := rds.Client.Set(ctx, "pointshop:jwt:blacklist:"+old, "1", time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	if !rds.IsBlacklisted(ctx, old) {
		t.Fatal("pre-upgrade raw-string blacklist entry ignored")
	}

	// NV-48：超长 refresh token 在查黑名单之前就被拒。
	before := fr.count("EXISTS")
	if _, err := svc.Refresh(ctx, strings.Repeat("a", jwt.MaxTokenLen+1)); err == nil {
		t.Fatal("oversized refresh token accepted")
	}
	if fr.count("EXISTS") != before {
		t.Fatal("oversized refresh token reached the blacklist lookup")
	}
}
