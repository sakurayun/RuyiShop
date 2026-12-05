package service

import (
	"context"
	"errors"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

// 应用安装包 / 更新包的保留策略：安装包、Tauri 更新包（增量包与带 TensorRT 的完整包）按
// 「通道 + 平台 + 架构 + 类型 + 变体」分组，Unity 热更清单按「通道 + 平台 + 架构」分组，每组只保留最近
// KeepReleases 个已发布版本（按 semver）的包；更旧的版本保留版本号与更新说明，删掉制品记录和文件
// （S3 对象按引用计数一起删）。清单删掉后不再被引用的热更文件由 AppPatchService 的清理任务回收。
// 草稿不动；标了「永久保留」的版本不清理、也不占保留名额。程序内更新只取最新的包，保留上一个版本用于回退和买家下载。
// 每个应用可在后台设置保留数、关闭自动清理（ProductAppRetention），没有设置时用下面的默认值。
const (
	appKeepReleasesDefault = 2
	appKeepReleasesMax     = 20
)

// appOrphanFileGrace 应用场景下没有任何引用的文件（删掉版本 / 制品后留下的，或上传了没挂到版本上的）
// 超过这个时间才回收：发布时先上传文件、再挂到版本上，不能删到正在发布的文件。
const appOrphanFileGrace = 24 * time.Hour

var ErrAppRetentionInvalid = errors.New("保留版本数需在 1 ~ 20 之间")

// AppRetentionSettings 一个应用的旧包清理设置。
type AppRetentionSettings struct {
	KeepReleases int  `json:"keep_releases"`
	AutoPrune    bool `json:"auto_prune"`
}

// AppPruneResult 一轮清理删掉的东西。
type AppPruneResult struct {
	Assets    int   `json:"assets"`
	Manifests int   `json:"manifests"`
	Files     int   `json:"files"`
	Bytes     int64 `json:"bytes"`
}

func (r *AppPruneResult) add(o AppPruneResult) {
	r.Assets += o.Assets
	r.Manifests += o.Manifests
	r.Files += o.Files
	r.Bytes += o.Bytes
}

// AppPruneItem 计划清理的一个包（制品或热更清单）。
type AppPruneItem struct {
	Type      string `json:"type"` // asset | manifest
	ID        uint   `json:"id"`
	ReleaseID uint   `json:"release_id"`
	Version   string `json:"version"`
	Channel   string `json:"channel"`
	Target    string `json:"target"`
	Arch      string `json:"arch"`
	Kind      string `json:"kind,omitempty"`
	Variant   string `json:"variant,omitempty"`
	Filename  string `json:"filename,omitempty"`
	Size      int64  `json:"size"`
	fileID    uint
}

// AppPrunePreview 按当前设置会清理哪些包（预览，不删除）。
type AppPrunePreview struct {
	Settings  AppRetentionSettings `json:"settings"`
	Items     []AppPruneItem       `json:"items"`
	Assets    int                  `json:"assets"`
	Manifests int                  `json:"manifests"`
	// Bytes 制品文件的总大小（同一个文件被别的制品共用时实际释放会少一些；热更清单释放多少取决于文件去重，不计入）。
	Bytes int64 `json:"bytes"`
}

// AppOrphanStats 应用场景下没有任何引用、等待回收的文件。
type AppOrphanStats struct {
	Count      int64 `json:"count"`
	Bytes      int64 `json:"bytes"`
	GraceHours int   `json:"grace_hours"`
}

// appReleaseNewer a 是否比 b 新（semver；同版本号按 id）。
func appReleaseNewer(a, b model.ProductAppRelease) bool {
	if c := CompareSemver(a.Version, b.Version); c != 0 {
		return c > 0
	}
	return a.ID > b.ID
}

// staleReleaseIDs 一组里每个元素所属的版本：只保留最近 keep 个版本，返回更旧的那些版本。
func staleReleaseIDs(releaseIDs []uint, rel map[uint]model.ProductAppRelease, keep int) map[uint]bool {
	seen := map[uint]bool{}
	distinct := make([]model.ProductAppRelease, 0, len(releaseIDs))
	for _, id := range releaseIDs {
		if !seen[id] {
			seen[id] = true
			distinct = append(distinct, rel[id])
		}
	}
	sort.Slice(distinct, func(i, j int) bool { return appReleaseNewer(distinct[i], distinct[j]) })
	stale := map[uint]bool{}
	for i := keep; i < len(distinct); i++ {
		stale[distinct[i].ID] = true
	}
	return stale
}

// Retention 应用的旧包清理设置（没有设置时为默认值）。
func (s *AppService) Retention(ctx context.Context, productID uint) (AppRetentionSettings, error) {
	out := AppRetentionSettings{KeepReleases: appKeepReleasesDefault, AutoPrune: true}
	var row model.ProductAppRetention
	err := s.db.WithContext(ctx).Where("product_id = ?", productID).Limit(1).Find(&row).Error
	if err != nil {
		return out, err
	}
	if row.ProductID != 0 {
		out = AppRetentionSettings{KeepReleases: row.KeepReleases, AutoPrune: row.AutoPrune}
	}
	return out, nil
}

// GetRetention 后台读取设置（校验是应用程序商品）。
func (s *AppService) GetRetention(ctx context.Context, productID uint) (AppRetentionSettings, error) {
	if err := s.requireApplicationProduct(productID); err != nil {
		return AppRetentionSettings{}, err
	}
	return s.Retention(ctx, productID)
}

// UpdateRetention 保存应用的旧包清理设置；自动清理开着时按新设置立即清理一次。
func (s *AppService) UpdateRetention(ctx context.Context, productID uint, in AppRetentionSettings) (AppRetentionSettings, error) {
	if err := s.requireApplicationProduct(productID); err != nil {
		return AppRetentionSettings{}, err
	}
	if in.KeepReleases < 1 || in.KeepReleases > appKeepReleasesMax {
		return AppRetentionSettings{}, ErrAppRetentionInvalid
	}
	row := model.ProductAppRetention{ProductID: productID, KeepReleases: in.KeepReleases, AutoPrune: in.AutoPrune, UpdatedAt: time.Now()}
	if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "product_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"keep_releases", "auto_prune", "updated_at"}),
	}).Create(&row).Error; err != nil {
		return AppRetentionSettings{}, err
	}
	if in.AutoPrune {
		s.pruneAfterChange(ctx, productID)
	}
	return in, nil
}

// planPrune 按保留数 keep 算出要清理的制品与热更清单（不删除）。
func (s *AppService) planPrune(ctx context.Context, productID uint, keep int) ([]AppPruneItem, error) {
	db := s.db.WithContext(ctx)
	var releases []model.ProductAppRelease
	if err := db.Where("product_id = ? AND status = ? AND NOT pinned", productID, model.AppReleaseStatusPublished).
		Find(&releases).Error; err != nil {
		return nil, err
	}
	if len(releases) <= keep {
		return nil, nil
	}
	rel := make(map[uint]model.ProductAppRelease, len(releases))
	for _, r := range releases {
		rel[r.ID] = r
	}
	var items []AppPruneItem

	// 安装包与更新包（草稿、永久保留的版本不在 rel 里，不参与）。
	var assets []model.ProductAppAsset
	if err := db.Where("product_id = ?", productID).Order("id").Find(&assets).Error; err != nil {
		return nil, err
	}
	type assetGroup struct{ channel, target, arch, kind, variant string }
	groups := map[assetGroup][]model.ProductAppAsset{}
	for _, a := range assets {
		if r, ok := rel[a.ReleaseID]; ok {
			k := assetGroup{r.Channel, a.Target, a.Arch, a.Kind, a.Variant}
			groups[k] = append(groups[k], a)
		}
	}
	for _, g := range groups {
		ids := make([]uint, 0, len(g))
		for _, a := range g {
			ids = append(ids, a.ReleaseID)
		}
		stale := staleReleaseIDs(ids, rel, keep)
		for _, a := range g {
			if r := rel[a.ReleaseID]; stale[a.ReleaseID] {
				items = append(items, AppPruneItem{Type: "asset", ID: a.ID, ReleaseID: r.ID, Version: r.Version, Channel: r.Channel,
					Target: a.Target, Arch: a.Arch, Kind: a.Kind, Variant: a.Variant, Filename: a.OriginalFilename,
					Size: a.Size, fileID: a.FileID})
			}
		}
	}

	// Unity 热更清单。
	var manifests []model.ProductAppManifest
	if err := db.Omit("manifest_gz", "signature").Where("product_id = ?", productID).Order("id").Find(&manifests).Error; err != nil {
		return nil, err
	}
	type manifestGroup struct{ channel, target, arch string }
	mgroups := map[manifestGroup][]model.ProductAppManifest{}
	for _, m := range manifests {
		if r, ok := rel[m.ReleaseID]; ok {
			k := manifestGroup{r.Channel, m.Target, m.Arch}
			mgroups[k] = append(mgroups[k], m)
		}
	}
	for _, g := range mgroups {
		ids := make([]uint, 0, len(g))
		for _, m := range g {
			ids = append(ids, m.ReleaseID)
		}
		stale := staleReleaseIDs(ids, rel, keep)
		for _, m := range g {
			if r := rel[m.ReleaseID]; stale[m.ReleaseID] {
				items = append(items, AppPruneItem{Type: "manifest", ID: m.ID, ReleaseID: r.ID, Version: r.Version, Channel: r.Channel,
					Target: m.Target, Arch: m.Arch, Size: m.TotalSize})
			}
		}
	}
	// 旧版本在前，同版本按平台排。
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.ReleaseID != b.ReleaseID {
			return appReleaseNewer(rel[b.ReleaseID], rel[a.ReleaseID])
		}
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		return a.ID < b.ID
	})
	return items, nil
}

// PreviewPrune 按当前设置会清理哪些包（不删除）。
func (s *AppService) PreviewPrune(ctx context.Context, productID uint) (*AppPrunePreview, error) {
	if err := s.requireApplicationProduct(productID); err != nil {
		return nil, err
	}
	set, err := s.Retention(ctx, productID)
	if err != nil {
		return nil, err
	}
	items, err := s.planPrune(ctx, productID, set.KeepReleases)
	if err != nil {
		return nil, err
	}
	out := &AppPrunePreview{Settings: set, Items: items}
	if out.Items == nil {
		out.Items = []AppPruneItem{}
	}
	for _, it := range items {
		if it.Type == "asset" {
			out.Assets++
			out.Bytes += it.Size
		} else {
			out.Manifests++
		}
	}
	return out, nil
}

// PruneNow 后台「立即清理」：按当前保留数清理一次（自动清理关着也照常执行）。
func (s *AppService) PruneNow(ctx context.Context, productID uint) (AppPruneResult, error) {
	if err := s.requireApplicationProduct(productID); err != nil {
		return AppPruneResult{}, err
	}
	set, err := s.Retention(ctx, productID)
	if err != nil {
		return AppPruneResult{}, err
	}
	return s.prune(ctx, productID, set.KeepReleases)
}

// PruneOldPackages 自动清理一个应用的旧包（该应用关掉了自动清理时什么都不做）。
func (s *AppService) PruneOldPackages(ctx context.Context, productID uint) (AppPruneResult, error) {
	set, err := s.Retention(ctx, productID)
	if err != nil || !set.AutoPrune {
		return AppPruneResult{}, err
	}
	return s.prune(ctx, productID, set.KeepReleases)
}

func (s *AppService) prune(ctx context.Context, productID uint, keep int) (AppPruneResult, error) {
	var res AppPruneResult
	items, err := s.planPrune(ctx, productID, keep)
	if err != nil {
		return res, err
	}
	var manifestIDs []uint
	for _, it := range items {
		if it.Type == "manifest" {
			manifestIDs = append(manifestIDs, it.ID)
			continue
		}
		r, err := s.deleteAssetAndFile(ctx, it.ID, it.fileID)
		if err != nil {
			return res, err
		}
		res.add(r)
	}
	if len(manifestIDs) > 0 {
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return deleteReleaseManifests(tx, "id IN ?", manifestIDs)
		}); err != nil {
			return res, err
		}
		res.Manifests += len(manifestIDs)
	}
	return res, nil
}

// deleteAssetAndFile 删掉一个制品记录；它的文件不再被任何地方引用时一起删（S3 对象按引用计数删）。
func (s *AppService) deleteAssetAndFile(ctx context.Context, assetID, fileID uint) (AppPruneResult, error) {
	var res AppPruneResult
	del := s.db.WithContext(ctx).Where("id = ?", assetID).Delete(&model.ProductAppAsset{})
	if del.Error != nil {
		return res, del.Error
	}
	res.Assets = int(del.RowsAffected)
	f, err := s.files.Get(fileID)
	if errors.Is(err, ErrFileNotFound) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	switch err := s.files.deleteFileRow(ctx, f, nil); {
	case errors.Is(err, ErrFileInUse):
		// 别的制品还用着同一个文件：留着
	case err != nil:
		return res, err
	default:
		res.Files, res.Bytes = 1, f.Size
	}
	return res, nil
}

// orphanAppFiles 应用场景下超过宽限期、没有任何制品引用的文件。
func (s *AppService) orphanAppFiles(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Model(&model.File{}).
		Where("scene_code = ? AND created_at < ?", appFileScene, time.Now().Add(-appOrphanFileGrace)).
		Where("NOT EXISTS (SELECT 1 FROM product_app_assets a WHERE a.file_id = files.id)")
}

// OrphanFileStats 等待回收的应用孤儿文件（超管存储页显示）。
func (s *AppService) OrphanFileStats(ctx context.Context) (AppOrphanStats, error) {
	var row struct {
		Count int64
		Bytes int64
	}
	err := s.orphanAppFiles(ctx).Select("COUNT(*) AS count, COALESCE(SUM(size), 0) AS bytes").Scan(&row).Error
	return AppOrphanStats{Count: row.Count, Bytes: row.Bytes, GraceHours: int(appOrphanFileGrace / time.Hour)}, err
}

// PruneOrphanFiles 回收应用场景下已经没有任何引用的文件（删掉版本 / 制品后留下的），每轮最多 limit 个。
func (s *AppService) PruneOrphanFiles(ctx context.Context, limit int) (AppPruneResult, error) {
	var res AppPruneResult
	var files []model.File
	if err := s.orphanAppFiles(ctx).Order("id").Limit(limit).Find(&files).Error; err != nil {
		return res, err
	}
	for i := range files {
		switch err := s.files.deleteFileRow(ctx, &files[i], nil); {
		case errors.Is(err, ErrFileInUse), errors.Is(err, ErrFileNotFound):
		case err != nil:
			return res, err
		default:
			res.Files++
			res.Bytes += files[i].Size
		}
	}
	return res, nil
}

// PruneAllOrphanFiles 超管「立即清理」：分批回收全部应用孤儿文件（单次最多 appOrphanPruneMax 个）。
func (s *AppService) PruneAllOrphanFiles(ctx context.Context) (AppPruneResult, error) {
	const batch, appOrphanPruneMax = 200, 5000
	var res AppPruneResult
	for res.Files < appOrphanPruneMax {
		r, err := s.PruneOrphanFiles(ctx, batch)
		res.add(r)
		if err != nil || r.Files == 0 {
			return res, err
		}
	}
	return res, nil
}

// PruneAllPackages 所有开着自动清理的应用按保留策略清理一遍，并回收孤儿文件（定时任务调用）。
func (s *AppService) PruneAllPackages(ctx context.Context) (AppPruneResult, error) {
	var res AppPruneResult
	var productIDs []uint
	if err := s.db.WithContext(ctx).Model(&model.ProductAppRelease{}).
		Where("status = ?", model.AppReleaseStatusPublished).Distinct().Pluck("product_id", &productIDs).Error; err != nil {
		return res, err
	}
	for _, id := range productIDs {
		r, err := s.PruneOldPackages(ctx, id)
		res.add(r)
		if err != nil {
			return res, err
		}
	}
	r, err := s.PruneOrphanFiles(ctx, 500)
	res.add(r)
	return res, err
}

// pruneAfterChange 发布版本 / 上传制品 / 改设置后清理这个商品的旧包（失败只记日志、不影响这次请求，定时任务会兜底）。
func (s *AppService) pruneAfterChange(ctx context.Context, productID uint) {
	res, err := s.PruneOldPackages(ctx, productID)
	if logger.L == nil {
		return
	}
	if err != nil {
		logger.L.Warn("app packages prune", "product", productID, "err", err)
		return
	}
	if res.Assets > 0 || res.Manifests > 0 {
		logger.L.Info("app packages pruned", "product", productID, "assets", res.Assets,
			"manifests", res.Manifests, "files", res.Files, "bytes", res.Bytes)
	}
}
