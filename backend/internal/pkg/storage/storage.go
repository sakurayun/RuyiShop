package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"time"
)

// Storage 抽象上传 / 下载 / 删除等基础能力。实现：LocalStorage（本地磁盘）、S3Storage（AWS S3 及兼容存储）、
// Mux（按对象登记表在多个后端之间路由，见 mux.go）。
//
// key 是逻辑路径（如 app-blobs/12/<sha256>），各实现自己决定物理位置（本地根目录 / S3 前缀）。
type Storage interface {
	// Put 把 r 写入 key。size 为 -1 表示未知（S3 实现会先落临时文件）。
	Put(ctx context.Context, key string, r io.Reader, size int64, opts ...PutOption) error
	// Open 打开 key 对应的内容用于读取。不存在时返回的错误满足 errors.Is(err, ErrNotFound)。
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	// OpenRange 读取 [off, off+n)；n < 0 表示读到末尾。
	OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error)
	// Stat 返回对象信息。
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	// Copy 在同一后端内复制对象（S3 为服务端复制，不经过本机）。
	Copy(ctx context.Context, src, dst string, opts ...PutOption) (ObjectInfo, error)
	// Delete 删除文件。文件不存在视为成功。
	Delete(ctx context.Context, key string) error
}

// ErrNotFound 对象不存在（与 os.ErrNotExist 相同，旧代码里的 os.IsNotExist 判断照常有效）。
var ErrNotFound = fs.ErrNotExist

// ErrUnsupported 后端不支持这个能力（如本地存储没有签名地址、分片直传）。
var ErrUnsupported = errors.New("storage: operation not supported by this backend")

// ErrChecksumMismatch 写入内容与声明的 SHA-256 不一致（S3 返回 BadDigest / InvalidRequest 时同样映射到它）。
var ErrChecksumMismatch = errors.New("storage: checksum mismatch")

// ObjectInfo 对象的元数据。ChecksumSHA256 为十六进制；后端没有提供时为空。
type ObjectInfo struct {
	Key                string
	Size               int64
	ETag               string
	ContentType        string
	ChecksumSHA256     string
	ModTime            time.Time
	StorageClass       string
	CacheControl       string
	ContentDisposition string
	ContentEncoding    string
	Metadata           map[string]string
}

// PutOptions 写入参数。不同后端只取自己支持的字段。
type PutOptions struct {
	ContentType        string
	ChecksumSHA256     string // 十六进制；S3 用它校验写入内容（不一致时拒绝写入）
	StorageClass       string
	CacheControl       string
	ContentDisposition string
	SSE                string // "" / AES256 / aws:kms
	KMSKeyID           string
	Scope              Scope // Mux 用来决定写到哪个后端、记到哪个子系统 / 场景
	ContentEncoding    string
	Metadata           map[string]string
}

type PutOption func(*PutOptions)

func WithContentType(v string) PutOption      { return func(o *PutOptions) { o.ContentType = v } }
func WithChecksumSHA256(hex string) PutOption { return func(o *PutOptions) { o.ChecksumSHA256 = hex } }
func WithStorageClass(v string) PutOption     { return func(o *PutOptions) { o.StorageClass = v } }
func WithCacheControl(v string) PutOption     { return func(o *PutOptions) { o.CacheControl = v } }
func WithContentDisposition(v string) PutOption {
	return func(o *PutOptions) { o.ContentDisposition = v }
}
func WithScope(s Scope) PutOption { return func(o *PutOptions) { o.Scope = s } }
func WithSSE(mode, kmsKeyID string) PutOption {
	return func(o *PutOptions) { o.SSE, o.KMSKeyID = mode, kmsKeyID }
}

// ApplyPutOptions 合并选项。
func ApplyPutOptions(opts []PutOption) PutOptions {
	var o PutOptions
	for _, f := range opts {
		if f != nil {
			f(&o)
		}
	}
	return o
}

// Scope 对象所属的子系统与文件场景（策略按它分组）。
type Scope struct {
	Subsystem string // files / app-blob / app-manifest / gift-archive / tmp
	Scene     string // 文件场景 code（系统场景为 sys-*）
	OwnerID   uint
}

// ---------- 可选能力：分片 / 签名直传 ----------

// PresignedRequest 客户端直接发给存储的请求：按 Method 请求 URL，并带上 Headers（签名覆盖了这些头）。
type PresignedRequest struct {
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresIn time.Duration     `json:"-"`
}

// Part 分片上传里的一片。ChecksumSHA256 为十六进制。
type Part struct {
	Number         int32
	ETag           string
	Size           int64
	ChecksumSHA256 string
}

// Multipart 支持客户端直传（单次 PUT / 分片）的后端（S3）。
type Multipart interface {
	// PresignPut 单次上传：签名里带内容长度与 SHA-256，存储端校验整份内容。
	PresignPut(ctx context.Context, key string, size int64, ttl time.Duration, opts ...PutOption) (PresignedRequest, error)
	CreateMultipart(ctx context.Context, key string, opts ...PutOption) (uploadID string, err error)
	// PresignPart 分片 n（从 1 开始）的上传地址；sha256Hex 非空时存储端校验这一片。
	PresignPart(ctx context.Context, key, uploadID string, n int32, size int64, sha256Hex string, ttl time.Duration) (PresignedRequest, error)
	// UploadPart 服务端代传一片（给连不上存储的旧客户端兜底）。
	UploadPart(ctx context.Context, key, uploadID string, n int32, r io.Reader, size int64, sha256Hex string) (Part, error)
	ListParts(ctx context.Context, key, uploadID string) ([]Part, error)
	CompleteMultipart(ctx context.Context, key, uploadID string, parts []Part) (ObjectInfo, error)
	AbortMultipart(ctx context.Context, key, uploadID string) error
}

// ---------- 可选能力：签名下载地址 ----------

// SignOptions 签名下载地址的参数。
type SignOptions struct {
	TTL time.Duration
	// Quantize 把到期时间向上取整到这个粒度，同一时间窗内签出的 URL 相同（浏览器与 CDN 缓存更有效）。
	Quantize    time.Duration
	Disposition string // inline / attachment；空 = 不覆盖对象自带的
	Filename    string
	ContentType string // 覆盖响应的 Content-Type（空 = 不覆盖）
	// ForceS3 配了 CloudFront 也签 S3 预签名地址（场景下发方式选了 S3 预签名）。
	ForceS3 bool
}

// SignedURL 签好的下载地址。Via：cloudfront / s3。
type SignedURL struct {
	URL       string
	ExpiresAt time.Time
	Via       string
}

// URLSigner 能签发下载地址的后端。
type URLSigner interface {
	SignGet(ctx context.Context, key string, o SignOptions) (SignedURL, error)
	// SignPrefix 给 prefix 下所有对象签一个通配地址：返回 base（以 / 结尾）与 query，
	// 任意 base+<剩余 key>+"?"+query 都有效。只有 CloudFront 支持，其他返回 ErrUnsupported。
	SignPrefix(ctx context.Context, prefix string, ttl time.Duration) (base, query string, expires time.Time, err error)
}

// Capabilities 一次取出后端的可选能力（Mux 会按 key 所在后端返回）。
func AsMultipart(s Storage) (Multipart, bool) { m, ok := s.(Multipart); return m, ok }
func AsURLSigner(s Storage) (URLSigner, bool) { u, ok := s.(URLSigner); return u, ok }

// ExpiryOf 计算签名到期时间：now+ttl，按 quantize 向上取整。
func ExpiryOf(now time.Time, ttl, quantize time.Duration) time.Time {
	exp := now.Add(ttl)
	if quantize > 0 {
		exp = exp.Truncate(quantize)
		if exp.Before(now.Add(ttl)) {
			exp = exp.Add(quantize)
		}
	}
	return exp
}
