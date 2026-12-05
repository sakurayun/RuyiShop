package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// trimRunes 去掉首尾空白并按字符（rune）截断到 max。
func trimRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// ContentHash 内容寻址用的 sha256（小写十六进制）。
func ContentHash(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

// ValidContentHash 是否为合法的小写 sha256 十六进制串。
func ValidContentHash(hash string) bool {
	b, e := hex.DecodeString(hash)
	return e == nil && len(b) == 32 && hash == strings.ToLower(hash)
}

// txCtx 取事务里的 context（没有时用 Background）。
func txCtx(db *gorm.DB) context.Context {
	if db != nil && db.Statement != nil && db.Statement.Context != nil {
		return db.Statement.Context
	}
	return context.Background()
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// assembleGuard 同一会话同一时刻只合并一次（进程内）。
type assembleGuard struct {
	mu      sync.Mutex
	running map[string]bool
}

func (g *assembleGuard) try(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running == nil {
		g.running = map[string]bool{}
	}
	if g.running[id] {
		return false
	}
	g.running[id] = true
	return true
}

func (g *assembleGuard) done(id string) {
	g.mu.Lock()
	delete(g.running, id)
	g.mu.Unlock()
}

// productCoverURLs 商品封面：products.cover_url，缺省取第一张 cover 媒体。
func productCoverURLs(db *gorm.DB, ids []uint) map[uint]string {
	cover := map[uint]string{}
	if len(ids) == 0 {
		return cover
	}
	var products []model.Product
	if err := db.Model(&model.Product{}).Select("id, cover_url").Where("id IN ?", ids).Find(&products).Error; err == nil {
		for _, p := range products {
			if u := strings.TrimSpace(p.CoverURL); u != "" {
				cover[p.ID] = u
			}
		}
	}
	var media []model.ProductMedia
	if err := db.Model(&model.ProductMedia{}).Where("product_id IN ? AND kind = ?", ids, model.MediaKindCover).
		Order("sort_order ASC, id ASC").Find(&media).Error; err == nil {
		for _, m := range media {
			if cover[m.ProductID] == "" {
				if u := strings.TrimSpace(m.URL); u != "" {
					cover[m.ProductID] = u
				}
			}
		}
	}
	return cover
}
