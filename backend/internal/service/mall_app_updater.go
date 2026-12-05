package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

const appArtifactTTL = time.Hour

type TauriUpdateResponse struct {
	Version   string `json:"version"`
	Notes     string `json:"notes,omitempty"`
	PubDate   string `json:"pub_date,omitempty"`
	URL       string `json:"url"`
	Signature string `json:"signature"`
}

type BuyerAppBundle struct {
	Licenses []BuyerAppLicense `json:"licenses"`
	Assets   []BuyerAppAsset   `json:"assets"`
}

// 订单授权的商品种类（BuyerAppLicense.Kind）。
const (
	BuyerAppLicenseKindApplication = "application"
)

type BuyerAppLicense struct {
	ProductID   uint   `json:"product_id"`
	ProductCode string `json:"product_code"`
	ProductName string `json:"product_name"`
	// Kind application。
	Kind      string     `json:"kind"`
	Token     string     `json:"token"`
	Endpoint  string     `json:"endpoint"`
	Permanent bool       `json:"permanent"`
	Active    bool       `json:"active"`
	Status    string     `json:"status"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type BuyerAppAsset struct {
	ID               uint   `json:"id"`
	ProductID        uint   `json:"product_id"`
	ProductCode      string `json:"product_code"`
	Version          string `json:"version"`
	Target           string `json:"target"`
	Arch             string `json:"arch"`
	Kind             string `json:"kind"`
	Variant          string `json:"variant"`
	OriginalFilename string `json:"original_filename"`
	Size             int64  `json:"size"`
	SHA256           string `json:"sha256"`
	IsLatest         bool   `json:"is_latest"`
}

// CheckUpdate 找比 current 新的更新包。
//
// variant 决定给哪种包（见 model.ProductAppAsset.Variant）：客户端装着 NVIDIA SDK
// 就要空串那个几十兆的增量包，缺 SDK 才要 rtx30/rtx40/rtx50 的完整包。
// 要的那一档没有就按「没有更新」处理 —— 宁可让人去订单页下完整安装包，
// 也不能塞一个缺自己那代 engine 的版本过去。
func (s *AppService) CheckUpdate(ctx context.Context, productCode, target, arch, current, variant, publicBase string, userID uint, licenseToken string) (*TauriUpdateResponse, error) {
	prod, err := s.entitledApp(ctx, productCode, userID, licenseToken, true)
	if err != nil {
		return nil, err
	}
	target = strings.TrimSpace(target)
	arch = strings.TrimSpace(arch)
	variant = strings.ToLower(strings.TrimSpace(variant))
	if !model.AppTargetAllowed(target) || !model.AppArchAllowed(arch) {
		return nil, ErrAppNoUpdate
	}
	if !model.AppAssetVariantAllowed(variant) {
		return nil, ErrAppNoUpdate
	}
	type hit struct {
		AssetID   uint      `gorm:"column:asset_id"`
		Version   string    `gorm:"column:version"`
		Notes     string    `gorm:"column:notes"`
		PubDate   time.Time `gorm:"column:pub_date"`
		Signature string    `gorm:"column:signature"`
	}
	var rows []hit
	err = s.db.WithContext(ctx).Table("product_app_assets a").
		Select("a.id AS asset_id, r.version, r.notes, r.pub_date, a.signature").
		Joins("JOIN product_app_releases r ON r.id = a.release_id").
		Where("a.product_id = ? AND a.target = ? AND a.arch = ? AND a.kind = ? AND a.variant = ? AND r.status = ? AND r.channel = ?",
			prod.ID, target, arch, model.AppAssetKindUpdater, variant, model.AppReleaseStatusPublished, model.AppChannelStable).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	var best *hit
	for i := range rows {
		row := &rows[i]
		if CompareSemver(row.Version, current) <= 0 {
			continue
		}
		if best == nil || CompareSemver(row.Version, best.Version) > 0 {
			best = row
		}
	}
	if best == nil || strings.TrimSpace(best.Signature) == "" {
		return nil, ErrAppNoUpdate
	}
	secret, err := s.settings.GetAppUpdaterSecret(ctx)
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(appArtifactTTL).Unix()
	sig := signAppArtifact(secret, best.AssetID, expires)
	url := strings.TrimRight(publicBase, "/") +
		fmt.Sprintf("/api/v1/mall/apps/%s/artifacts/%d?expires=%d&sig=%s",
			prod.Code, best.AssetID, expires, sig)
	pub := best.PubDate.UTC().Format(time.RFC3339)
	return &TauriUpdateResponse{
		Version:   best.Version,
		Notes:     best.Notes,
		PubDate:   pub,
		URL:       url,
		Signature: best.Signature,
	}, nil
}

// entitledApp 调用者（许可证 / 登录用户）买过该应用并在有效期内。requireListed：商品还必须在售
// （Tauri 更新沿用旧规则）；补丁更新不要求 —— 已授权的用户在商品下架后也应当能继续更新。
func (s *AppService) entitledApp(ctx context.Context, productCode string, userID uint, licenseToken string, requireListed bool) (*model.Product, error) {
	resolve := s.resolveApplicationProduct
	if requireListed {
		resolve = s.resolveListedApp
	}
	prod, err := resolve(productCode)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(licenseToken) != "" {
		lic, lerr := s.lookupLicense(ctx, licenseToken)
		if lerr != nil {
			return nil, lerr
		}
		if lic.ProductID != prod.ID {
			return nil, ErrAppNotPurchased
		}
		userID = lic.UserID
	}
	if userID == 0 {
		return nil, ErrAppLicenseRequired
	}
	ent, err := s.appLicenseForProduct(ctx, userID, *prod)
	if err != nil {
		return nil, err
	}
	if !ent.Purchased {
		return nil, ErrAppNotPurchased
	}
	if !ent.Active {
		return nil, ErrAppLicenseExpired
	}
	return prod, nil
}

func (s *AppService) OpenUpdaterArtifact(ctx context.Context, productCode string, assetID uint, expires int64, sig string) (*model.File, io.ReadCloser, string, error) {
	if time.Now().Unix() > expires {
		return nil, nil, "", ErrAppArtifactExpired
	}
	secret, err := s.settings.GetAppUpdaterSecret(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	want := signAppArtifact(secret, assetID, expires)
	if !hmac.Equal([]byte(want), []byte(strings.TrimSpace(sig))) {
		return nil, nil, "", ErrAppArtifactBadSig
	}
	prod, err := s.resolveListedApp(productCode)
	if err != nil {
		return nil, nil, "", err
	}
	var asset model.ProductAppAsset
	err = s.db.WithContext(ctx).
		Where("id = ? AND product_id = ? AND kind IN ?", assetID, prod.ID,
			[]string{model.AppAssetKindUpdater, model.AppAssetKindInstaller}).
		First(&asset).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, "", ErrAppAssetNotFound
	}
	if err != nil {
		return nil, nil, "", err
	}
	var rel model.ProductAppRelease
	if err := s.db.WithContext(ctx).Where("id = ? AND product_id = ? AND status = ?",
		asset.ReleaseID, prod.ID, model.AppReleaseStatusPublished).First(&rel).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, "", ErrAppAssetNotFound
		}
		return nil, nil, "", err
	}
	f, rc, err := s.openAssetFile(ctx, &asset)
	if err != nil {
		return nil, nil, "", err
	}
	name := asset.OriginalFilename
	if name == "" && f != nil {
		name = f.Filename
	}
	return f, rc, name, nil
}

// openAssetFile 打开制品文件前复核它属于商品所在店铺（NV-25）：历史数据里可能挂着别家店的 file_id，
// 这种制品按不存在处理并记日志。
func (s *AppService) openAssetFile(ctx context.Context, asset *model.ProductAppAsset) (*model.File, io.ReadCloser, error) {
	f, err := s.assetFile(ctx, asset)
	if err != nil {
		return nil, nil, err
	}
	_, _, rc, err := s.files.openFile(ctx, f)
	if err != nil {
		return nil, nil, err
	}
	return f, rc, nil
}

// assetFile 只读取文件元数据；签发私有对象链接不预先打开安装包数据流。
func (s *AppService) assetFile(ctx context.Context, asset *model.ProductAppAsset) (*model.File, error) {
	f, err := s.files.Get(asset.FileID)
	if err != nil {
		return nil, err
	}
	owned, err := FileBelongsToProduct(s.db.WithContext(ctx), f, asset.ProductID)
	if err != nil {
		return nil, err
	}
	if !owned {
		logger.L.Warn("app asset: file not owned by product shop, refused",
			"asset_id", asset.ID, "product_id", asset.ProductID, "file_id", asset.FileID)
		return nil, ErrAppAssetNotFound
	}
	return f, nil
}

func (s *AppService) BuyerBundle(ctx context.Context, orderCode string, userID uint, publicBase string) (*BuyerAppBundle, error) {
	order, err := s.paidOrderForBuyer(ctx, orderCode, userID)
	if err != nil {
		return nil, err
	}
	if err := ensureAppLicensesForPaidOrder(s.db.WithContext(ctx), order); err != nil {
		return nil, err
	}
	var licenses []model.ProductAppLicense
	if err := s.db.WithContext(ctx).
		Where("order_id = ? AND user_id = ? AND revoked_at IS NULL", order.ID, userID).
		Find(&licenses).Error; err != nil {
		return nil, err
	}
	out := &BuyerAppBundle{Licenses: []BuyerAppLicense{}, Assets: []BuyerAppAsset{}}
	if len(licenses) == 0 {
		return out, nil
	}
	productIDs := make([]uint, 0, len(licenses))
	for _, lic := range licenses {
		productIDs = append(productIDs, lic.ProductID)
	}
	var products []model.Product
	if err := s.db.WithContext(ctx).Where("id IN ?", productIDs).Find(&products).Error; err != nil {
		return nil, err
	}
	byID := map[uint]model.Product{}
	for _, p := range products {
		byID[p.ID] = p
	}
	base := strings.TrimRight(publicBase, "/")
	now := time.Now()
	itemSnaps, err := s.orderItemLicenseSnaps(ctx, order.ID)
	if err != nil {
		return nil, err
	}
	// 管理员撤销了这笔订单的授权：订单页照实显示「已撤销」，不再按下单快照显示仍有效。
	var suspended []uint
	if err := s.db.WithContext(ctx).Model(&model.ProductAppEntitlementGrant{}).
		Where("order_id = ? AND user_id = ? AND suspended_at IS NOT NULL", order.ID, userID).
		Pluck("product_id", &suspended).Error; err != nil {
		return nil, err
	}
	suspendedProducts := map[uint]bool{}
	for _, id := range suspended {
		suspendedProducts[id] = true
	}
	for _, lic := range licenses {
		p := byID[lic.ProductID]
		kind, ep := BuyerAppLicenseKindApplication, appUpdateEndpoint(base, p.Code)
		term := summarizeAppLicense(p, itemSnaps[lic.ProductID], now)
		if !term.Purchased {
			// 无订单项时（仅订单 product_id）按永久有效展示，与签发逻辑一致。
			term.Purchased = true
			term.Permanent = true
			term.Active = true
			term.Status = AppLicenseStatusActive
		}
		if suspendedProducts[lic.ProductID] {
			term.Active = false
			term.Status = AppLicenseStatusRevoked
		}
		out.Licenses = append(out.Licenses, BuyerAppLicense{
			ProductID: lic.ProductID, ProductCode: p.Code, ProductName: p.Name, Kind: kind,
			Token: lic.Token, Endpoint: ep,
			Permanent: term.Permanent, Active: term.Active, Status: term.Status,
			ExpiresAt: term.ExpiresAt,
		})
	}
	assets, err := s.publishedInstallers(ctx, productIDs, byID)
	if err != nil {
		return nil, err
	}
	out.Assets = assets
	return out, nil
}

// publishedInstallers 这些商品已发布（正式通道）版本的全部安装包，按交付页顺序排好。
func (s *AppService) publishedInstallers(ctx context.Context, productIDs []uint, byID map[uint]model.Product) ([]BuyerAppAsset, error) {
	out := []BuyerAppAsset{}
	var assets []model.ProductAppAsset
	if err := s.db.WithContext(ctx).
		Where("product_id IN ? AND kind = ?", productIDs, model.AppAssetKindInstaller).
		Order("id asc").Find(&assets).Error; err != nil {
		return nil, err
	}
	var releases []model.ProductAppRelease
	if err := s.db.WithContext(ctx).
		Where("product_id IN ? AND status = ? AND channel = ?", productIDs, model.AppReleaseStatusPublished, model.AppChannelStable).
		Find(&releases).Error; err != nil {
		return nil, err
	}
	relByID := map[uint]model.ProductAppRelease{}
	for _, r := range releases {
		relByID[r.ID] = r
	}
	for _, a := range assets {
		rel, ok := relByID[a.ReleaseID]
		if !ok {
			continue
		}
		p := byID[a.ProductID]
		out = append(out, BuyerAppAsset{
			ID: a.ID, ProductID: a.ProductID, ProductCode: p.Code, Version: rel.Version,
			Target: a.Target, Arch: a.Arch, Kind: a.Kind, Variant: a.Variant,
			OriginalFilename: a.OriginalFilename, Size: a.Size, SHA256: a.SHA256,
			IsLatest: rel.IsLatest,
		})
	}
	sortBuyerAppAssets(out)
	return out, nil
}

// appUpdateEndpoint 桌面端检查更新的地址模板（Tauri updater 占位符）。
func appUpdateEndpoint(publicBase, productCode string) string {
	return strings.TrimRight(publicBase, "/") + "/api/v1/mall/apps/" + productCode + "/updates/{{target}}/{{arch}}/{{current_version}}"
}

// sortBuyerAppAssets 按「商品 → 平台 → 版本倒序 → 变体」排好再返回。
// 交付页是平台优先、版本次之的两级分组，顺序在这里定死，前端只按相邻相同项分桶，
// 不必再实现一套 semver 比较（版本序必须和后端 CompareSemver 一致，否则两边排序会打架）。
func sortBuyerAppAssets(assets []BuyerAppAsset) {
	sort.SliceStable(assets, func(i, j int) bool {
		a, b := assets[i], assets[j]
		if a.ProductCode != b.ProductCode {
			return a.ProductCode < b.ProductCode
		}
		ka, kb := model.AppPlatformKey(a.Target, a.Arch), model.AppPlatformKey(b.Target, b.Arch)
		if ka != kb {
			return ka < kb
		}
		if cmp := CompareSemver(a.Version, b.Version); cmp != 0 {
			return cmp > 0 // 新版本在前
		}
		if a.Version != b.Version {
			// 语义版本相同但字符串不同（如带 prerelease 后缀），保证顺序稳定可预期
			return a.Version < b.Version
		}
		if a.Variant != b.Variant {
			// 空 variant = 增量包，排在各 RTX 完整包前面
			return a.Variant < b.Variant
		}
		return a.ID < b.ID
	})
}

// buyerInstaller 校验「这一单确实买了这个安装包」，返回该制品。
func (s *AppService) buyerInstaller(ctx context.Context, orderCode string, userID, assetID uint) (*model.ProductAppAsset, error) {
	order, err := s.paidOrderForBuyer(ctx, orderCode, userID)
	if err != nil {
		return nil, err
	}
	var productIDs []uint
	if err := s.db.WithContext(ctx).Table("order_items oi").
		Joins("JOIN skus sk ON sk.id = oi.sku_id").
		Where("oi.order_id = ?", order.ID).
		Pluck("sk.product_id", &productIDs).Error; err != nil {
		return nil, err
	}
	return s.publishedInstaller(ctx, productIDs, assetID)
}

// publishedInstaller 属于这些商品、且所在版本已发布（正式通道）的一个安装包。
func (s *AppService) publishedInstaller(ctx context.Context, productIDs []uint, assetID uint) (*model.ProductAppAsset, error) {
	if len(productIDs) == 0 {
		return nil, ErrAppAssetNotFound
	}
	var asset model.ProductAppAsset
	if err := s.db.WithContext(ctx).
		Where("id = ? AND product_id IN ? AND kind = ?", assetID, productIDs, model.AppAssetKindInstaller).
		First(&asset).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAppAssetNotFound
		}
		return nil, err
	}
	var rel model.ProductAppRelease
	if err := s.db.WithContext(ctx).Where("id = ? AND product_id = ? AND status = ? AND channel = ?",
		asset.ReleaseID, asset.ProductID, model.AppReleaseStatusPublished, model.AppChannelStable).First(&rel).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAppAssetNotFound
		}
		return nil, err
	}
	return &asset, nil
}

// BuyerDownloadLink 给浏览器用的短期直链。
//
// 安装包动辄 1GB 往上，前端拿 fetch 读成 blob 会整包堆在内存里（按钮只能一直转圈）。
// 私有 S3 安装包按点击签发存储链接，本地文件复用 HMAC 直链；每次都记录用户和签发结果。
// 链接只活 appArtifactTTL，之后浏览器自己去下、自带进度和续传体验。
func (s *AppService) BuyerDownloadLink(ctx context.Context, orderCode string, userID, assetID uint, publicBase string, meta ...AppDownloadMeta) (string, error) {
	return s.webInstallerLink(ctx, userID, assetID, publicBase, "order", orderCode, meta, func() (*model.ProductAppAsset, string, error) {
		asset, err := s.buyerInstaller(ctx, orderCode, userID, assetID)
		if err != nil {
			return nil, "", err
		}
		var prod model.Product
		if err := s.db.WithContext(ctx).Select("code").First(&prod, asset.ProductID).Error; err != nil {
			return nil, "", ErrAppAssetNotFound
		}
		return asset, prod.Code, nil
	})
}

// signedArtifactURL 签发短期（appArtifactTTL）下载直链，文件走 /mall/apps/:code/artifacts/:assetId。
func (s *AppService) signedArtifactURL(ctx context.Context, productCode string, assetID uint, publicBase string) (string, error) {
	secret, err := s.settings.GetAppUpdaterSecret(ctx)
	if err != nil {
		return "", err
	}
	expires := time.Now().Add(appArtifactTTL).Unix()
	sig := signAppArtifact(secret, assetID, expires)
	return strings.TrimRight(publicBase, "/") +
		fmt.Sprintf("/api/v1/mall/apps/%s/artifacts/%d?expires=%d&sig=%s",
			productCode, assetID, expires, sig), nil
}

func (s *AppService) BuyerDownload(ctx context.Context, orderCode string, userID, assetID uint) (*model.File, io.ReadCloser, string, error) {
	asset, err := s.buyerInstaller(ctx, orderCode, userID, assetID)
	if err != nil {
		return nil, nil, "", err
	}
	f, rc, err := s.openAssetFile(ctx, asset)
	if err != nil {
		return nil, nil, "", err
	}
	name := asset.OriginalFilename
	if name == "" && f != nil {
		name = f.Filename
	}
	return f, rc, name, nil
}

func (s *AppService) lookupLicense(ctx context.Context, token string) (*model.ProductAppLicense, error) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, model.AppLicenseTokenPrefix) {
		return nil, ErrAppLicenseRequired
	}
	var row model.ProductAppLicense
	err := s.db.WithContext(ctx).Where("token = ? AND revoked_at IS NULL", token).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAppLicenseRequired
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *AppService) ResolveLicenseUser(ctx context.Context, token string) (uint, error) {
	row, err := s.lookupLicense(ctx, token)
	if err != nil {
		return 0, err
	}
	return row.UserID, nil
}

func (s *AppService) resolveListedApp(productCode string) (*model.Product, error) {
	prod, err := s.resolveApplicationProduct(productCode)
	if err != nil {
		return nil, err
	}
	if prod.Status != model.ProductStatusListed {
		return nil, ErrAppNotListed
	}
	return prod, nil
}

func (s *AppService) orderItemLicenseSnaps(ctx context.Context, orderID uint) (map[uint][]appLicenseSnap, error) {
	type row struct {
		ProductID        uint
		OrderCode        string
		PaidAt           *time.Time
		PlacedAt         time.Time
		LicensePermanent bool
		ValiditySeconds  int64
	}
	var rows []row
	err := s.db.WithContext(ctx).Raw(`
SELECT sk.product_id AS product_id, o.code AS order_code, o.paid_at AS paid_at, o.placed_at AS placed_at,
       oi.plugin_license_permanent AS license_permanent,
       oi.plugin_validity_seconds AS validity_seconds
FROM order_items oi
JOIN orders o ON o.id = oi.order_id
JOIN skus sk ON sk.id = oi.sku_id
WHERE oi.order_id = ?
`, orderID).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := map[uint][]appLicenseSnap{}
	for _, r := range rows {
		out[r.ProductID] = append(out[r.ProductID], appLicenseSnap{
			OrderCode: r.OrderCode, PaidAt: r.PaidAt, PlacedAt: r.PlacedAt,
			LicensePermanent: r.LicensePermanent, ValiditySeconds: r.ValiditySeconds,
		})
	}
	return out, nil
}

func (s *AppService) paidOrderForBuyer(ctx context.Context, code string, userID uint) (*model.Order, error) {
	if userID == 0 {
		return nil, ErrOrderForbidden
	}
	var order model.Order
	err := s.db.WithContext(ctx).Where("code = ?", strings.TrimSpace(code)).First(&order).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	if order.BuyerUserID != userID {
		return nil, ErrOrderForbidden
	}
	if order.Status == model.OrderStatusClosed {
		return nil, ErrAppNotPurchased
	}
	if !OrderIsPaid(&order) {
		return nil, ErrAppNotPurchased
	}
	return &order, nil
}

func signAppArtifact(secret []byte, assetID uint, expires int64) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(strconv.FormatUint(uint64(assetID), 10)))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write([]byte(strconv.FormatInt(expires, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}
