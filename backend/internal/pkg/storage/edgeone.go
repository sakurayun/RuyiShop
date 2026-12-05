package storage

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// DownloadCDN 保持对象存储与 CDN 提供商分离；目录签名是可选能力。
type DownloadCDN interface {
	Domain() string
	KeyPairID() string
	Provider() string
	URL(string, url.Values) string
	Sign(string, url.Values, time.Time) (string, error)
	SignPrefix(string, time.Time) (string, string, error)
}

type EdgeOneConfig struct {
	Domain     string
	SecretKey  string
	TTLSeconds int64
}

// EdgeOneSigner 实现官方 Type A；密钥只驻留服务端。
type EdgeOneSigner struct {
	base, key string
	ttl       int64
}

func NewEdgeOneSigner(c EdgeOneConfig) (*EdgeOneSigner, error) {
	d := strings.TrimPrefix(strings.TrimSpace(c.Domain), "https://")
	u, err := url.Parse("https://" + d)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" {
		return nil, errors.New("EdgeOne 下载域名无效")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9]{6,40}$`).MatchString(c.SecretKey) {
		return nil, errors.New("EdgeOne 密钥需要 6–40 位字母或数字")
	}
	if c.TTLSeconds < 1 || c.TTLSeconds > 630720000 {
		return nil, errors.New("EdgeOne 有效时长无效")
	}
	return &EdgeOneSigner{base: "https://" + d, key: c.SecretKey, ttl: c.TTLSeconds}, nil
}

func (c *EdgeOneSigner) Domain() string      { return strings.TrimPrefix(c.base, "https://") }
func (c *EdgeOneSigner) KeyPairID() string   { return "" }
func (c *EdgeOneSigner) Provider() string    { return "edgeone" }
func (c *CloudFrontSigner) Provider() string { return "cloudfront" }
func (c *EdgeOneSigner) URL(key string, q url.Values) string {
	u := url.URL{Scheme: "https", Host: c.Domain(), Path: "/" + strings.TrimLeft(key, "/")}
	u.RawQuery = q.Encode()
	return u.String()
}
func (c *EdgeOneSigner) Sign(key string, q url.Values, exp time.Time) (string, error) {
	u, _ := url.Parse(c.URL(key, nil))
	// 节点按 timestamp+配置时长判定到期，允许业务使用不同有效期。
	stamp := exp.Unix() - c.ttl
	if stamp < 0 {
		return "", errors.New("EdgeOne 签名时间无效")
	}
	fields := fmt.Sprintf("%d-0-0", stamp)
	sum := md5.Sum([]byte(u.EscapedPath() + "-" + fields + "-" + c.key))
	params := url.Values{"token": {fmt.Sprintf("%s-%x", fields, sum)}}
	if len(q) > 0 {
		// 原生 Type A 不保护查询参数，响应头交给边缘函数单独验签后设置。
		for name, values := range q {
			if (name != "response-content-type" && name != "response-content-disposition") || len(values) != 1 || len(values[0]) > 2048 || strings.ContainsAny(values[0], "\r\n") {
				return "", errors.New("EdgeOne 响应头参数无效")
			}
		}
		meta, err := json.Marshal(struct {
			Expires     int64  `json:"exp"`
			ContentType string `json:"ct,omitempty"`
			Disposition string `json:"cd,omitempty"`
		}{exp.Unix(), q.Get("response-content-type"), q.Get("response-content-disposition")})
		if err != nil {
			return "", err
		}
		encoded := base64.RawURLEncoding.EncodeToString(meta)
		mac := hmac.New(sha256.New, []byte(c.key))
		mac.Write([]byte("edgeone-response-v1\n" + u.EscapedPath() + "\n" + encoded))
		params.Set("eo_meta", encoded)
		params.Set("eo_sig", hex.EncodeToString(mac.Sum(nil)))
	}
	u.RawQuery = params.Encode()
	return u.String(), nil
}
func (c *EdgeOneSigner) SignPrefix(string, time.Time) (string, string, error) {
	return "", "", ErrUnsupported
}
