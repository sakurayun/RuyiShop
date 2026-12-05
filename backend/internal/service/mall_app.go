package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"gorm.io/gorm"
)

const (
	appFileScene = "mall-application"
	appOwnerType = "mall.product.application"
)

var (
	ErrAppWrongCategory   = errors.New("仅应用程序分类商品可管理安装包")
	ErrAppReleaseNotFound = errors.New("应用版本不存在")
	ErrAppAssetNotFound   = errors.New("应用制品不存在")
	ErrAppNoInstaller     = errors.New("上架前请先发布至少一个版本并上传安装包")
	ErrAppVersionInvalid  = errors.New("版本号必须是 semver（如 1.0.0）")
	ErrAppVersionTaken    = errors.New("该版本号已存在")
	ErrAppPlatformInvalid = errors.New("不支持的平台或架构")
	ErrAppKindInvalid     = errors.New("制品类型只能是 installer 或 updater")
	ErrAppVariantInvalid  = errors.New("变体名只能是小写字母、数字和短横线（如 rtx50），最长 32 位")
	ErrAppUpdaterDup      = errors.New("该版本该平台该变体已有更新包")
	ErrAppUpdaterNeedSig  = errors.New("Tauri 更新包必须提供 .sig 签名全文")
	ErrAppFileInvalid     = errors.New("请先上传 mall-application 场景的文件")
	ErrAppLicenseRequired = errors.New("需要有效的应用许可证")
	ErrAppLicenseExpired  = errors.New("应用授权已过期")
	ErrAppNotPurchased    = errors.New("purchase required")
	ErrAppNoUpdate        = errors.New("no update")
	ErrAppArtifactExpired = errors.New("下载链接已过期")
	ErrAppArtifactBadSig  = errors.New("下载链接无效")
	ErrAppNotListed       = errors.New("应用未上架")
	ErrAppStatusInvalid   = errors.New("版本状态只能是 draft 或 published")
	ErrAppChannelInvalid  = errors.New("通道只能是 stable（正式版）或 beta（测试版）")
)

type AppService struct {
	db       *gorm.DB
	files    *FileService
	settings *SettingService
}

func NewMallApp(db *gorm.DB, files *FileService, settings *SettingService) *AppService {
	return &AppService{db: db, files: files, settings: settings}
}

type AppAssetView struct {
	ID               uint      `json:"id"`
	ReleaseID        uint      `json:"release_id"`
	Target           string    `json:"target"`
	Arch             string    `json:"arch"`
	Kind             string    `json:"kind"`
	Variant          string    `json:"variant"`
	FileID           uint      `json:"file_id"`
	Signature        string    `json:"signature,omitempty"`
	OriginalFilename string    `json:"original_filename"`
	SHA256           string    `json:"sha256"`
	Size             int64     `json:"size"`
	CreatedAt        time.Time `json:"created_at"`
}

type AppReleaseView struct {
	ID        uint              `json:"id"`
	ProductID uint              `json:"product_id"`
	Version   string            `json:"version"`
	Notes     string            `json:"notes"`
	PubDate   time.Time         `json:"pub_date"`
	Status    string            `json:"status"`
	Channel   string            `json:"channel"`
	IsLatest  bool              `json:"is_latest"`
	Pinned    bool              `json:"pinned"`
	Assets    []AppAssetView    `json:"assets"`
	Manifests []AppManifestView `json:"manifests"`
	CreatedAt time.Time         `json:"created_at"`
}

// AppManifestView 补丁清单摘要（清单本身只由发布工具上传）。
type AppManifestView struct {
	ID        uint   `json:"id"`
	Target    string `json:"target"`
	Arch      string `json:"arch"`
	AotID     string `json:"aot_id"`
	FileCount int    `json:"file_count"`
	TotalSize int64  `json:"total_size"`
	HotCount  int    `json:"hot_count"`
	HotSize   int64  `json:"hot_size"`
	// HotOnly 与同平台上一个版本的 AOT 部分相同：客户端只需下载热更文件。
	HotOnly   bool      `json:"hot_only"`
	CreatedAt time.Time `json:"created_at"`
}

type AppReleaseListView struct {
	ProductCode string           `json:"product_code"`
	Endpoint    string           `json:"endpoint,omitempty"`
	Items       []AppReleaseView `json:"items"`
}

type AppReleaseInput struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	Status  string `json:"status"`
	Channel string `json:"channel"`
}

type AppReleasePatch struct {
	Notes   *string `json:"notes"`
	Status  *string `json:"status"`
	Channel *string `json:"channel"`
	// Pinned 永久保留：旧包自动清理跳过这个版本（见 mall_app_retention.go）。
	Pinned *bool `json:"pinned"`
}

type AppAssetInput struct {
	FileID uint   `json:"file_id"`
	Target string `json:"target"`
	Arch   string `json:"arch"`
	Kind   string `json:"kind"`
	// Variant 见 model.ProductAppAsset.Variant：空 = 增量包，rtx30/40/50 = 完整包。
	Variant   string `json:"variant"`
	Signature string `json:"signature"`
}

type PublicAppRelease struct {
	Version   string    `json:"version"`
	Notes     string    `json:"notes"`
	PubDate   time.Time `json:"pub_date"`
	IsLatest  bool      `json:"is_latest"`
	Platforms []string  `json:"platforms"`
}

func (s *AppService) List(ctx context.Context, productID uint) (*AppReleaseListView, error) {
	if err := s.requireApplicationProduct(productID); err != nil {
		return nil, err
	}
	prod, err := s.product(productID)
	if err != nil {
		return nil, err
	}
	items, err := s.listViews(ctx, productID)
	if err != nil {
		return nil, err
	}
	return &AppReleaseListView{ProductCode: prod.Code, Items: items}, nil
}

func (s *AppService) CreateRelease(ctx context.Context, productID uint, in AppReleaseInput) (*AppReleaseListView, error) {
	if err := s.requireApplicationProduct(productID); err != nil {
		return nil, err
	}
	version := strings.TrimSpace(in.Version)
	if !semverLooksValid(version) {
		return nil, ErrAppVersionInvalid
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = model.AppReleaseStatusDraft
	}
	if !model.AppReleaseStatusAllowed(status) {
		return nil, ErrAppStatusInvalid
	}
	channel := strings.TrimSpace(in.Channel)
	if channel == "" {
		channel = model.AppChannelStable
	}
	if !model.AppChannelAllowed(channel) {
		return nil, ErrAppChannelInvalid
	}
	if err := s.ensureVersionFree(productID, version, 0); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	row := model.ProductAppRelease{
		ProductID: productID,
		Version:   version,
		Notes:     strings.TrimSpace(in.Notes),
		PubDate:   now,
		Status:    status,
		Channel:   channel,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	if err := s.refreshLatest(ctx, productID); err != nil {
		return nil, err
	}
	if row.Status == model.AppReleaseStatusPublished {
		s.pruneAfterChange(ctx, productID)
	}
	return s.List(ctx, productID)
}

func (s *AppService) UpdateRelease(ctx context.Context, productID, releaseID uint, in AppReleasePatch) (*AppReleaseListView, error) {
	row, err := s.releaseInProduct(ctx, productID, releaseID)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{}
	if in.Notes != nil {
		updates["notes"] = strings.TrimSpace(*in.Notes)
	}
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		if !model.AppReleaseStatusAllowed(st) {
			return nil, ErrAppStatusInvalid
		}
		updates["status"] = st
		if st == model.AppReleaseStatusPublished && row.PubDate.IsZero() {
			updates["pub_date"] = time.Now().UTC()
		}
	}
	if in.Channel != nil {
		ch := strings.TrimSpace(*in.Channel)
		if !model.AppChannelAllowed(ch) {
			return nil, ErrAppChannelInvalid
		}
		updates["channel"] = ch
	}
	if in.Pinned != nil {
		updates["pinned"] = *in.Pinned
	}
	if len(updates) > 0 {
		if err := s.db.WithContext(ctx).Model(&model.ProductAppRelease{}).
			Where("id = ? AND product_id = ?", releaseID, productID).
			Updates(updates).Error; err != nil {
			return nil, err
		}
	}
	if err := s.refreshLatest(ctx, productID); err != nil {
		return nil, err
	}
	// 发布了新版本，或取消了永久保留：同组更旧的版本超出保留数时清理。
	if (in.Status != nil && strings.TrimSpace(*in.Status) == model.AppReleaseStatusPublished) || (in.Pinned != nil && !*in.Pinned) {
		s.pruneAfterChange(ctx, productID)
	}
	return s.List(ctx, productID)
}

func (s *AppService) DeleteRelease(ctx context.Context, productID, releaseID uint) (*AppReleaseListView, error) {
	row, err := s.releaseInProduct(ctx, productID, releaseID)
	if err != nil {
		return nil, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("release_id = ? AND product_id = ?", row.ID, productID).
			Delete(&model.ProductAppAsset{}).Error; err != nil {
			return err
		}
		if err := deleteReleaseManifests(tx, "release_id = ? AND product_id = ?", row.ID, productID); err != nil {
			return err
		}
		res := tx.Where("id = ? AND product_id = ?", row.ID, productID).
			Delete(&model.ProductAppRelease{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrAppReleaseNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := s.refreshLatest(ctx, productID); err != nil {
		return nil, err
	}
	return s.List(ctx, productID)
}

func (s *AppService) AddAsset(ctx context.Context, productID, releaseID uint, in AppAssetInput, userID uint) (*AppReleaseListView, error) {
	if _, err := s.releaseInProduct(ctx, productID, releaseID); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(in.Target)
	arch := strings.TrimSpace(in.Arch)
	kind := strings.TrimSpace(in.Kind)
	if !model.AppTargetAllowed(target) || !model.AppArchAllowed(arch) {
		return nil, ErrAppPlatformInvalid
	}
	if !model.AppAssetKindAllowed(kind) {
		return nil, ErrAppKindInvalid
	}
	variant := strings.ToLower(strings.TrimSpace(in.Variant))
	if !model.AppAssetVariantAllowed(variant) {
		return nil, ErrAppVariantInvalid
	}
	sig := strings.TrimSpace(in.Signature)
	if kind == model.AppAssetKindUpdater && sig == "" {
		return nil, ErrAppUpdaterNeedSig
	}
	f, err := s.files.Get(in.FileID)
	if err != nil {
		return nil, ErrAppFileInvalid
	}
	if f.SceneCode != appFileScene {
		return nil, ErrAppFileInvalid
	}
	// NV-25 / S7：安装包必须是商品所在店铺的文件（file_id 是自增主键，可以随便填别家店的）。
	if err := assertFileInProduct(s.db.WithContext(ctx), f, productID, userID); err != nil {
		if errors.Is(err, ErrFileNotFound) {
			return nil, ErrAppFileInvalid
		}
		return nil, err
	}
	if kind == model.AppAssetKindUpdater {
		var n int64
		// 同一版本、同一平台、同一变体只能有一个更新包，否则客户端不知道该下哪个
		if err := s.db.WithContext(ctx).Model(&model.ProductAppAsset{}).
			Where("release_id = ? AND product_id = ? AND target = ? AND arch = ? AND kind = ? AND variant = ?",
				releaseID, productID, target, arch, model.AppAssetKindUpdater, variant).
			Count(&n).Error; err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, ErrAppUpdaterDup
		}
	}
	row := model.ProductAppAsset{
		ReleaseID:        releaseID,
		ProductID:        productID,
		Target:           target,
		Arch:             arch,
		Kind:             kind,
		Variant:          variant,
		FileID:           f.ID,
		Signature:        sig,
		OriginalFilename: f.Filename,
		SHA256:           f.SHA256,
		Size:             f.Size,
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, ErrAppUpdaterDup
		}
		return nil, err
	}
	// 已发布的版本多了一个包：同组更旧的版本超出保留数时清理（见 mall_app_retention.go）。
	s.pruneAfterChange(ctx, productID)
	return s.List(ctx, productID)
}

func (s *AppService) DeleteAsset(ctx context.Context, productID, assetID uint) (*AppReleaseListView, error) {
	if err := s.requireApplicationProduct(productID); err != nil {
		return nil, err
	}
	res := s.db.WithContext(ctx).
		Where("id = ? AND product_id = ?", assetID, productID).
		Delete(&model.ProductAppAsset{})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrAppAssetNotFound
	}
	return s.List(ctx, productID)
}

func (s *AppService) listViews(ctx context.Context, productID uint) ([]AppReleaseView, error) {
	var releases []model.ProductAppRelease
	if err := s.db.WithContext(ctx).Where("product_id = ?", productID).
		Find(&releases).Error; err != nil {
		return nil, err
	}
	var assets []model.ProductAppAsset
	if err := s.db.WithContext(ctx).Where("product_id = ?", productID).
		Order("id asc").Find(&assets).Error; err != nil {
		return nil, err
	}
	byRel := map[uint][]AppAssetView{}
	for _, a := range assets {
		byRel[a.ReleaseID] = append(byRel[a.ReleaseID], assetView(a))
	}
	var manifests []model.ProductAppManifest
	if err := s.db.WithContext(ctx).Omit("manifest_gz", "signature").Where("product_id = ?", productID).
		Order("id asc").Find(&manifests).Error; err != nil {
		return nil, err
	}
	manByRel := map[uint][]AppManifestView{}
	for _, m := range manifests {
		manByRel[m.ReleaseID] = append(manByRel[m.ReleaseID], AppManifestView{
			ID: m.ID, Target: m.Target, Arch: m.Arch, AotID: m.AotID, FileCount: m.FileCount,
			TotalSize: m.TotalSize, HotCount: m.HotCount, HotSize: m.HotSize, CreatedAt: m.CreatedAt,
		})
	}
	out := make([]AppReleaseView, 0, len(releases))
	for _, r := range releases {
		items := byRel[r.ID]
		if items == nil {
			items = []AppAssetView{}
		}
		mans := manByRel[r.ID]
		if mans == nil {
			mans = []AppManifestView{}
		}
		out = append(out, AppReleaseView{
			ID: r.ID, ProductID: r.ProductID, Version: r.Version, Notes: r.Notes,
			PubDate: r.PubDate, Status: r.Status, Channel: r.Channel, IsLatest: r.IsLatest, Pinned: r.Pinned,
			Assets: items, Manifests: mans, CreatedAt: r.CreatedAt,
		})
	}
	sortAppReleasesDesc(out)
	markHotOnlyManifests(out)
	return out, nil
}

// markHotOnlyManifests 与同平台上一个（更低）版本的 aot_id 相同的清单标记为「仅热更」。
func markHotOnlyManifests(rows []AppReleaseView) {
	// rows 按版本从新到旧排好：从旧往新走，记下每个平台上一个 aot_id。
	prev := map[string]string{}
	for i := len(rows) - 1; i >= 0; i-- {
		for j := range rows[i].Manifests {
			m := &rows[i].Manifests[j]
			key := model.AppPlatformKey(m.Target, m.Arch)
			if last, ok := prev[key]; ok && m.AotID != "" && last == m.AotID {
				m.HotOnly = true
			}
			prev[key] = m.AotID
		}
	}
}

func sortAppReleasesDesc(rows []AppReleaseView) {
	for i := 0; i < len(rows); i++ {
		for j := i + 1; j < len(rows); j++ {
			if CompareSemver(rows[i].Version, rows[j].Version) < 0 {
				rows[i], rows[j] = rows[j], rows[i]
			}
		}
	}
}

func assetView(a model.ProductAppAsset) AppAssetView {
	return AppAssetView{
		ID: a.ID, ReleaseID: a.ReleaseID, Target: a.Target, Arch: a.Arch,
		Kind: a.Kind, Variant: a.Variant, FileID: a.FileID, Signature: a.Signature,
		OriginalFilename: a.OriginalFilename, SHA256: a.SHA256, Size: a.Size,
		CreatedAt: a.CreatedAt,
	}
}

func (s *AppService) requireApplicationProduct(productID uint) error {
	ok, err := ProductInApplicationCategory(s.db, productID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrAppWrongCategory
	}
	return nil
}

func (s *AppService) product(productID uint) (*model.Product, error) {
	var p model.Product
	if err := s.db.Select("id", "code", "status", "category_id").First(&p, productID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProductNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (s *AppService) releaseInProduct(ctx context.Context, productID, releaseID uint) (*model.ProductAppRelease, error) {
	if err := s.requireApplicationProduct(productID); err != nil {
		return nil, err
	}
	var row model.ProductAppRelease
	err := s.db.WithContext(ctx).Where("id = ? AND product_id = ?", releaseID, productID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAppReleaseNotFound
	}
	return &row, err
}

func (s *AppService) ensureVersionFree(productID uint, version string, exceptID uint) error {
	var rows []model.ProductAppRelease
	q := s.db.Select("id", "version").Where("product_id = ?", productID)
	if exceptID != 0 {
		q = q.Where("id <> ?", exceptID)
	}
	if err := q.Find(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		if strings.EqualFold(strings.TrimSpace(r.Version), version) || CompareSemver(r.Version, version) == 0 {
			return ErrAppVersionTaken
		}
	}
	return nil
}

func (s *AppService) refreshLatest(ctx context.Context, productID uint) error {
	var rows []model.ProductAppRelease
	// 「最新版」只看正式版：网页下载与 Tauri 更新不给测试版。
	if err := s.db.WithContext(ctx).Where("product_id = ? AND status = ? AND channel = ?", productID,
		model.AppReleaseStatusPublished, model.AppChannelStable).
		Find(&rows).Error; err != nil {
		return err
	}
	bestID := uint(0)
	bestVer := ""
	for _, r := range rows {
		if bestID == 0 || CompareSemver(r.Version, bestVer) > 0 {
			bestID = r.ID
			bestVer = r.Version
		}
	}
	if err := s.db.WithContext(ctx).Model(&model.ProductAppRelease{}).
		Where("product_id = ?", productID).
		Update("is_latest", false).Error; err != nil {
		return err
	}
	if bestID == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.ProductAppRelease{}).
		Where("id = ? AND product_id = ?", bestID, productID).
		Update("is_latest", true).Error
}

func assertAppHasInstaller(db *gorm.DB, productID uint) error {
	ok, err := ProductInApplicationCategory(db, productID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	return appInstallerProblem(db, productID)
}

// appInstallerProblem 同 assertAppHasInstaller，但不再判断分类。
func appInstallerProblem(db *gorm.DB, productID uint) error {
	var n int64
	err := db.Table("product_app_assets a").
		Joins("JOIN product_app_releases r ON r.id = a.release_id").
		Where("a.product_id = ? AND a.kind = ? AND r.status = ?",
			productID, model.AppAssetKindInstaller, model.AppReleaseStatusPublished).
		Count(&n).Error
	if err != nil {
		return err
	}
	if n == 0 {
		// 按补丁清单发布的应用（Unity 桌面端）：已发布的清单同样算可安装的版本。
		if err := db.Table("product_app_manifests m").
			Joins("JOIN product_app_releases r ON r.id = m.release_id").
			Where("m.product_id = ? AND r.status = ?", productID, model.AppReleaseStatusPublished).
			Count(&n).Error; err != nil {
			return err
		}
	}
	if n == 0 {
		return ErrAppNoInstaller
	}
	return nil
}

func ListPublicAppReleases(db *gorm.DB, productID uint) []PublicAppRelease {
	if db == nil || productID == 0 {
		return nil
	}
	var releases []model.ProductAppRelease
	if err := db.Where("product_id = ? AND status = ? AND channel = ?", productID, model.AppReleaseStatusPublished, model.AppChannelStable).
		Find(&releases).Error; err != nil || len(releases) == 0 {
		return nil
	}
	var assets []model.ProductAppAsset
	_ = db.Where("product_id = ?", productID).Find(&assets).Error
	plats := map[uint]map[string]struct{}{}
	for _, a := range assets {
		if plats[a.ReleaseID] == nil {
			plats[a.ReleaseID] = map[string]struct{}{}
		}
		plats[a.ReleaseID][model.AppPlatformKey(a.Target, a.Arch)] = struct{}{}
	}
	out := make([]PublicAppRelease, 0, len(releases))
	for _, r := range releases {
		keys := make([]string, 0)
		for k := range plats[r.ID] {
			keys = append(keys, k)
		}
		out = append(out, PublicAppRelease{
			Version: r.Version, Notes: r.Notes, PubDate: r.PubDate,
			IsLatest: r.IsLatest, Platforms: keys,
		})
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if CompareSemver(out[i].Version, out[j].Version) < 0 {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func newAppLicenseToken() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return model.AppLicenseTokenPrefix + hex.EncodeToString(raw[:]), nil
}

// ensureAppLicensesForPaidOrder 为订单中的应用程序商品签发许可证与累计授权（幂等）。
func ensureAppLicensesForPaidOrder(db *gorm.DB, order *model.Order) error {
	if db == nil || order == nil || order.ID == 0 || order.PaidAt == nil || order.BuyerUserID == 0 {
		return nil
	}
	if order.Status == model.OrderStatusClosed {
		return nil
	}
	type idRow struct {
		ProductID uint `gorm:"column:product_id"`
	}
	var idRows []idRow
	if err := db.Table("order_items oi").
		Select("DISTINCT sk.product_id AS product_id").
		Joins("JOIN skus sk ON sk.id = oi.sku_id").
		Where("oi.order_id = ?", order.ID).
		Scan(&idRows).Error; err != nil {
		return err
	}
	productIDs := make([]uint, 0, len(idRows))
	for _, r := range idRows {
		if r.ProductID != 0 {
			productIDs = append(productIDs, r.ProductID)
		}
	}
	for _, pid := range productIDs {
		// 应用程序商品发累计授权（订单、赠送、兑换、0 元领取、批量派单都走这里）。
		ok, err := ProductHasAppEntitlement(db, pid)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		var existing model.ProductAppLicense
		err = db.Where("user_id = ? AND product_id = ? AND order_id = ?", order.BuyerUserID, pid, order.ID).
			First(&existing).Error
		if err == nil {
			if existing.RevokedAt != nil {
				if err := db.Model(&existing).Update("revoked_at", nil).Error; err != nil {
					return err
				}
			}
			// 订单重开时解除入账吊销；也覆盖 BuyerBundle 的惰性重复调用（幂等）。
			if err := grantAppEntitlementForOrder(db, order, pid); err != nil {
				return err
			}
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		// 入账与许可证行相互独立：许可证是 token 载体，入账才是期限来源。
		// 两者都幂等，顺序无关。
		if err := grantAppEntitlementForOrder(db, order, pid); err != nil {
			return err
		}
		token, terr := newAppLicenseToken()
		if terr != nil {
			return terr
		}
		row := model.ProductAppLicense{
			ProductID: pid,
			UserID:    order.BuyerUserID,
			OrderID:   order.ID,
			Token:     token,
		}
		if err := db.Create(&row).Error; err != nil {
			if isUniqueViolation(err) {
				continue
			}
			return err
		}
	}
	return nil
}

func revokeAppLicensesForOrder(db *gorm.DB, orderID uint) error {
	if db == nil || orderID == 0 {
		return nil
	}
	now := time.Now()
	if err := db.Model(&model.ProductAppLicense{}).
		Where("order_id = ? AND revoked_at IS NULL", orderID).
		Update("revoked_at", &now).Error; err != nil {
		return err
	}
	// 关单精确扣回：吊销该订单的入账后整表重算，
	// 连带把后续订单的 max(effective, cursor) 起算点一并修正。
	return revokeAppGrantsForOrder(db, orderID)
}

// OrderHasApplicationDelivery 订单是否含发累计授权的商品（应用程序；网页安装包 / 许可证面板用）。
func (s *OrderService) OrderHasApplicationDelivery(order *model.Order) (bool, error) {
	if order == nil {
		return false, nil
	}
	var items []model.OrderItem
	if err := s.db.Where("order_id = ?", order.ID).Find(&items).Error; err != nil {
		return false, err
	}
	skuIDs := make([]uint, 0, len(items))
	for _, it := range items {
		if it.SkuID != 0 {
			skuIDs = append(skuIDs, it.SkuID)
		}
	}
	pids := CollectOrderProductIDs(s.db, order.ProductID, skuIDs)
	return AnyProductHasAppEntitlement(s.db, pids)
}

// SignedFileURL 安装包等文件在 S3 上时签一个下载地址（文件名用 name）；本地文件返回 ok=false，由调用方转发。
func (s *AppService) SignedFileURL(ctx context.Context, f *model.File, name string) (storage.SignedURL, bool, error) {
	if s.files == nil || f == nil {
		return storage.SignedURL{}, false, nil
	}
	return s.files.SignedURLFor(ctx, f, name, true)
}
