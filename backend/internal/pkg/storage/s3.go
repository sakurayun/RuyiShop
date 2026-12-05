package storage

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// S3Config AWS S3（或兼容 S3 的存储）连接参数。
type S3Config struct {
	Region   string
	Bucket   string
	Endpoint string // 留空 = AWS 官方；填写则用于兼容存储 / 本地测试
	// PublicEndpoint 客户端直传、直取的 S3 地址；留空沿用 Endpoint，不用于 CloudFront。
	PublicEndpoint string
	// PathStyle 用 https://endpoint/bucket/key 形式访问（兼容存储常用）。
	PathStyle bool
	// AccessKeyID / SecretAccessKey 留空时走 AWS 默认凭据链（环境变量、共享配置、实例角色）。
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	// Prefix 桶内的根前缀（如 pointshop/）；逻辑 key 拼在它后面。
	Prefix string
	// 默认写入参数（场景可以覆盖）。
	StorageClass string
	SSE          string
	KMSKeyID     string
	// HTTPClient 测试用；留空用 SDK 默认（读取 HTTP(S)_PROXY）。
	HTTPClient *http.Client
	// Compatible 不依赖 AWS 专属 checksum 扩展；复制服务自行回读校验。
	Compatible bool
}

// MaxSinglePut S3 单次 PUT / 复制的上限。
const MaxSinglePut int64 = 5 << 30

// serverPartSize 服务端自己分片上传（>5 GiB 或未知大小）时每片的大小。
const serverPartSize int64 = 64 << 20

// S3Storage 实现 Storage + Multipart + URLSigner + Lister。
type S3Storage struct {
	cfg     S3Config
	prefix  string
	client  *s3.Client
	presign *s3.PresignClient
	cdn     DownloadCDN
}

// NewS3 建立客户端。cdn 可为 nil（签名下载退回 S3 预签名 GET）。
func NewS3(ctx context.Context, cfg S3Config, cdn DownloadCDN) (*S3Storage, error) {
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, errors.New("缺少 S3 桶名")
	}
	if strings.TrimSpace(cfg.Region) == "" {
		return nil, errors.New("缺少 S3 区域")
	}
	opts := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(cfg.Region),
		// SDK 新版默认给每个请求加 CRC32 校验，会让预签名地址与兼容存储出问题；我们只在需要时显式传 SHA-256。
		awsconfig.WithRequestChecksumCalculation(aws.RequestChecksumCalculationWhenRequired),
		awsconfig.WithResponseChecksumValidation(aws.ResponseChecksumValidationWhenRequired),
	}
	if cfg.AccessKeyID != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, cfg.SessionToken)))
	}
	if cfg.HTTPClient != nil {
		opts = append(opts, awsconfig.WithHTTPClient(cfg.HTTPClient))
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("加载 AWS 配置: %w", err)
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(strings.TrimRight(cfg.Endpoint, "/"))
		}
		o.UsePathStyle = cfg.PathStyle
	})
	// 公网地址必须参与原始签名，签名完成后替换域名会破坏 SigV4。
	presignClient := client
	if endpoint := strings.TrimRight(strings.TrimSpace(cfg.PublicEndpoint), "/"); endpoint != "" {
		presignClient = s3.NewFromConfig(awsCfg, func(o *s3.Options) {
			o.BaseEndpoint = aws.String(endpoint)
			o.UsePathStyle = cfg.PathStyle
		})
	}
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &S3Storage{cfg: cfg, prefix: prefix, client: client, presign: s3.NewPresignClient(presignClient), cdn: cdn}, nil
}

// Client 底层 SDK 客户端（连接测试等用）。
func (s *S3Storage) Client() *s3.Client { return s.client }

// Fingerprint 这个后端的身份指纹（十六进制 SHA-256）：决定请求发到哪、以谁的身份、按什么默认参数写入的
// 非密钥设置——Endpoint、区域、桶、路径风格、根前缀、Access Key ID、默认存储类别 / 加密方式 / KMS 密钥。
// 不含 Secret Access Key 与 SessionToken（密钥本身不进指纹，也就不会随指纹落库）。
// 这些设置任何一项变化，指纹就变：连接测试按指纹记下「存储会不会校验 SHA-256」，换了设置之前的结论自动作废（NV-22）。
func (s *S3Storage) Fingerprint() string {
	c := s.cfg
	h := sha256.New()
	for _, v := range []string{"s3-v1", strings.TrimRight(c.Endpoint, "/"), c.Region, c.Bucket, strconv.FormatBool(c.PathStyle),
		s.prefix, c.AccessKeyID, c.StorageClass, c.SSE, c.KMSKeyID} {
		fmt.Fprintf(h, "%d:%s;", len(v), v) // 带长度，字段之间不会互相「借」字符
	}
	if endpoint := strings.TrimRight(strings.TrimSpace(c.PublicEndpoint), "/"); endpoint != "" {
		fmt.Fprintf(h, "%d:%s;", len(endpoint), endpoint)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Bucket 桶名。
func (s *S3Storage) Bucket() string { return s.cfg.Bucket }

// CDN 配置的 CloudFront 签名器（可能为 nil）。
func (s *S3Storage) CDN() DownloadCDN { return s.cdn }

// ObjectKey 逻辑 key 对应的 S3 对象 key。
func (s *S3Storage) ObjectKey(key string) string { return s.prefix + strings.TrimLeft(key, "/") }

func (s *S3Storage) logicalKey(objectKey string) string {
	return strings.TrimPrefix(objectKey, s.prefix)
}

// ---------- 错误 ----------

func s3Code(err error) string {
	var api smithy.APIError
	if errors.As(err, &api) {
		return api.ErrorCode()
	}
	return ""
}

// IsChecksumErrorCode S3 错误码是不是「内容与声明的校验值不一致」（SDK 调用与预签名请求的响应体共用）。
func IsChecksumErrorCode(code string) bool {
	switch code {
	case "BadDigest", "XAmzContentChecksumMismatch", "XAmzContentSHA256Mismatch", "InvalidDigest":
		return true
	}
	return false
}

// mapErr 把 S3 的「不存在」「校验不一致」映射到包内的错误。
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	code := s3Code(err)
	switch code {
	case "NoSuchKey", "NotFound", "NoSuchUpload":
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	if IsChecksumErrorCode(code) {
		return fmt.Errorf("%w: %v", ErrChecksumMismatch, err)
	}
	var re interface{ HTTPStatusCode() int }
	if errors.As(err, &re) && re.HTTPStatusCode() == http.StatusNotFound {
		return fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	return err
}

// ---------- 校验值 ----------

// SHA256HexToBase64 十六进制 SHA-256 → S3 用的 base64；格式不对时返回空。
func SHA256HexToBase64(h string) string {
	raw, err := hex.DecodeString(strings.TrimSpace(h))
	if err != nil || len(raw) != 32 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// SHA256Base64ToHex S3 返回的 base64 SHA-256 → 十六进制。组合校验（形如 xxx-3）返回空：那不是整文件的 SHA-256。
func SHA256Base64ToHex(b string) string {
	if b == "" || strings.Contains(b, "-") {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(b)
	if err != nil || len(raw) != 32 {
		return ""
	}
	return hex.EncodeToString(raw)
}

// ---------- 写入参数 ----------

func (s *S3Storage) putParams(o PutOptions) (cls types.StorageClass, sse types.ServerSideEncryption, kms *string) {
	c := o.StorageClass
	if c == "" {
		c = s.cfg.StorageClass
	}
	mode, key := o.SSE, o.KMSKeyID
	if mode == "" {
		mode, key = s.cfg.SSE, s.cfg.KMSKeyID
	}
	if key != "" {
		kms = aws.String(key)
	}
	return types.StorageClass(c), types.ServerSideEncryption(mode), kms
}

func strPtr(v string) *string {
	if v == "" {
		return nil
	}
	return aws.String(v)
}

// unsignedPayload 流式上传不先算整份内容的哈希（HTTPS 下用 UNSIGNED-PAYLOAD），否则 SDK 要求可回退的 Body。
var unsignedPayload = s3.WithAPIOptions(v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware)

// ---------- Storage ----------

// Put 写入对象。size 未知时先落临时文件；超过 5 GiB 时服务端自动分片。
func (s *S3Storage) Put(ctx context.Context, key string, r io.Reader, size int64, opts ...PutOption) error {
	o := ApplyPutOptions(opts)
	if size < 0 {
		f, n, err := spool(r)
		if err != nil {
			return err
		}
		defer func() { f.Close(); os.Remove(f.Name()) }()
		r, size = f, n
	}
	if size > MaxSinglePut {
		return s.putMultipart(ctx, key, r, size, o)
	}
	cls, sse, kms := s.putParams(o)
	in := &s3.PutObjectInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key)), Body: r,
		ContentLength: aws.Int64(size), ContentType: strPtr(o.ContentType), CacheControl: strPtr(o.CacheControl),
		ContentDisposition: strPtr(o.ContentDisposition), StorageClass: cls, ServerSideEncryption: sse, SSEKMSKeyId: kms,
	}
	in.Metadata, in.ContentEncoding = o.Metadata, strPtr(o.ContentEncoding)
	if b := SHA256HexToBase64(o.ChecksumSHA256); b != "" {
		in.ChecksumSHA256 = aws.String(b)
	}
	_, err := s.client.PutObject(ctx, in, unsignedPayload)
	return mapErr(err)
}

// putMultipart 服务端分片上传（>5 GiB）。
func (s *S3Storage) putMultipart(ctx context.Context, key string, r io.Reader, size int64, o PutOptions) error {
	id, err := s.CreateMultipart(ctx, key, func(p *PutOptions) { *p = o; p.ChecksumSHA256 = "" })
	if err != nil {
		return err
	}
	var parts []Part
	for n := int32(1); size > 0; n++ {
		chunk := min(serverPartSize, size)
		f, got, sum, err := spoolHashed(io.LimitReader(r, chunk))
		if err != nil {
			s.AbortMultipart(ctx, key, id)
			return err
		}
		if got != chunk {
			f.Close()
			os.Remove(f.Name())
			s.AbortMultipart(ctx, key, id)
			return io.ErrUnexpectedEOF
		}
		p, err := s.UploadPart(ctx, key, id, n, f, got, sum)
		f.Close()
		os.Remove(f.Name())
		if err != nil {
			s.AbortMultipart(ctx, key, id)
			return err
		}
		parts = append(parts, p)
		size -= got
	}
	_, err = s.CompleteMultipart(ctx, key, id, parts)
	return err
}

func (s *S3Storage) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	return s.OpenRange(ctx, key, 0, -1)
}

func (s *S3Storage) OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	if s.edgeOneDownloads() || s.cosEndpoint() {
		return s.openCDNRange(ctx, key, off, n)
	}
	in := &s3.GetObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key))}
	switch {
	case n == 0:
		return io.NopCloser(strings.NewReader("")), nil
	case n > 0:
		in.Range = aws.String(fmt.Sprintf("bytes=%d-%d", off, off+n-1))
	case off > 0:
		in.Range = aws.String(fmt.Sprintf("bytes=%d-", off))
	}
	out, err := s.client.GetObject(ctx, in)
	if err != nil {
		if s3Code(err) == "InvalidRange" {
			return io.NopCloser(strings.NewReader("")), nil
		}
		return nil, mapErr(err)
	}
	return out.Body, nil
}

func (s *S3Storage) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	in := &s3.HeadObjectInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key)), ChecksumMode: types.ChecksumModeEnabled,
	}
	if s.cfg.Compatible {
		in.ChecksumMode = ""
	}
	out, err := s.client.HeadObject(ctx, in)
	if err != nil {
		return ObjectInfo{}, mapErr(err)
	}
	info := ObjectInfo{Key: key, Size: aws.ToInt64(out.ContentLength), ETag: strings.Trim(aws.ToString(out.ETag), `"`),
		ContentType: aws.ToString(out.ContentType), ChecksumSHA256: SHA256Base64ToHex(aws.ToString(out.ChecksumSHA256)),
		StorageClass: string(out.StorageClass)}
	info.CacheControl, info.ContentDisposition, info.ContentEncoding, info.Metadata = aws.ToString(out.CacheControl), aws.ToString(out.ContentDisposition), aws.ToString(out.ContentEncoding), out.Metadata
	if out.LastModified != nil {
		info.ModTime = *out.LastModified
	}
	return info, nil
}

// Copy 服务端复制。≤5 GiB 时要求 S3 按 SHA-256 重算：结果是单段对象，ChecksumSHA256 就是整文件的 SHA-256；
// 更大的对象只能分片复制，结果没有整文件校验值（ChecksumSHA256 为空，需要的话调用方回读计算）。
func (s *S3Storage) Copy(ctx context.Context, src, dst string, opts ...PutOption) (ObjectInfo, error) {
	o := ApplyPutOptions(opts)
	srcInfo, err := s.Stat(ctx, src)
	if err != nil {
		return ObjectInfo{}, err
	}
	if srcInfo.Size > MaxSinglePut {
		return s.copyMultipart(ctx, src, dst, srcInfo, o)
	}
	cls, sse, kms := s.putParams(o)
	in := &s3.CopyObjectInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(dst)),
		CopySource:        aws.String(s.cfg.Bucket + "/" + url.PathEscape(s.ObjectKey(src))),
		ChecksumAlgorithm: types.ChecksumAlgorithmSha256, StorageClass: cls, ServerSideEncryption: sse, SSEKMSKeyId: kms,
	}
	if o.ContentType != "" || o.CacheControl != "" || o.ContentDisposition != "" {
		in.MetadataDirective = types.MetadataDirectiveReplace
		in.ContentType, in.CacheControl, in.ContentDisposition = strPtr(o.ContentType), strPtr(o.CacheControl), strPtr(o.ContentDisposition)
	}
	out, err := s.client.CopyObject(ctx, in)
	if err != nil {
		return ObjectInfo{}, mapErr(err)
	}
	info, err := s.Stat(ctx, dst)
	if err != nil {
		return ObjectInfo{}, err
	}
	if out.CopyObjectResult != nil {
		if h := SHA256Base64ToHex(aws.ToString(out.CopyObjectResult.ChecksumSHA256)); h != "" {
			info.ChecksumSHA256 = h
		}
	}
	return info, nil
}

// copyPartSize 分片复制每片的大小（S3 上限 5 GiB / 片、10000 片）。
const copyPartSize = 1 << 30

func (s *S3Storage) copyMultipart(ctx context.Context, src, dst string, srcInfo ObjectInfo, o PutOptions) (ObjectInfo, error) {
	if o.ContentType == "" {
		o.ContentType = srcInfo.ContentType
	}
	o.ChecksumSHA256 = ""
	id, err := s.CreateMultipart(ctx, dst, func(p *PutOptions) { *p = o })
	if err != nil {
		return ObjectInfo{}, err
	}
	source := aws.String(s.cfg.Bucket + "/" + url.PathEscape(s.ObjectKey(src)))
	var parts []Part
	for off, n := int64(0), int32(1); off < srcInfo.Size; off, n = off+copyPartSize, n+1 {
		end := min(off+copyPartSize, srcInfo.Size) - 1
		out, err := s.client.UploadPartCopy(ctx, &s3.UploadPartCopyInput{
			Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(dst)), UploadId: aws.String(id),
			PartNumber: aws.Int32(n), CopySource: source, CopySourceRange: aws.String(fmt.Sprintf("bytes=%d-%d", off, end)),
		})
		if err != nil {
			s.AbortMultipart(context.WithoutCancel(ctx), dst, id)
			return ObjectInfo{}, mapErr(err)
		}
		p := Part{Number: n, Size: end - off + 1}
		if r := out.CopyPartResult; r != nil {
			p.ETag = strings.Trim(aws.ToString(r.ETag), `"`)
			p.ChecksumSHA256 = SHA256Base64ToHex(aws.ToString(r.ChecksumSHA256))
		}
		parts = append(parts, p)
	}
	if _, err := s.CompleteMultipart(ctx, dst, id, parts); err != nil {
		s.AbortMultipart(context.WithoutCancel(ctx), dst, id)
		return ObjectInfo{}, err
	}
	info, err := s.Stat(ctx, dst)
	info.ChecksumSHA256 = "" // 分片对象的校验值是各片的组合，不是整文件的 SHA-256
	return info, err
}

func (s *S3Storage) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key))})
	if err = mapErr(err); errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// Walk 遍历 prefix 下的对象（Lister）。
func (s *S3Storage) Walk(ctx context.Context, prefix string, fn func(ObjectInfo) error) error {
	p := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.cfg.Bucket), Prefix: aws.String(s.ObjectKey(prefix)),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return mapErr(err)
		}
		for _, obj := range page.Contents {
			info := ObjectInfo{Key: s.logicalKey(aws.ToString(obj.Key)), Size: aws.ToInt64(obj.Size),
				ETag: strings.Trim(aws.ToString(obj.ETag), `"`), StorageClass: string(obj.StorageClass)}
			if obj.LastModified != nil {
				info.ModTime = *obj.LastModified
			}
			if err := fn(info); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---------- Multipart ----------

func presigned(r *v4.PresignedHTTPRequest, ttl time.Duration) PresignedRequest {
	h := map[string]string{}
	for k, v := range r.SignedHeader {
		switch strings.ToLower(k) {
		case "host", "content-length":
			continue // 浏览器 / 客户端自己会带，且不能手动设置
		}
		if len(v) > 0 {
			h[k] = v[0]
		}
	}
	return PresignedRequest{URL: r.URL, Method: r.Method, Headers: h, ExpiresIn: ttl}
}

func (s *S3Storage) PresignPut(ctx context.Context, key string, size int64, ttl time.Duration, opts ...PutOption) (PresignedRequest, error) {
	o := ApplyPutOptions(opts)
	if size > MaxSinglePut {
		return PresignedRequest{}, fmt.Errorf("单次上传最大 5 GiB，这个文件需要分片上传")
	}
	cls, sse, kms := s.putParams(o)
	in := &s3.PutObjectInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key)), ContentLength: aws.Int64(size),
		ContentType: strPtr(o.ContentType), CacheControl: strPtr(o.CacheControl), ContentDisposition: strPtr(o.ContentDisposition),
		StorageClass: cls, ServerSideEncryption: sse, SSEKMSKeyId: kms,
	}
	if b := SHA256HexToBase64(o.ChecksumSHA256); b != "" {
		in.ChecksumSHA256 = aws.String(b)
	}
	r, err := s.presign.PresignPutObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return PresignedRequest{}, err
	}
	return presigned(r, ttl), nil
}

func (s *S3Storage) CreateMultipart(ctx context.Context, key string, opts ...PutOption) (string, error) {
	o := ApplyPutOptions(opts)
	cls, sse, kms := s.putParams(o)
	in := &s3.CreateMultipartUploadInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key)), ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
		ContentType: strPtr(o.ContentType), CacheControl: strPtr(o.CacheControl), ContentDisposition: strPtr(o.ContentDisposition),
		StorageClass: cls, ServerSideEncryption: sse, SSEKMSKeyId: kms,
	}
	in.Metadata, in.ContentEncoding = o.Metadata, strPtr(o.ContentEncoding)
	if s.cfg.Compatible {
		in.ChecksumAlgorithm = ""
	}
	out, err := s.client.CreateMultipartUpload(ctx, in)
	if err != nil {
		return "", mapErr(err)
	}
	return aws.ToString(out.UploadId), nil
}

func (s *S3Storage) PresignPart(ctx context.Context, key, uploadID string, n int32, size int64, sha256Hex string, ttl time.Duration) (PresignedRequest, error) {
	in := &s3.UploadPartInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key)), UploadId: aws.String(uploadID),
		PartNumber: aws.Int32(n), ContentLength: aws.Int64(size),
	}
	if b := SHA256HexToBase64(sha256Hex); b != "" {
		in.ChecksumSHA256 = aws.String(b)
	}
	r, err := s.presign.PresignUploadPart(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return PresignedRequest{}, err
	}
	return presigned(r, ttl), nil
}

func (s *S3Storage) UploadPart(ctx context.Context, key, uploadID string, n int32, r io.Reader, size int64, sha256Hex string) (Part, error) {
	if s.cfg.Compatible {
		sha256Hex = ""
	}
	in := &s3.UploadPartInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key)), UploadId: aws.String(uploadID),
		PartNumber: aws.Int32(n), ContentLength: aws.Int64(size), Body: r,
	}
	if b := SHA256HexToBase64(sha256Hex); b != "" {
		in.ChecksumSHA256 = aws.String(b)
	}
	out, err := s.client.UploadPart(ctx, in, unsignedPayload)
	if err != nil {
		return Part{}, mapErr(err)
	}
	return Part{Number: n, ETag: strings.Trim(aws.ToString(out.ETag), `"`), Size: size,
		ChecksumSHA256: firstNonEmpty(SHA256Base64ToHex(aws.ToString(out.ChecksumSHA256)), strings.ToLower(sha256Hex))}, nil
}

func (s *S3Storage) ListParts(ctx context.Context, key, uploadID string) ([]Part, error) {
	var parts []Part
	var marker *string
	for {
		out, err := s.client.ListParts(ctx, &s3.ListPartsInput{
			Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key)), UploadId: aws.String(uploadID),
			PartNumberMarker: marker,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		for _, p := range out.Parts {
			parts = append(parts, Part{Number: aws.ToInt32(p.PartNumber), ETag: strings.Trim(aws.ToString(p.ETag), `"`),
				Size: aws.ToInt64(p.Size), ChecksumSHA256: SHA256Base64ToHex(aws.ToString(p.ChecksumSHA256))})
		}
		if !aws.ToBool(out.IsTruncated) || out.NextPartNumberMarker == nil {
			break
		}
		marker = out.NextPartNumberMarker
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].Number < parts[j].Number })
	return parts, nil
}

func (s *S3Storage) CompleteMultipart(ctx context.Context, key, uploadID string, parts []Part) (ObjectInfo, error) {
	sorted := append([]Part(nil), parts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Number < sorted[j].Number })
	done := make([]types.CompletedPart, 0, len(sorted))
	for _, p := range sorted {
		cp := types.CompletedPart{ETag: aws.String(`"` + strings.Trim(p.ETag, `"`) + `"`), PartNumber: aws.Int32(p.Number)}
		if b := SHA256HexToBase64(p.ChecksumSHA256); b != "" {
			cp.ChecksumSHA256 = aws.String(b)
		}
		done = append(done, cp)
	}
	_, err := s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key)), UploadId: aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: done},
	})
	if err != nil {
		return ObjectInfo{}, mapErr(err)
	}
	return s.Stat(ctx, key)
}

func (s *S3Storage) AbortMultipart(ctx context.Context, key, uploadID string) error {
	_, err := s.client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{
		Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key)), UploadId: aws.String(uploadID),
	})
	if err = mapErr(err); errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// ---------- URLSigner ----------

// SignGet 签下载地址：配了 CloudFront 用 CloudFront 罐装策略，否则用 S3 预签名 GET。
func (s *S3Storage) SignGet(ctx context.Context, key string, o SignOptions) (SignedURL, error) {
	if o.TTL <= 0 {
		o.TTL = 10 * time.Minute
	}
	now := time.Now()
	exp := ExpiryOf(now, o.TTL, o.Quantize)
	query := dispositionQuery(o)
	if s.edgeOneDownloads() || s.cosEndpoint() {
		if s.cdn == nil {
			return SignedURL{}, ErrCDNRequired
		}
		// COS 输出必须经 CDN，旧场景或安装包的 ForceS3 也不允许绕过。
		o.ForceS3 = false
	}
	if s.cdn != nil && !o.ForceS3 {
		u, err := s.cdn.Sign(s.ObjectKey(key), query, exp)
		if err != nil {
			return SignedURL{}, err
		}
		return SignedURL{URL: u, ExpiresAt: exp, Via: s.cdn.Provider()}, nil
	}
	in := &s3.GetObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(s.ObjectKey(key))}
	if o.Disposition != "" {
		in.ResponseContentDisposition = aws.String(ContentDisposition(o.Disposition, o.Filename))
	}
	if o.ContentType != "" {
		in.ResponseContentType = aws.String(o.ContentType)
	}
	r, err := s.presign.PresignGetObject(ctx, in, s3.WithPresignExpires(exp.Sub(now)))
	if err != nil {
		return SignedURL{}, err
	}
	return SignedURL{URL: r.URL, ExpiresAt: exp, Via: "s3"}, nil
}

// SignPrefix 通配签名：只有 CloudFront 支持。
func (s *S3Storage) SignPrefix(ctx context.Context, prefix string, ttl time.Duration) (string, string, time.Time, error) {
	if s.cdn == nil {
		return "", "", time.Time{}, ErrUnsupported
	}
	exp := ExpiryOf(time.Now(), ttl, 0)
	base, q, err := s.cdn.SignPrefix(s.ObjectKey(prefix), exp)
	return base, q, exp, err
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
