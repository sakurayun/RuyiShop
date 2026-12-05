package watermark

import (
	"sync"
	"time"
)

// cache 进程内带 TTL 的小 map。Key=cacheKey()，Value=已编码图字节 + mime。
//
// 简单实现：
//   - 每次 Set 时顺便 sweep 一次过期项（amortized）；
//   - 不设容量上限，仅靠 TTL 自然清理；上线后若内存占用大可改为带容量上限的 LRU。
type cache struct {
	mu   sync.Mutex
	data map[string]*cacheEntry
}

type cacheEntry struct {
	bytes    []byte
	mime     string
	expireAt time.Time
}

func newCache() *cache {
	return &cache{data: make(map[string]*cacheEntry)}
}

func (c *cache) Get(key string) ([]byte, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.data[key]
	if !ok {
		return nil, "", false
	}
	if time.Now().After(e.expireAt) {
		delete(c.data, key)
		return nil, "", false
	}
	return e.bytes, e.mime, true
}

func (c *cache) Set(key string, b []byte, mime string, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[key] = &cacheEntry{bytes: b, mime: mime, expireAt: time.Now().Add(ttl)}
	// 顺手清理一批过期项
	now := time.Now()
	if len(c.data) > 64 {
		for k, e := range c.data {
			if now.After(e.expireAt) {
				delete(c.data, k)
			}
		}
	}
}

func (c *cache) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data = make(map[string]*cacheEntry)
}
