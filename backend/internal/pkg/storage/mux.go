package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// 后端名。
const (
	BackendLocal = "local"
	BackendS3    = "s3"
)

// ObjectRecord 对象登记表的一行：key 在哪个后端、多大、属于哪个子系统 / 场景。
type ObjectRecord struct {
	Key          string
	Backend      string
	Size         int64
	SHA256       string
	ETag         string
	ContentType  string
	StorageClass string
	Subsystem    string
	Scene        string
	OwnerID      uint
}

// Registry 对象登记表（数据库实现见 service/storage_registry.go）。
type Registry interface {
	Lookup(ctx context.Context, key string) (ObjectRecord, bool, error)
	Save(ctx context.Context, rec ObjectRecord) error
	Remove(ctx context.Context, key string) error
}

// Toucher 登记表的可选能力：key 已登记在 backend 上、内容（sha256 + 大小）一致时刷新登记时间并返回 true。
type Toucher interface {
	Touch(ctx context.Context, key, backend, sha256 string, size int64) (bool, error)
}

// Placement 新对象写到哪：后端名 + 默认写入参数（存储类别、加密、缓存头等，调用方的参数优先）。
type Placement struct {
	Backend string
	Opts    []PutOption
}

// Resolver 按子系统 / 场景决定新对象的位置（由存储策略服务提供）。
type Resolver func(ctx context.Context, sc Scope) Placement

// Mux 在多个后端之间路由：读按登记表（没有登记 = 旧的本地文件），写按 Resolver。
type Mux struct {
	mu           sync.RWMutex
	backends     map[string]Storage
	registry     Registry
	resolve      Resolver
	readSelector ReadSelector

	cacheMu sync.Mutex
	cache   map[string]muxCacheEntry
}

type muxCacheEntry struct {
	rec     ObjectRecord
	found   bool
	expires time.Time
}

const (
	muxCacheHit  = 10 * time.Minute
	muxCacheMiss = 30 * time.Second
	muxCacheMax  = 50000
)

// NewMux local 必须提供（旧文件都在本地）。
func NewMux(local Storage, registry Registry) *Mux {
	return &Mux{backends: map[string]Storage{BackendLocal: local}, registry: registry, cache: map[string]muxCacheEntry{}}
}

// SetBackend 注册 / 替换后端（S3 配置热更新时调用）；st 为 nil 表示移除。
func (m *Mux) SetBackend(name string, st Storage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st == nil {
		delete(m.backends, name)
		return
	}
	m.backends[name] = st
}

func (m *Mux) SetResolver(r Resolver) { m.mu.Lock(); m.resolve = r; m.mu.Unlock() }
func (m *Mux) Registry() Registry     { return m.registry }

// Backend 按名取后端（不存在返回 nil）。
func (m *Mux) Backend(name string) Storage {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.backends[name]
}

// S3 当前的 S3 后端（没配置返回 nil）。
func (m *Mux) S3() *S3Storage {
	s, _ := m.Backend(BackendS3).(*S3Storage)
	return s
}

// 子系统（与系统场景 sys-<子系统> 一一对应）。
const (
	SubsystemFiles       = "files"
	SubsystemAppBlob     = "app-blob"
	SubsystemAppManifest = "app-manifest"
	SubsystemGiftArchive = "gift-archive"
	SubsystemTmp         = "tmp"
)

// InferScope 调用方没给 Scope 时按 key 前缀推断子系统。
func InferScope(key string) Scope {
	for _, p := range keyPrefixes {
		if strings.HasPrefix(key, p.prefix) {
			return Scope{Subsystem: p.subsystem}
		}
	}
	return Scope{Subsystem: SubsystemFiles}
}

var keyPrefixes = []struct{ prefix, subsystem string }{
	{"app-blobs/tmp/", SubsystemTmp},
	{"tmp/", SubsystemTmp},
	{"app-blobs/", SubsystemAppBlob},
	{"app-manifests/", SubsystemAppManifest},
	{"gift/", SubsystemGiftArchive},
}

// WriteBackend 新对象按 scope 应该写到的后端（后端没配置时退回本地）。
func (m *Mux) WriteBackend(ctx context.Context, sc Scope) (string, Storage, []PutOption) {
	m.mu.RLock()
	resolve := m.resolve
	m.mu.RUnlock()
	place := Placement{Backend: BackendLocal}
	if resolve != nil {
		place = resolve(ctx, sc)
	}
	if st := m.Backend(place.Backend); st != nil {
		return place.Backend, st, place.Opts
	}
	return BackendLocal, m.Backend(BackendLocal), nil
}

// Locate key 现在所在的后端。
func (m *Mux) Locate(ctx context.Context, key string) (string, Storage, ObjectRecord, error) {
	rec, found, err := m.lookup(ctx, key)
	if err != nil {
		return "", nil, ObjectRecord{}, err
	}
	name := BackendLocal
	if found && rec.Backend != "" {
		name = rec.Backend
	}
	st := m.Backend(name)
	if st == nil {
		return name, nil, rec, fmt.Errorf("storage: backend %q for %s is not configured", name, key)
	}
	return name, st, rec, nil
}

func (m *Mux) lookup(ctx context.Context, key string) (ObjectRecord, bool, error) {
	now := time.Now()
	m.cacheMu.Lock()
	if e, ok := m.cache[key]; ok && now.Before(e.expires) {
		m.cacheMu.Unlock()
		return e.rec, e.found, nil
	}
	m.cacheMu.Unlock()
	if m.registry == nil {
		return ObjectRecord{}, false, nil
	}
	rec, found, err := m.registry.Lookup(ctx, key)
	if err != nil {
		return ObjectRecord{}, false, err
	}
	m.remember(key, rec, found)
	return rec, found, nil
}

func (m *Mux) remember(key string, rec ObjectRecord, found bool) {
	ttl := muxCacheMiss
	if found {
		ttl = muxCacheHit
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if len(m.cache) >= muxCacheMax {
		now := time.Now()
		for k, e := range m.cache {
			if now.After(e.expires) || len(m.cache) >= muxCacheMax {
				delete(m.cache, k)
			}
		}
	}
	m.cache[key] = muxCacheEntry{rec: rec, found: found, expires: time.Now().Add(ttl)}
}

// Forget 让 key 的路由缓存失效（迁移切换后端后调用）。
func (m *Mux) Forget(key string) {
	m.cacheMu.Lock()
	delete(m.cache, key)
	m.cacheMu.Unlock()
}

// shouldRecord 本地的临时文件不登记（写完很快就删，旧逻辑按本地读取就能找到）。
func shouldRecord(backend string, sc Scope) bool {
	return !(backend == BackendLocal && sc.Subsystem == SubsystemTmp)
}

// countingReader 统计实际写入的字节数。
type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// ---------- Storage ----------

func (m *Mux) Put(ctx context.Context, key string, r io.Reader, size int64, opts ...PutOption) error {
	o := ApplyPutOptions(opts)
	sc := o.Scope
	if sc.Subsystem == "" {
		sc = mergeScope(InferScope(key), sc)
	}
	name, st, defaults := m.WriteBackend(ctx, sc)
	all := append(append([]PutOption{}, defaults...), opts...)
	cr := &countingReader{r: r}
	err := st.Put(ctx, key, cr, size, all...)
	if err != nil {
		return err
	}
	final := ApplyPutOptions(all)
	rec := ObjectRecord{Key: key, Backend: name, Size: cr.n, SHA256: strings.ToLower(o.ChecksumSHA256),
		ContentType: final.ContentType, StorageClass: final.StorageClass, Subsystem: sc.Subsystem, Scene: sc.Scene, OwnerID: sc.OwnerID}
	return m.record(ctx, st, rec, sc)
}

// PutIfChanged 写按内容寻址的对象（key 里带内容哈希）：同一 key、同样内容（sha256 + 大小）已经登记在要写入的
// 后端上时不再上传（S3 每次写入都按次计费），只刷新登记时间——对账按登记时间算宽限期，刚被重新引用的对象不会被
// 当成没人用的清掉。返回是否真的写了。没带 sha256、登记表不支持、或核对出错时照常写。
func (m *Mux) PutIfChanged(ctx context.Context, key string, r io.Reader, size int64, opts ...PutOption) (bool, error) {
	o := ApplyPutOptions(opts)
	if sum := strings.ToLower(o.ChecksumSHA256); sum != "" {
		sc := o.Scope
		if sc.Subsystem == "" {
			sc = mergeScope(InferScope(key), sc)
		}
		name, _, _ := m.WriteBackend(ctx, sc)
		if t, ok := m.registry.(Toucher); ok && shouldRecord(name, sc) {
			if hit, err := t.Touch(ctx, key, name, sum, size); err == nil && hit {
				return false, nil
			}
		}
	}
	return true, m.Put(ctx, key, r, size, opts...)
}

// record 登记新对象；登记失败时删掉刚写的对象（否则之后按本地去找会找不到）。
func (m *Mux) record(ctx context.Context, st Storage, rec ObjectRecord, sc Scope) error {
	if m.registry != nil && shouldRecord(rec.Backend, sc) {
		if err := m.registry.Save(ctx, rec); err != nil {
			_ = st.Delete(context.WithoutCancel(ctx), rec.Key)
			return fmt.Errorf("storage: register %s: %w", rec.Key, err)
		}
	}
	m.remember(rec.Key, rec, true)
	return nil
}

func mergeScope(inferred, given Scope) Scope {
	if given.Scene != "" {
		inferred.Scene = given.Scene
	}
	if given.OwnerID != 0 {
		inferred.OwnerID = given.OwnerID
	}
	return inferred
}

func (m *Mux) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	return m.OpenRange(ctx, key, 0, -1)
}

func (m *Mux) OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	name, st, _, err := m.LocateRead(ctx, key)
	if err != nil {
		return nil, err
	}
	rc, err := st.OpenRange(ctx, key, off, n)
	if err != nil && name == BackendCOS {
		_, st, _, err = m.Locate(ctx, key)
		if err == nil {
			rc, err = st.OpenRange(ctx, key, off, n)
		}
	}
	return rc, err
}

func (m *Mux) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	_, st, _, err := m.Locate(ctx, key)
	if err != nil {
		return ObjectInfo{}, err
	}
	return st.Stat(ctx, key)
}

// Copy src → dst。dst 的位置按 dst 的 scope 决定；同一后端时用后端自己的复制（S3 为服务端复制）。
func (m *Mux) Copy(ctx context.Context, src, dst string, opts ...PutOption) (ObjectInfo, error) {
	o := ApplyPutOptions(opts)
	sc := o.Scope
	if sc.Subsystem == "" {
		sc = mergeScope(InferScope(dst), sc)
	}
	srcName, srcSt, srcRec, err := m.Locate(ctx, src)
	if err != nil {
		return ObjectInfo{}, err
	}
	dstName, dstSt, defaults := m.WriteBackend(ctx, sc)
	all := append(append([]PutOption{}, defaults...), opts...)
	var info ObjectInfo
	if srcName == dstName {
		info, err = srcSt.Copy(ctx, src, dst, all...)
	} else {
		var size int64
		size, err = m.sizeOf(ctx, srcSt, src, srcRec)
		if err == nil {
			var rc io.ReadCloser
			if rc, err = srcSt.Open(ctx, src); err == nil {
				err = dstSt.Put(ctx, dst, rc, size, all...)
				rc.Close()
				if err == nil {
					info, err = dstSt.Stat(ctx, dst)
				}
			}
		}
	}
	if err != nil {
		return ObjectInfo{}, err
	}
	final := ApplyPutOptions(all)
	sum := info.ChecksumSHA256
	if sum == "" {
		sum = srcRec.SHA256
	}
	rec := ObjectRecord{Key: dst, Backend: dstName, Size: info.Size, SHA256: sum, ETag: info.ETag,
		ContentType: firstNonEmpty(final.ContentType, info.ContentType, srcRec.ContentType), StorageClass: final.StorageClass,
		Subsystem: sc.Subsystem, Scene: sc.Scene, OwnerID: sc.OwnerID}
	if err := m.record(ctx, dstSt, rec, sc); err != nil {
		return ObjectInfo{}, err
	}
	return info, nil
}

func (m *Mux) sizeOf(ctx context.Context, st Storage, key string, rec ObjectRecord) (int64, error) {
	if rec.Size > 0 {
		return rec.Size, nil
	}
	info, err := st.Stat(ctx, key)
	return info.Size, err
}

func (m *Mux) Delete(ctx context.Context, key string) error {
	_, st, _, err := m.Locate(ctx, key)
	if err != nil {
		return err
	}
	err = st.Delete(ctx, key)
	if err != nil {
		return err
	}
	if m.registry != nil {
		if err := m.registry.Remove(ctx, key); err != nil {
			return err
		}
	}
	m.Forget(key)
	return nil
}

// Register 登记一个已经在 backend 上写好的对象（直传完成、迁移完成时调用）。
func (m *Mux) Register(ctx context.Context, rec ObjectRecord) error {
	if m.registry == nil {
		return errors.New("storage: no registry")
	}
	if err := m.registry.Save(ctx, rec); err != nil {
		return err
	}
	m.remember(rec.Key, rec, true)
	return nil
}
