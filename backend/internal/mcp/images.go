package mcp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"syscall"
	"time"
)

// 图片：agent 给的外部图片地址由服务端抓取后转存到商城（mall 场景），商品里只存站内地址。
// 抓取严格防 SSRF：只 http/https，不走代理；拨号时检查实际连接的 IP（解析后、含每次重定向），
// 拒绝回环、内网、链路本地（含云厂商元数据 169.254.169.254）、CGNAT、组播等地址；最多 8 MB，只收图片。

const maxImageBytes = 8 << 20

var cgnat = mustCIDR("100.64.0.0/10")

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

func publicIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || cgnat.Contains(ip) {
		return false
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 0 {
		return false
	}
	return true
}

var errBlockedHost = errors.New("不允许访问这个地址（内网 / 本机地址）")

var imageClient = &http.Client{
	Timeout: 20 * time.Second,
	Transport: &http.Transport{
		Proxy: nil, // 不走环境变量里的代理：代理可能通往内网
		DialContext: (&net.Dialer{
			Timeout: 8 * time.Second,
			Control: func(network, address string, _ syscall.RawConn) error {
				host, _, err := net.SplitHostPort(address)
				if err != nil {
					return err
				}
				if !publicIP(net.ParseIP(host)) {
					return errBlockedHost
				}
				return nil
			},
		}).DialContext,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		MaxIdleConns:          4,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("重定向次数太多")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("只支持 http / https 图片地址")
		}
		return nil
	},
}

// fetchImage 抓取一张外部图片。
func fetchImage(ctx context.Context, raw string) ([]byte, string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", errors.New("图片地址要是完整的 http(s) 链接")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "VUP-Shop-MCP/1.0 (+image import)")
	req.Header.Set("Accept", "image/*")
	resp, err := imageClient.Do(req)
	if err != nil {
		if errors.Is(err, errBlockedHost) {
			return nil, "", errBlockedHost
		}
		return nil, "", fmt.Errorf("下载图片失败：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("下载图片失败：HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("下载图片失败：%v", err)
	}
	if len(data) > maxImageBytes {
		return nil, "", errors.New("图片超过 8 MB")
	}
	if ct := http.DetectContentType(data); !strings.HasPrefix(ct, "image/") {
		return nil, "", fmt.Errorf("这不是图片（%s）", ct)
	}
	name := path.Base(u.Path)
	if name == "" || name == "/" || name == "." || !strings.Contains(name, ".") {
		name = "image" + extForImage(data)
	}
	return data, name, nil
}

func extForImage(data []byte) string {
	switch http.DetectContentType(data) {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

// isLocalFileURL 已经是商城自己的文件地址。
func isLocalFileURL(u string) bool {
	u = strings.TrimSpace(u)
	return strings.HasPrefix(u, "/api/v1/files/") || strings.Contains(u, "/api/v1/files/")
}

// rehost 外部图片转存成站内地址；站内地址原样返回；空字符串原样返回。
func (c *Call) rehost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || isLocalFileURL(raw) {
		return raw, nil
	}
	data, name, err := fetchImage(c.ctx(), raw)
	if err != nil {
		return "", fmt.Errorf("图片 %s：%w", raw, err)
	}
	return c.upload(name, data)
}

// decodeImageBase64 解析 base64（可带 data:image/png;base64, 前缀）。
func decodeImageBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, ","); strings.HasPrefix(s, "data:") && i > 0 {
		s = s[i+1:]
	}
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		if data, err = base64.RawStdEncoding.DecodeString(s); err != nil {
			return nil, errors.New("data_base64 不是有效的 base64")
		}
	}
	if len(data) > maxImageBytes {
		return nil, errors.New("图片超过 8 MB")
	}
	if ct := http.DetectContentType(data); !strings.HasPrefix(ct, "image/") {
		return nil, fmt.Errorf("这不是图片（%s）", ct)
	}
	return data, nil
}
