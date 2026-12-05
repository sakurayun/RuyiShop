package storage

import (
	"crypto"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/feature/cloudfront/sign"
)

// CloudFrontConfig CloudFront 签名下载配置。分发的源是同一个 S3 桶（OAC），路径与 S3 对象 key 一一对应
// （分发没有设置 Origin Path，或 Origin Path 与 S3 前缀一致时把 PathPrefix 留空）。
type CloudFrontConfig struct {
	// Domain 下载域名，如 cdn.example.com（推荐自定义域名）或 dxxxx.cloudfront.net；可带 https://。
	Domain string
	// KeyPairID CloudFront 公钥 ID（受信任密钥组里的公钥）。
	KeyPairID string
	// PrivateKeyPEM 与公钥配对的 RSA 私钥（PKCS#1 或 PKCS#8 PEM）。
	PrivateKeyPEM string
	// PathPrefix 从 S3 对象 key 里去掉的前缀（分发设置了 Origin Path 时填同样的值）。
	PathPrefix string
}

// CloudFrontSigner 签 CloudFront 下载地址。
type CloudFrontSigner struct {
	base   string // https://domain/
	strip  string
	keyID  string
	signer *sign.URLSigner
}

// NewCloudFrontSigner 解析私钥并准备签名。
func NewCloudFrontSigner(cfg CloudFrontConfig) (*CloudFrontSigner, error) {
	domain := strings.TrimSpace(cfg.Domain)
	domain = strings.TrimPrefix(strings.TrimPrefix(domain, "https://"), "http://")
	domain = strings.TrimRight(domain, "/")
	if domain == "" || strings.ContainsAny(domain, " ?#") {
		return nil, errors.New("CloudFront 域名无效")
	}
	if strings.TrimSpace(cfg.KeyPairID) == "" {
		return nil, errors.New("缺少 CloudFront 公钥 ID")
	}
	key, err := parseRSAPrivateKey(cfg.PrivateKeyPEM)
	if err != nil {
		return nil, err
	}
	return &CloudFrontSigner{
		base:   "https://" + domain + "/",
		strip:  strings.Trim(cfg.PathPrefix, "/"),
		keyID:  strings.TrimSpace(cfg.KeyPairID),
		signer: sign.NewURLSigner(strings.TrimSpace(cfg.KeyPairID), key),
	}, nil
}

func parseRSAPrivateKey(pemText string) (crypto.Signer, error) {
	pemText = strings.TrimSpace(pemText)
	if pemText == "" {
		return nil, errors.New("缺少 CloudFront 私钥")
	}
	if k, err := sign.LoadPEMPrivKey(strings.NewReader(pemText)); err == nil {
		return k, nil
	}
	k, err := sign.LoadPEMPrivKeyPKCS8AsSigner(strings.NewReader(pemText))
	if err != nil {
		return nil, fmt.Errorf("CloudFront 私钥无法解析（需要 RSA 私钥 PEM）: %w", err)
	}
	return k, nil
}

// Domain 下载域名（不含协议）。
func (c *CloudFrontSigner) Domain() string {
	return strings.TrimSuffix(strings.TrimPrefix(c.base, "https://"), "/")
}

// KeyPairID 当前签名用的公钥 ID。
func (c *CloudFrontSigner) KeyPairID() string { return c.keyID }

// path 把 S3 对象 key 转成 CloudFront 路径（逐段转义）。
func (c *CloudFrontSigner) path(objectKey string) string {
	k := strings.TrimLeft(objectKey, "/")
	if c.strip != "" {
		k = strings.TrimPrefix(k, c.strip+"/")
	}
	segs := strings.Split(k, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// URL 未签名的地址（公开分发用）。
func (c *CloudFrontSigner) URL(objectKey string, query url.Values) string {
	u := c.base + c.path(objectKey)
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

// Sign 罐装策略：只对这一个地址（含 query）有效，到 expires 为止。
func (c *CloudFrontSigner) Sign(objectKey string, query url.Values, expires time.Time) (string, error) {
	return c.signer.Sign(c.URL(objectKey, query), expires)
}

// SignPrefix 自定义策略：objectPrefix 下所有对象都可用同一组签名参数访问。
// 返回 base（含末尾 /）与 query（Policy、Signature、Key-Pair-Id）。
func (c *CloudFrontSigner) SignPrefix(objectPrefix string, expires time.Time) (base, query string, err error) {
	prefix := strings.TrimSuffix(c.path(objectPrefix), "/")
	base = c.base + prefix + "/"
	policy := &sign.Policy{Statements: []sign.Statement{{
		Resource:  base + "*",
		Condition: sign.Condition{DateLessThan: sign.NewAWSEpochTime(expires)},
	}}}
	signed, err := c.signer.SignWithPolicy(base+"x", policy)
	if err != nil {
		return "", "", err
	}
	i := strings.IndexByte(signed, '?')
	if i < 0 {
		return "", "", errors.New("CloudFront 签名结果缺少参数")
	}
	return base, signed[i+1:], nil
}

// dispositionQuery 生成覆盖响应头的 query（S3 的 response-* 参数；CloudFront 需要在缓存策略里放行这两个参数）。
func dispositionQuery(o SignOptions) url.Values {
	q := url.Values{}
	if o.Disposition != "" {
		q.Set("response-content-disposition", ContentDisposition(o.Disposition, o.Filename))
	}
	if o.ContentType != "" {
		q.Set("response-content-type", o.ContentType)
	}
	return q
}

// ContentDisposition 生成 Content-Disposition（文件名同时给 ASCII 兜底与 RFC 5987 的 UTF-8 形式）。
func ContentDisposition(disposition, filename string) string {
	if disposition == "" {
		disposition = "inline"
	}
	if filename == "" {
		return disposition
	}
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, filename)
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, ascii, url.PathEscape(filename))
}
