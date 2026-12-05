package service

import (
	"bytes"
	"container/list"
	"context"
	"io"
	"sync"

	"github.com/pointshop/backend/internal/pkg/storage"
)

// BlobStore 原来存在数据库列里的内容（补丁清单等）：
// 子系统的存储策略是 S3 时写成对象、列里只记 key 与大小（字节列写空）；否则照旧存在列里。
// 读取时「有 key 读对象，否则读列」，对象按 key 做内存 LRU 缓存（这些 key 都带内容哈希或版本号，内容不会变）。
type BlobStore struct {
	store    storage.Storage
	resolver storage.Resolver

	mu       sync.Mutex
	lru      *list.List
	index    map[string]*list.Element
	bytes    int64
	maxBytes int64
}

type blobCacheEntry struct {
	key  string
	data []byte
}

// blobCacheBytes 内存缓存上限。
const blobCacheBytes = 64 << 20

func NewBlobStore(store storage.Storage, resolver storage.Resolver) *BlobStore {
	return &BlobStore{store: store, resolver: resolver, lru: list.New(), index: map[string]*list.Element{}, maxBytes: blobCacheBytes}
}

// ToObjects 这个子系统的新内容要不要写成对象（策略是 S3 且 S3 可用）。
func (b *BlobStore) ToObjects(ctx context.Context, subsystem string) bool {
	if b == nil || b.resolver == nil {
		return false
	}
	return b.resolver(ctx, storage.Scope{Subsystem: subsystem}).Backend == storage.BackendS3
}

// Save 按策略保存：写成对象时返回 (空字节, key, 大小)；否则返回 (data, "", 大小)，由调用方存进列里。
func (b *BlobStore) Save(ctx context.Context, subsystem, key string, data []byte, contentType string, ownerID uint) (inline []byte, objKey string, size int64, err error) {
	size = int64(len(data))
	if !b.ToObjects(ctx, subsystem) {
		return data, "", size, nil
	}
	if err := b.Put(ctx, subsystem, key, data, contentType, ownerID); err != nil {
		return nil, "", 0, err
	}
	return []byte{}, key, size, nil
}

// ifChangedPutter 存储路由的可选能力（storage.Mux）：同一 key、同样内容已经存好时不再上传。
type ifChangedPutter interface {
	PutIfChanged(ctx context.Context, key string, r io.Reader, size int64, opts ...storage.PutOption) (bool, error)
}

// Put 写成对象。这些 key 都带内容哈希：同样的内容已经在目标后端上时不再上传（S3 按写入次数计费；
// 迁移时同一快照被版本、模板、分享各写一次，历史裁剪后重新出现的内容也会再写），否则写入（覆盖同名对象）。
func (b *BlobStore) Put(ctx context.Context, subsystem, key string, data []byte, contentType string, ownerID uint) error {
	sum := ContentHash(data)
	opts := []storage.PutOption{storage.WithChecksumSHA256(sum),
		storage.WithScope(storage.Scope{Subsystem: subsystem, OwnerID: ownerID})}
	if contentType != "" {
		opts = append(opts, storage.WithContentType(contentType))
	}
	var err error
	if p, ok := b.store.(ifChangedPutter); ok {
		_, err = p.PutIfChanged(ctx, key, bytes.NewReader(data), int64(len(data)), opts...)
	} else {
		err = b.store.Put(ctx, key, bytes.NewReader(data), int64(len(data)), opts...)
	}
	if err != nil {
		return err
	}
	b.remember(key, data)
	return nil
}

// Load 有 key 读对象（带缓存），否则返回列里的内容。
func (b *BlobStore) Load(ctx context.Context, inline []byte, key string) ([]byte, error) {
	if key == "" || b == nil {
		return inline, nil
	}
	if data, ok := b.cached(key); ok {
		return data, nil
	}
	rc, err := b.store.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	b.remember(key, data)
	return data, nil
}

// Delete 删除对象（key 为空时什么都不做）。
func (b *BlobStore) Delete(ctx context.Context, key string) error {
	if key == "" || b == nil {
		return nil
	}
	b.mu.Lock()
	if el, ok := b.index[key]; ok {
		b.bytes -= int64(len(el.Value.(*blobCacheEntry).data))
		b.lru.Remove(el)
		delete(b.index, key)
	}
	b.mu.Unlock()
	return b.store.Delete(ctx, key)
}

func (b *BlobStore) cached(key string) ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	el, ok := b.index[key]
	if !ok {
		return nil, false
	}
	b.lru.MoveToFront(el)
	return el.Value.(*blobCacheEntry).data, true
}

func (b *BlobStore) remember(key string, data []byte) {
	if int64(len(data)) > b.maxBytes/8 {
		return // 单个太大不缓存
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if el, ok := b.index[key]; ok {
		b.lru.MoveToFront(el)
		return
	}
	b.index[key] = b.lru.PushFront(&blobCacheEntry{key: key, data: data})
	b.bytes += int64(len(data))
	for b.bytes > b.maxBytes && b.lru.Len() > 0 {
		el := b.lru.Back()
		e := el.Value.(*blobCacheEntry)
		b.lru.Remove(el)
		delete(b.index, e.key)
		b.bytes -= int64(len(e.data))
	}
}
