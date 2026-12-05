package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrCDNRequired = errors.New("COS 文件下载必须配置 CDN，禁止源站直出")

func (s *S3Storage) edgeOneDownloads() bool { return s.cdn != nil && s.cdn.Provider() == "edgeone" }

func (s *S3Storage) cosEndpoint() bool {
	for _, endpoint := range []string{s.cfg.Endpoint, s.cfg.PublicEndpoint} {
		u, err := url.Parse(endpoint)
		if err != nil {
			continue
		}
		host := strings.ToLower(u.Hostname())
		if strings.HasSuffix(host, ".myqcloud.com") && (strings.HasPrefix(host, "cos.") || strings.Contains(host, ".cos.")) {
			return true
		}
	}
	return false
}

// 服务器转发、打包、水印及工程读取也从 CDN 获取正文；重定向和失败均不回退 COS。
var cdnReadClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (s *S3Storage) openCDNRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	if n == 0 {
		return io.NopCloser(strings.NewReader("")), nil
	}
	if off < 0 {
		return nil, errors.New("文件读取偏移不能为负数")
	}
	if s.cdn == nil {
		return nil, ErrCDNRequired
	}
	u, err := s.SignGet(ctx, key, SignOptions{TTL: 2 * time.Hour, Quantize: 5 * time.Minute})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.URL, nil)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+n-1))
	} else if off > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
	}
	res, err := cdnReadClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusNotFound {
		res.Body.Close()
		return nil, ErrNotFound
	}
	if res.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		res.Body.Close()
		return io.NopCloser(strings.NewReader("")), nil
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		res.Body.Close()
		return nil, fmt.Errorf("CDN 读取失败（HTTP %d），禁止回退 COS", res.StatusCode)
	}
	if req.Header.Get("Range") != "" && res.StatusCode != http.StatusPartialContent {
		res.Body.Close()
		return nil, errors.New("CDN 未按 Range 返回文件片段")
	}
	if res.StatusCode == http.StatusPartialContent {
		parts := strings.Split(strings.TrimPrefix(res.Header.Get("Content-Range"), "bytes "), "/")
		valid := len(parts) == 2 && strings.HasPrefix(res.Header.Get("Content-Range"), "bytes ")
		if valid {
			bounds := strings.Split(parts[0], "-")
			valid = len(bounds) == 2
			if valid {
				start, e1 := strconv.ParseInt(bounds[0], 10, 64)
				end, e2 := strconv.ParseInt(bounds[1], 10, 64)
				valid = e1 == nil && e2 == nil && start == off && end >= start && (n < 0 || end-start < n)
			}
		}
		if !valid {
			res.Body.Close()
			return nil, errors.New("CDN 返回了不匹配的 Content-Range")
		}
	}
	return res.Body, nil
}
