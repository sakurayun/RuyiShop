package vtdplugin

import (
	"archive/zip"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	ManifestFile           = "plugin.json"
	ReadmeFile             = "readme.md"
	MaxZipBytes            = 20 * 1024 * 1024
	MaxUncompressedBytes   = 80 * 1024 * 1024
	MaxZipEntries          = 256
	MaxReadmeBytes         = 256 * 1024
	MaxIconBytes           = 2 * 1024 * 1024
	SignaturePayloadPrefix = "v1|"
)

var (
	ErrTooLarge         = errors.New("插件包超过 20MB 上限")
	ErrBadZip           = errors.New("无法打开 zip")
	ErrTooManyEntries   = errors.New("插件包文件数量过多")
	ErrNeedManifest     = errors.New("zip 内必须恰好包含一份 plugin.json")
	ErrNeedReadme       = errors.New("zip 内必须包含非空的 readme.md")
	ErrNeedIcon         = errors.New("plugin.json 必须声明 icon")
	ErrMissingIconFile  = errors.New("zip 内缺少 icon 文件")
	ErrBadIconPath      = errors.New("plugin.json icon 路径不安全")
	ErrBadCoverPath     = errors.New("plugin.json 默认封面路径不安全")
	ErrMissingCoverFile = errors.New("zip 内缺少默认封面文件")
	ErrReadmeTooLarge   = errors.New("readme.md 过大")
	ErrIconTooLarge     = errors.New("icon 文件过大")
	ErrUnsafePath       = errors.New("zip 含有不安全路径")
	ErrUncompressed     = errors.New("解压后体积超过上限")
	ErrBadJSON          = errors.New("plugin.json 不是合法 JSON")
	ErrAPIVersion       = errors.New("不支持的 apiVersion")
	ErrMissingID        = errors.New("plugin.json 缺少 id")
	ErrBadID            = errors.New("插件 id 必须是反向域名（例如 com.example.hello）")
	ErrMissingVersion   = errors.New("plugin.json 缺少 version")
	ErrBadVersion       = errors.New("plugin.json version 必须是 semver（例如 1.0.0）")
)

var (
	pluginIDRE = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z0-9-]+)+$`)
	versionRE  = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$`)
	iconPathRE = regexp.MustCompile(`(?i)^[A-Za-z0-9][A-Za-z0-9._/-]*\.(png|svg|webp|jpg|jpeg)$`)
)

// Manifest 上传校验所需的 plugin.json 子集。
type Manifest struct {
	ID           string
	Version      string
	Icon         string
	DefaultCover string
	Covers       []string
}

// ParsedPackage 解析后的插件包：清单 + 更新文档 + 图标 / 默认封面字节。
type ParsedPackage struct {
	ID         string
	Version    string
	Icon       string
	Cover      string
	Readme     string
	IconBytes  []byte
	IconName   string
	CoverBytes []byte
	CoverName  string
}

// MallCover 返回商城商品应用的默认封面（优先 plugin.json defaultCover / covers[0]，否则 icon）。
func (p *ParsedPackage) MallCover() (name string, data []byte) {
	if p == nil {
		return "", nil
	}
	if len(p.CoverBytes) > 0 {
		return p.CoverName, p.CoverBytes
	}
	return p.IconName, p.IconBytes
}

func isReadmeRel(rel string) bool {
	return strings.EqualFold(rel, ReadmeFile)
}

func iconExtOK(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".png", ".svg", ".webp", ".jpg", ".jpeg":
		return true
	default:
		return false
	}
}

// ParseZip 从 .vtdplugin / zip 字节读取 plugin.json、readme.md 与 icon。
func ParseZip(data []byte) (*ParsedPackage, error) {
	if len(data) > MaxZipBytes {
		return nil, ErrTooLarge
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadZip, err)
	}
	if len(r.File) > MaxZipEntries {
		return nil, ErrTooManyEntries
	}

	var jsonNames []string
	for _, f := range r.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.Contains(name, "__MACOSX/") {
			continue
		}
		if path.Base(name) == ManifestFile {
			jsonNames = append(jsonNames, name)
		}
	}
	if len(jsonNames) != 1 {
		return nil, ErrNeedManifest
	}
	jsonPath := jsonNames[0]
	rootPrefix := strings.TrimSuffix(jsonPath, ManifestFile)

	var uncompressed uint64
	files := map[string][]byte{}
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rawName := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.Contains(rawName, "__MACOSX/") {
			continue
		}
		if !isSafeRelativePath(rawName) {
			return nil, fmt.Errorf("%w: %s", ErrUnsafePath, rawName)
		}
		rel := rawName
		if rootPrefix != "" {
			rest, ok := strings.CutPrefix(rawName, rootPrefix)
			if !ok || rest == "" {
				continue
			}
			rel = rest
		}
		if strings.HasSuffix(rel, "/") {
			continue
		}
		if !isSafeRelativePath(rel) {
			return nil, fmt.Errorf("%w: %s", ErrUnsafePath, rawName)
		}
		uncompressed += f.UncompressedSize64
		if uncompressed > MaxUncompressedBytes {
			return nil, ErrUncompressed
		}
		keep := rel == ManifestFile || isReadmeRel(rel) || iconExtOK(rel)
		if !keep {
			continue
		}
		if isReadmeRel(rel) && f.UncompressedSize64 > MaxReadmeBytes {
			return nil, ErrReadmeTooLarge
		}
		if iconExtOK(rel) && f.UncompressedSize64 > MaxIconBytes {
			return nil, ErrIconTooLarge
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrBadZip, err)
		}
		body, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrBadZip, err)
		}
		files[rel] = body
	}

	manifestBytes := files[ManifestFile]
	if len(manifestBytes) == 0 {
		return nil, ErrNeedManifest
	}
	man, err := ParseManifest(manifestBytes)
	if err != nil {
		return nil, err
	}

	var readme string
	for name, body := range files {
		if !isReadmeRel(name) {
			continue
		}
		if !utf8.Valid(body) {
			return nil, ErrNeedReadme
		}
		readme = strings.TrimSpace(string(body))
		break
	}
	if readme == "" {
		return nil, ErrNeedReadme
	}

	iconBytes := files[man.Icon]
	if len(iconBytes) == 0 {
		return nil, fmt.Errorf("%w：%s", ErrMissingIconFile, man.Icon)
	}

	coverPath := man.DefaultCover
	if coverPath == "" && len(man.Covers) > 0 {
		coverPath = man.Covers[0]
	}
	coverBytes := iconBytes
	coverName := path.Base(man.Icon)
	if coverPath != "" {
		coverBytes = files[coverPath]
		if len(coverBytes) == 0 {
			return nil, fmt.Errorf("%w：%s", ErrMissingCoverFile, coverPath)
		}
		coverName = path.Base(coverPath)
	} else {
		coverPath = man.Icon
	}

	return &ParsedPackage{
		ID:         man.ID,
		Version:    man.Version,
		Icon:       man.Icon,
		Cover:      coverPath,
		Readme:     readme,
		IconBytes:  iconBytes,
		IconName:   path.Base(man.Icon),
		CoverBytes: coverBytes,
		CoverName:  coverName,
	}, nil
}

type manifestJSON struct {
	APIVersion   json.RawMessage `json:"apiVersion"`
	ID           string          `json:"id"`
	Version      string          `json:"version"`
	Icon         string          `json:"icon"`
	DefaultCover string          `json:"defaultCover"`
	Covers       []string        `json:"covers"`
}

// ParseManifest 校验 plugin.json 文本。
func ParseManifest(text []byte) (*Manifest, error) {
	var row manifestJSON
	if err := json.Unmarshal(text, &row); err != nil {
		return nil, ErrBadJSON
	}
	var api any
	if err := json.Unmarshal(row.APIVersion, &api); err != nil || api == nil {
		return nil, fmt.Errorf("%w：missing", ErrAPIVersion)
	}
	ok := false
	switch v := api.(type) {
	case float64:
		ok = v == 1
	case json.Number:
		n, err := v.Int64()
		ok = err == nil && n == 1
	}
	if !ok {
		return nil, fmt.Errorf("%w：%s", ErrAPIVersion, string(row.APIVersion))
	}
	id := strings.TrimSpace(row.ID)
	if id == "" {
		return nil, ErrMissingID
	}
	if !pluginIDRE.MatchString(id) {
		return nil, ErrBadID
	}
	version := strings.TrimSpace(row.Version)
	if version == "" {
		return nil, ErrMissingVersion
	}
	if !versionRE.MatchString(version) {
		return nil, ErrBadVersion
	}
	icon := strings.TrimSpace(row.Icon)
	if icon == "" {
		return nil, ErrNeedIcon
	}
	if !safeImageRelPath(icon) {
		return nil, ErrBadIconPath
	}
	covers := make([]string, 0, len(row.Covers))
	seen := map[string]struct{}{}
	for _, raw := range row.Covers {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if !safeImageRelPath(p) {
			return nil, fmt.Errorf("%w：%s", ErrBadCoverPath, p)
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		covers = append(covers, p)
	}
	defaultCover := strings.TrimSpace(row.DefaultCover)
	if defaultCover != "" {
		if !safeImageRelPath(defaultCover) {
			return nil, fmt.Errorf("%w：%s", ErrBadCoverPath, defaultCover)
		}
	}
	return &Manifest{
		ID:           id,
		Version:      version,
		Icon:         icon,
		DefaultCover: defaultCover,
		Covers:       covers,
	}, nil
}

func safeImageRelPath(p string) bool {
	return iconPathRE.MatchString(p) && isSafeRelativePath(p) && !strings.Contains(p, "..")
}

func isSafeRelativePath(p string) bool {
	if p == "" || strings.Contains(p, "\\") || strings.Contains(p, ":") {
		return false
	}
	if path.IsAbs(p) {
		return false
	}
	saw := false
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return false
		}
		saw = true
	}
	return saw
}

// FileMD5 返回数据的小写 hex MD5。
func FileMD5(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

// PluginIDMD5 返回包名（plugin.json id）的小写 hex MD5。
func PluginIDMD5(pluginID string) string {
	return FileMD5([]byte(pluginID))
}
