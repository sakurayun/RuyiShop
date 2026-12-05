package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/pointshop/backend/internal/pkg/storage"
)

// 「测试连接」：用页面上的（未保存的）设置真实地跑一遍上传、下载、签名、CORS，结果逐项返回。
// 测试对象写在 tmp/_conntest/<随机>/ 下，测完删除。「写入校验 SHA-256」的结论会落库（见 storage_checksum_trust.go）。

type StorageTestResult struct {
	Check  string `json:"check"`
	Level  string `json:"level"` // ok / warn / fail / skip
	Ms     int64  `json:"ms"`
	Detail string `json:"detail"`
}

type storageTester struct {
	ctx     context.Context
	st      StorageSettings
	s3      *storage.S3Storage
	http    *http.Client
	prefix  string
	results []StorageTestResult
}

func (t *storageTester) add(check, level, detail string, start time.Time) {
	t.results = append(t.results, StorageTestResult{Check: check, Level: level, Ms: time.Since(start).Milliseconds(), Detail: detail})
}

// TestStorage 跑测试；candidate 为页面上的设置（已合并保存过的密钥），operator 记入校验结论的更新人。
// 「写入校验 SHA-256」的结论按 candidate 的 S3 后端指纹落库（见 storage_checksum_trust.go）：
// 只有当前生效的 S3 设置与测试的这组一致时，它才影响单次直传完成时是否回读。
func (s *StorageSettingsService) TestStorage(ctx context.Context, candidate StorageSettings, operator uint) []StorageTestResult {
	t := &storageTester{ctx: ctx, st: candidate, http: &http.Client{Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	start := time.Now()
	if !candidate.S3.Enabled {
		t.add("S3", "skip", "S3 没有启用", start)
		return t.results
	}
	if err := validateStorageSettings(candidate); err != nil {
		t.add("设置校验", "fail", err.Error(), start)
		return t.results
	}
	backend, err := BuildS3Backend(ctx, candidate)
	if err != nil {
		t.add("建立客户端", "fail", err.Error(), start)
		return t.results
	}
	t.s3 = backend
	var rnd [6]byte
	rand.Read(rnd[:])
	t.prefix = "tmp/_conntest/" + hex.EncodeToString(rnd[:]) + "/"
	defer t.cleanup()

	if !t.bucket() {
		return t.results
	}
	probe := t.checksumEnforced()
	if err := s.recordChecksumProbe(ctx, probe, operator); err != nil {
		t.add("记录校验结论", "fail", "结论没有保存（"+err.Error()+"）；单次直传完成时仍由服务端回读校验", time.Now())
	}
	single := t.presignedSingle()
	t.multipart()
	if candidate.CloudFront.Enabled && single != "" {
		t.cloudfront(single)
	}
	if candidate.EdgeOne.Domain != "" && single != "" {
		t.edgeone(single)
	}
	t.cors()
	return t.results
}

func (t *storageTester) edgeone(key string) {
	cdn := t.s3.CDN()
	if cdn == nil {
		return
	}
	for _, test := range []struct {
		name    string
		expires time.Time
		signed  bool
		status  int
	}{
		{"EdgeOne 签名下载", time.Now().Add(time.Minute), true, 200},
		{"EdgeOne 拒绝过期签名", time.Now().Add(-time.Minute), true, 403},
		{"EdgeOne 拒绝未签名请求", time.Time{}, false, 403},
	} {
		start := time.Now()
		u := cdn.URL(t.s3.ObjectKey(key), nil)
		var err error
		if test.signed {
			u, err = cdn.Sign(t.s3.ObjectKey(key), nil, test.expires)
		}
		if err == nil {
			_, err = t.get(u, nil, test.status)
		}
		if err != nil {
			t.add(test.name, "fail", err.Error(), start)
		} else {
			t.add(test.name, "ok", "状态码符合预期", start)
		}
	}
}

func (t *storageTester) cleanup() {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.ctx), 30*time.Second)
	defer cancel()
	_ = t.s3.Walk(ctx, t.prefix, func(o storage.ObjectInfo) error { return t.s3.Delete(ctx, o.Key) })
}

func (t *storageTester) bucket() bool {
	start := time.Now()
	out, err := t.s3.Client().HeadBucket(t.ctx, &s3.HeadBucketInput{Bucket: aws.String(t.s3.Bucket())})
	if err != nil {
		t.add("凭据与桶", "fail", "HeadBucket 失败："+err.Error(), start)
		return false
	}
	detail := "桶可访问"
	if out.BucketRegion != nil && *out.BucketRegion != "" && *out.BucketRegion != t.st.S3.Region {
		t.add("凭据与桶", "warn", fmt.Sprintf("桶实际在 %s，设置填的是 %s", *out.BucketRegion, t.st.S3.Region), start)
		return true
	}
	t.add("凭据与桶", "ok", detail, start)
	return true
}

// checksumEnforced 故意给错 SHA-256，存储应拒绝写入。服务端 SDK 写入与网页直传用的预签名单次 PUT 各试一次，
// 两条都拒绝才算「存储会校验」（NV-22：单次直传完成时据此决定是否信任 HEAD 报的校验值、免去回读）。
// 返回要落库的结论；测试对象都在 t.prefix 下，各自删除，最后整个前缀再清一遍。
func (t *storageTester) checksumEnforced() storageChecksumProbe {
	const check = "写入校验 SHA-256"
	start := time.Now()
	p := storageChecksumProbe{Fingerprint: t.s3.Fingerprint(), TestedAt: time.Now()}
	body, wrong := []byte("abc"), hexSHA([]byte("abd"))

	var serverErr error
	key := t.prefix + "bad-digest"
	err := t.s3.Put(t.ctx, key, bytes.NewReader(body), int64(len(body)), storage.WithChecksumSHA256(wrong))
	switch {
	case errors.Is(err, storage.ErrChecksumMismatch):
		p.ServerPut = probeRejected
	case err == nil:
		p.ServerPut = probeAccepted
	default:
		p.ServerPut, serverErr = probeError, err
	}
	_ = t.s3.Delete(context.WithoutCancel(t.ctx), key)

	var presignedErr error
	p.PresignedPut, presignedErr = t.presignedBadDigest(body, wrong)
	p.Enforcing = p.ServerPut == probeRejected && p.PresignedPut == probeRejected

	const readBack = "单次直传完成后由服务端回读校验（每次多读一遍对象）"
	switch {
	case p.Enforcing:
		t.add(check, "ok", "内容与声明的 SHA-256 不一致时，服务端写入和网页直传用的预签名上传都被存储拒绝。"+
			"已按当前这组 S3 设置记下：单次直传完成时直接采用存储校验过的值，不再回读；改动 S3 设置后需要重新测试", start)
	case serverErr != nil || presignedErr != nil:
		var parts []string
		if serverErr != nil {
			parts = append(parts, "服务端写入："+serverErr.Error())
		}
		if presignedErr != nil {
			parts = append(parts, "预签名上传："+presignedErr.Error())
		}
		t.add(check, "fail", strings.Join(parts, "；")+"。无法确认存储会校验，"+readBack, start)
	case p.ServerPut == probeRejected:
		t.add(check, "warn", "服务端写入会校验，但预签名上传收下了与声明的 SHA-256 不一致的内容；"+readBack, start)
	case p.PresignedPut == probeRejected:
		t.add(check, "warn", "预签名上传会校验，但服务端写入收下了与声明的 SHA-256 不一致的内容；"+readBack, start)
	default:
		t.add(check, "warn", "存储没有校验 SHA-256（兼容存储常见）；"+readBack, start)
	}
	return p
}

// presignedBadDigest 与网页直传相同的方式（预签名单次 PUT，签名里带 x-amz-checksum-sha256）上传与声明不符的内容。
// 存储返回校验类错误码、且对象确实没有写入才算拒绝；收下（2xx 或对象存在）算接受；其余无法判断。
func (t *storageTester) presignedBadDigest(body []byte, wrong string) (string, error) {
	key := t.prefix + "bad-digest-presigned"
	defer func() { _ = t.s3.Delete(context.WithoutCancel(t.ctx), key) }()
	req, err := t.s3.PresignPut(t.ctx, key, int64(len(body)), 5*time.Minute, storage.WithContentType("text/plain"),
		storage.WithChecksumSHA256(wrong))
	if err != nil {
		return probeError, err
	}
	status, resp, err := t.exchange(req.Method, req.URL, req.Headers, body)
	if err != nil {
		return probeError, err
	}
	_, statErr := t.s3.Stat(t.ctx, key)
	switch {
	case status/100 == 2 || statErr == nil:
		return probeAccepted, nil
	case !errors.Is(statErr, storage.ErrNotFound):
		return probeError, fmt.Errorf("无法确认对象有没有写入：%v", statErr)
	case storage.IsChecksumErrorCode(s3ErrorCode(resp)):
		return probeRejected, nil
	}
	return probeError, fmt.Errorf("HTTP %d：%s", status, strings.TrimSpace(string(resp[:min(len(resp), 300)])))
}

// s3ErrorCode S3 错误响应体（<Error><Code>…</Code>…）里的错误码。
func s3ErrorCode(body []byte) string {
	var e struct {
		Code string `xml:"Code"`
	}
	if xml.Unmarshal(body, &e) != nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

func hexSHA(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// presignedSingle 预签名 PUT → 回读；返回测试对象的 key（给 CloudFront 测试用）。
func (t *storageTester) presignedSingle() string {
	start := time.Now()
	body := []byte("pointshop storage connectivity test " + time.Now().Format(time.RFC3339Nano))
	key := t.prefix + "single.txt"
	req, err := t.s3.PresignPut(t.ctx, key, int64(len(body)), 5*time.Minute, storage.WithContentType("text/plain"), storage.WithChecksumSHA256(hexSHA(body)))
	if err != nil {
		t.add("预签名上传（单次）", "fail", err.Error(), start)
		return ""
	}
	resp, err := t.send(req.Method, req.URL, req.Headers, body)
	if err != nil {
		t.add("预签名上传（单次）", "fail", err.Error(), start)
		return ""
	}
	t.skew(resp)
	info, err := t.s3.Stat(t.ctx, key)
	if err != nil || info.Size != int64(len(body)) {
		t.add("预签名上传（单次）", "fail", fmt.Sprintf("上传后读不到对象：%v", err), start)
		return ""
	}
	t.add("预签名上传（单次）", "ok", "浏览器 / 客户端可以用签名地址直接上传", start)

	start = time.Now()
	signed, err := t.s3PresignedGet(key)
	if err == nil {
		var got []byte
		got, err = t.get(signed, nil, http.StatusOK)
		if err == nil && !bytes.Equal(got, body) {
			err = errors.New("下载内容与上传的不一致")
		}
	}
	if err != nil {
		t.add("预签名下载（S3）", "fail", err.Error(), start)
	} else {
		t.add("预签名下载（S3）", "ok", "S3 预签名下载地址可用", start)
	}
	return key
}

// s3PresignedGet 复用业务下载策略，COS 测试也必须经过 CDN。
func (t *storageTester) s3PresignedGet(key string) (string, error) {
	r, err := t.s3.SignGet(t.ctx, key, storage.SignOptions{TTL: 5 * time.Minute})
	if err != nil {
		return "", err
	}
	return r.URL, nil
}

func (t *storageTester) send(method, url string, headers map[string]string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(t.ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := t.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return resp, fmt.Errorf("HTTP %d：%s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return resp, nil
}

// exchange 发请求，返回状态码与响应体前 4 KiB（不把非 2xx 当错误；网络错误才返回 error）。
func (t *storageTester) exchange(method, url string, headers map[string]string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(t.ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := t.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	return resp.StatusCode, b, nil
}

func (t *storageTester) get(url string, headers map[string]string, want int) ([]byte, error) {
	req, err := http.NewRequestWithContext(t.ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := t.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != want {
		return b, fmt.Errorf("HTTP %d（期望 %d）：%s", resp.StatusCode, want, strings.TrimSpace(string(b[:min(len(b), 300)])))
	}
	return b, nil
}

func (t *storageTester) skew(resp *http.Response) {
	start := time.Now()
	d, err := http.ParseTime(resp.Header.Get("Date"))
	if err != nil {
		return
	}
	diff := time.Since(d).Round(time.Second)
	if diff < 0 {
		diff = -diff
	}
	switch {
	case diff > 5*time.Minute:
		t.add("服务器时钟", "fail", fmt.Sprintf("与存储相差 %s，签名会失效，请校准服务器时间（NTP）", diff), start)
	case diff > 30*time.Second:
		t.add("服务器时钟", "warn", fmt.Sprintf("与存储相差 %s，建议开启 NTP 校时", diff), start)
	default:
		t.add("服务器时钟", "ok", fmt.Sprintf("与存储相差 %s", diff), start)
	}
}

// multipart 两片的预签名分片上传 → ListParts → 完成 → 带 SHA-256 复制（得到整文件校验值）。
func (t *storageTester) multipart() {
	start := time.Now()
	key := t.prefix + "staging.bin"
	p1 := make([]byte, 5<<20)
	rand.Read(p1)
	p2 := []byte("tail")
	whole := append(append([]byte{}, p1...), p2...)
	id, err := t.s3.CreateMultipart(t.ctx, key)
	if err != nil {
		t.add("预签名分片上传", "fail", err.Error(), start)
		return
	}
	for i, part := range [][]byte{p1, p2} {
		req, err := t.s3.PresignPart(t.ctx, key, id, int32(i+1), int64(len(part)), hexSHA(part), 5*time.Minute)
		if err == nil {
			_, err = t.send(req.Method, req.URL, req.Headers, part)
		}
		if err != nil {
			_ = t.s3.AbortMultipart(t.ctx, key, id)
			t.add("预签名分片上传", "fail", fmt.Sprintf("第 %d 片：%v", i+1, err), start)
			return
		}
	}
	parts, err := t.s3.ListParts(t.ctx, key, id)
	if err == nil && len(parts) != 2 {
		err = fmt.Errorf("存储只记录了 %d 片", len(parts))
	}
	if err == nil {
		_, err = t.s3.CompleteMultipart(t.ctx, key, id, parts)
	}
	if err != nil {
		_ = t.s3.AbortMultipart(t.ctx, key, id)
		t.add("预签名分片上传", "fail", err.Error(), start)
		return
	}
	t.add("预签名分片上传", "ok", "分片直传、列出分片、完成上传都正常", start)

	start = time.Now()
	info, err := t.s3.Copy(t.ctx, key, t.prefix+"final.bin")
	switch {
	case err != nil:
		t.add("复制并校验整文件 SHA-256", "fail", err.Error(), start)
	case info.ChecksumSHA256 == "":
		t.add("复制并校验整文件 SHA-256", "warn", "复制成功，但存储没有返回整文件 SHA-256；分片上传完成后会由服务端回读校验（多一次流量）", start)
	case info.ChecksumSHA256 != hexSHA(whole):
		t.add("复制并校验整文件 SHA-256", "fail", "存储返回的 SHA-256 与内容不一致", start)
	default:
		t.add("复制并校验整文件 SHA-256", "ok", "分片上传的文件复制后由 S3 算出整文件 SHA-256，无需回读", start)
	}
}

func (t *storageTester) cloudfront(key string) {
	cdn := t.s3.CDN()
	start := time.Now()
	signed, err := t.s3.SignGet(t.ctx, key, storage.SignOptions{TTL: 5 * time.Minute})
	if err == nil {
		_, err = t.get(signed.URL, nil, http.StatusOK)
	}
	if err != nil {
		t.add("CloudFront 签名下载", "fail", err.Error()+"（检查分发的源、OAC 桶策略、受信任密钥组）", start)
		return
	}
	t.add("CloudFront 签名下载", "ok", "签名地址可以下载", start)

	start = time.Now()
	if _, err := t.get(cdn.URL(t.s3.ObjectKey(key), nil), nil, http.StatusForbidden); err != nil {
		t.add("CloudFront 拒绝未签名请求", "warn", "未签名地址没有被拒绝："+err.Error()+"（分发的行为需要限制查看器访问 = 受信任密钥组）", start)
	} else {
		t.add("CloudFront 拒绝未签名请求", "ok", "未签名地址返回 403", start)
	}

	start = time.Now()
	if _, err := t.get(signed.URL, map[string]string{"Range": "bytes=0-9"}, http.StatusPartialContent); err != nil {
		t.add("CloudFront 分段下载", "warn", err.Error(), start)
	} else {
		t.add("CloudFront 分段下载", "ok", "支持 Range（断点续传）", start)
	}

	start = time.Now()
	base, q, _, err := t.s3.SignPrefix(t.ctx, t.prefix, 5*time.Minute)
	if err == nil {
		_, err = t.get(base+"single.txt?"+q, nil, http.StatusOK)
	}
	if err != nil {
		t.add("CloudFront 通配签名", "fail", err.Error(), start)
	} else {
		t.add("CloudFront 通配签名", "ok", "同一组签名参数可以下载前缀下的任意文件（补丁更新用）", start)
	}

	start = time.Now()
	disp, err := t.s3.SignGet(t.ctx, key, storage.SignOptions{TTL: 5 * time.Minute, Disposition: "attachment", Filename: "测试.txt"})
	if err == nil {
		var resp *http.Response
		req, _ := http.NewRequestWithContext(t.ctx, http.MethodGet, disp.URL, nil)
		if resp, err = t.http.Do(req); err == nil {
			resp.Body.Close()
			switch {
			case resp.StatusCode != http.StatusOK:
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			case !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment"):
				err = errors.New("响应没有带上 attachment（缓存策略需要把 response-content-disposition 加入缓存键并转发给源）")
			}
		}
	}
	if err != nil {
		t.add("CloudFront 下载文件名", "warn", err.Error(), start)
	} else {
		t.add("CloudFront 下载文件名", "ok", "可以指定下载时的文件名", start)
	}
}

// cors 预检：网页端直传 S3（PUT）与从 CloudFront 读取（GET）。
func (t *storageTester) cors() {
	if len(t.st.CORSOrigins) == 0 {
		t.add("CORS", "skip", "没有填写网页来源，跳过 CORS 检查", time.Now())
		return
	}
	putReq, err := t.s3.PresignPut(t.ctx, t.prefix+"cors.txt", 1, 5*time.Minute, storage.WithContentType("text/plain"), storage.WithChecksumSHA256(hexSHA([]byte("x"))))
	if err != nil {
		return
	}
	for _, origin := range t.st.CORSOrigins {
		start := time.Now()
		headers := []string{}
		for k := range putReq.Headers {
			headers = append(headers, strings.ToLower(k))
		}
		if err := t.preflight(putReq.URL, origin, "PUT", strings.Join(headers, ",")); err != nil {
			t.add("S3 CORS（"+origin+"）", "fail", err.Error()+"（桶的 CORS 需要允许这个来源的 PUT，并暴露 ETag）", start)
		} else {
			t.add("S3 CORS（"+origin+"）", "ok", "网页可以直传", start)
		}
		if cdn := t.s3.CDN(); cdn != nil {
			start = time.Now()
			signed, err := t.s3.SignGet(t.ctx, t.prefix+"single.txt", storage.SignOptions{TTL: 5 * time.Minute})
			if err == nil {
				err = t.corsGet(signed.URL, origin)
			}
			if err != nil {
				t.add("CloudFront CORS（"+origin+"）", "warn", err.Error()+"（需要给分发配置 CORS 响应头策略）", start)
			} else {
				t.add("CloudFront CORS（"+origin+"）", "ok", "网页可以读取 CDN 上的文件", start)
			}
		}
	}
}

func (t *storageTester) preflight(url, origin, method, headers string) error {
	req, _ := http.NewRequestWithContext(t.ctx, http.MethodOptions, url, nil)
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", method)
	if headers != "" {
		req.Header.Set("Access-Control-Request-Headers", headers)
	}
	resp, err := t.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	allow := resp.Header.Get("Access-Control-Allow-Origin")
	if resp.StatusCode/100 != 2 || (allow != "*" && allow != origin) {
		return fmt.Errorf("预检 HTTP %d，Allow-Origin=%q", resp.StatusCode, allow)
	}
	return nil
}

func (t *storageTester) corsGet(url, origin string) error {
	req, _ := http.NewRequestWithContext(t.ctx, http.MethodGet, url, nil)
	req.Header.Set("Origin", origin)
	resp, err := t.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	allow := resp.Header.Get("Access-Control-Allow-Origin")
	if allow != "*" && allow != origin {
		return fmt.Errorf("响应缺少 Access-Control-Allow-Origin（HTTP %d）", resp.StatusCode)
	}
	return nil
}
