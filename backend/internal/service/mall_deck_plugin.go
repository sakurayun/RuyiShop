package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"path/filepath"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/vtdplugin"
	"gorm.io/gorm"
)

const (
	deckPluginFileScene = "mall-deck-plugin"
	deckPluginOwnerType = "mall.product.deck-plugin"
)

var (
	ErrDeckPluginWrongCategory  = errors.New("仅 Deck 插件分类商品可上传插件包")
	ErrDeckPluginNotFound       = errors.New("插件发行版本不存在")
	ErrDeckPluginNoRelease      = errors.New("上架前请先上传至少一个 Deck 插件版本")
	ErrDeckPluginExt            = errors.New("请上传 .vtdplugin 插件包")
	ErrDeckPluginIDLocked       = errors.New("该商品已绑定其它插件包名")
	ErrDeckPluginIDTaken        = errors.New("该插件包名已用于其它商品")
	ErrDeckPluginLastRelease    = errors.New("已上架商品不能删除最后一个插件版本")
	ErrDeckPluginNotPurchased   = errors.New("purchase required")
	ErrDeckPluginNoPackage      = errors.New("该订单没有 Deck 插件包")
	ErrDeckPluginClientOnly     = errors.New("请在 VtubeDeck 客户端中打开")
	ErrDeckPluginVerifyFail     = errors.New("插件包校验未通过")
	ErrDeckPluginLicenseExpired = errors.New("插件许可证已过期")
	ErrDeckPluginNoCover        = errors.New("插件包内没有可用的 icon 封面")
)

type DeckPluginService struct {
	db       *gorm.DB
	files    *FileService
	settings *SettingService
}

func NewMallDeckPlugin(db *gorm.DB, files *FileService, settings *SettingService) *DeckPluginService {
	return &DeckPluginService{db: db, files: files, settings: settings}
}

type DeckPluginReleaseView struct {
	ID               uint      `json:"id"`
	ProductID        uint      `json:"product_id"`
	PluginID         string    `json:"plugin_id"`
	PluginIDMD5      string    `json:"plugin_id_md5"`
	Version          string    `json:"version"`
	FileID           uint      `json:"file_id"`
	FileMD5          string    `json:"file_md5"`
	FileSHA256       string    `json:"file_sha256"`
	Signature        string    `json:"signature"`
	IsLatest         bool      `json:"is_latest"`
	OriginalFilename string    `json:"original_filename"`
	ReadmeMD         string    `json:"readme_md"`
	UploadedAt       time.Time `json:"uploaded_at"`
}

type ProductPluginUpdate struct {
	Version    string    `json:"version"`
	UploadedAt time.Time `json:"uploaded_at"`
	ReadmeMD   string    `json:"readme_md"`
	IsLatest   bool      `json:"is_latest"`
}

type DeckPluginListView struct {
	PluginID string                  `json:"plugin_id,omitempty"`
	Items    []DeckPluginReleaseView `json:"items"`
}

func logDeckCoverWarn(msg string, kv ...any) {
	if logger.L == nil {
		return
	}
	logger.L.Warn(msg, kv...)
}

func toDeckPluginView(row model.ProductDeckPluginRelease) DeckPluginReleaseView {
	return DeckPluginReleaseView{
		ID:               row.ID,
		ProductID:        row.ProductID,
		PluginID:         row.PluginID,
		PluginIDMD5:      row.PluginIDMD5,
		Version:          row.Version,
		FileID:           row.FileID,
		FileMD5:          row.FileMD5,
		FileSHA256:       row.FileSHA256,
		Signature:        row.Signature,
		IsLatest:         row.IsLatest,
		OriginalFilename: row.OriginalFilename,
		ReadmeMD:         row.ReadmeMD,
		UploadedAt:       row.UpdatedAt,
	}
}

func deckPluginExtOK(filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	return ext == ".vtdplugin" || ext == ".zip"
}

// List 商家后台：该商品全部发行版本，最新在前。
func (s *DeckPluginService) List(ctx context.Context, productID uint) (*DeckPluginListView, error) {
	if productID == 0 {
		return nil, ErrProductNotFound
	}
	var rows []model.ProductDeckPluginRelease
	if err := s.db.WithContext(ctx).
		Where("product_id = ?", productID).
		Order("is_latest desc, id desc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := &DeckPluginListView{Items: make([]DeckPluginReleaseView, 0, len(rows))}
	for _, row := range rows {
		if out.PluginID == "" {
			out.PluginID = row.PluginID
		}
		out.Items = append(out.Items, toDeckPluginView(row))
	}
	if err := s.fillCoverFromReleases(ctx, productID, rows); err != nil {
		logDeckCoverWarn("deck plugin cover list backfill", "product_id", productID, "err", err)
	}
	return out, nil
}

// Upload 解析 zip、签发 HMAC、写入或替换同一 version。
func (s *DeckPluginService) Upload(ctx context.Context, productID uint, header *multipart.FileHeader, userID uint) (*DeckPluginListView, error) {
	if productID == 0 {
		return nil, ErrProductNotFound
	}
	ok, err := ProductInDeckPluginCategory(s.db, productID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrDeckPluginWrongCategory
	}
	if header == nil || !deckPluginExtOK(header.Filename) {
		return nil, ErrDeckPluginExt
	}
	src, err := header.Open()
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(src, vtdplugin.MaxZipBytes+1))
	_ = src.Close()
	if err != nil {
		return nil, err
	}
	if len(raw) > vtdplugin.MaxZipBytes {
		return nil, vtdplugin.ErrTooLarge
	}
	pkg, err := vtdplugin.ParseZip(raw)
	if err != nil {
		return nil, err
	}
	fileMD5 := vtdplugin.FileMD5(raw)
	pluginIDMD5 := vtdplugin.PluginIDMD5(pkg.ID)

	if err := s.assertPluginIDAllowed(ctx, productID, pkg.ID); err != nil {
		return nil, err
	}

	secret, err := s.settings.GetDeckPluginSecret(ctx)
	if err != nil {
		return nil, err
	}
	signature := vtdplugin.Sign(secret, pkg.ID, pkg.Version, fileMD5)

	mid, err := productMerchantID(s.db.WithContext(ctx), productID)
	if err != nil {
		return nil, err
	}
	f, err := s.files.Upload(ctx, deckPluginFileScene, header, userID, deckPluginOwnerType, ForMerchant(mid))
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = s.files.Delete(ctx, f.ID, userID) }
	// 同版本重传时被替换的旧包：提交之后再删（Delete 会拒绝删除仍被版本行引用的文件）。
	var replacedFileID uint

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.ProductDeckPluginRelease{}).
			Where("product_id = ?", productID).
			Update("is_latest", false).Error; err != nil {
			return err
		}
		var existing model.ProductDeckPluginRelease
		findErr := tx.Where("product_id = ? AND version = ?", productID, pkg.Version).First(&existing).Error
		switch {
		case errors.Is(findErr, gorm.ErrRecordNotFound):
			row := model.ProductDeckPluginRelease{
				ProductID:        productID,
				PluginID:         pkg.ID,
				PluginIDMD5:      pluginIDMD5,
				Version:          pkg.Version,
				FileID:           f.ID,
				FileMD5:          fileMD5,
				FileSHA256:       f.SHA256,
				Signature:        signature,
				IsLatest:         true,
				OriginalFilename: header.Filename,
				ReadmeMD:         pkg.Readme,
			}
			return tx.Create(&row).Error
		case findErr != nil:
			return findErr
		default:
			oldFileID := existing.FileID
			updates := map[string]any{
				"plugin_id":         pkg.ID,
				"plugin_id_md5":     pluginIDMD5,
				"file_id":           f.ID,
				"file_md5":          fileMD5,
				"file_sha256":       f.SHA256,
				"signature":         signature,
				"is_latest":         true,
				"original_filename": header.Filename,
				"readme_md":         pkg.Readme,
				"updated_at":        time.Now(),
			}
			if err := tx.Model(&existing).Updates(updates).Error; err != nil {
				return err
			}
			if oldFileID != 0 && oldFileID != f.ID {
				replacedFileID = oldFileID
			}
			return nil
		}
	})
	if err != nil {
		cleanup()
		return nil, err
	}
	if replacedFileID != 0 {
		_ = s.files.Delete(ctx, replacedFileID, userID)
	}
	s.maybeFillProductCover(ctx, productID, pkg, userID)
	if err := s.fillProductCopy(ctx, productID, pkg.Readme, true); err != nil {
		logDeckCoverWarn("deck plugin copy fill", "product_id", productID, "err", err)
	}
	return s.List(ctx, productID)
}

func coverImageExtOK(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg":
		return true
	default:
		return false
	}
}

func (s *DeckPluginService) maybeFillProductCover(ctx context.Context, productID uint, pkg *vtdplugin.ParsedPackage, userID uint) {
	if err := s.fillProductCover(ctx, productID, pkg, userID); err != nil {
		logDeckCoverWarn("deck plugin cover fill", "product_id", productID, "err", err)
	}
}

// fillProductCover 在商品封面为空时，把 plugin.json 声明的 icon 写入 cover_url 与商品级 media。
// 没有 icon 字节时再回退 MallCover（defaultCover / covers[0]）。
func (s *DeckPluginService) fillProductCover(ctx context.Context, productID uint, pkg *vtdplugin.ParsedPackage, userID uint) error {
	if s == nil || s.files == nil || pkg == nil {
		return nil
	}
	name, data := strings.TrimSpace(pkg.IconName), pkg.IconBytes
	if name == "" || len(data) == 0 {
		name, data = pkg.MallCover()
	}
	if name == "" || len(data) == 0 || !coverImageExtOK(name) {
		return ErrDeckPluginNoCover
	}
	var product model.Product
	if err := s.db.WithContext(ctx).Select("id", "cover_url").First(&product, productID).Error; err != nil {
		return err
	}
	if strings.TrimSpace(product.CoverURL) != "" {
		return nil
	}
	ownerType := fmt.Sprintf("mall.product.%d.cover", productID)
	file, err := s.files.StoreOwnedBytes(ctx, "mall", name, data, userID, ownerType)
	if err != nil {
		return err
	}
	if file == nil {
		return nil
	}
	url := strings.TrimSpace(file.URL)
	if url == "" {
		url, err = s.files.PublicURL(file.ID)
		if err != nil || url == "" {
			return err
		}
	}
	res := s.db.WithContext(ctx).Model(&model.Product{}).
		Where("id = ? AND (cover_url = '' OR cover_url IS NULL)", productID).
		Updates(map[string]any{
			"cover_url":    url,
			"cover_width":  file.Width,
			"cover_height": file.Height,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return nil
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.ProductMedia{}).
		Where("product_id = ? AND kind = ? AND scope = ?", productID, model.MediaKindCover, model.MediaScopeProduct).
		Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return s.db.WithContext(ctx).Create(&model.ProductMedia{
		ProductID: productID,
		Kind:      model.MediaKindCover,
		URL:       url,
		SortOrder: 0,
		Scope:     model.MediaScopeProduct,
	}).Error
}

func (s *DeckPluginService) fillCoverFromReleases(ctx context.Context, productID uint, rows []model.ProductDeckPluginRelease) error {
	if s == nil || s.files == nil || productID == 0 || len(rows) == 0 {
		return nil
	}
	var product model.Product
	if err := s.db.WithContext(ctx).Select("id", "cover_url").First(&product, productID).Error; err != nil {
		return err
	}
	if strings.TrimSpace(product.CoverURL) != "" {
		return nil
	}
	var latest model.ProductDeckPluginRelease
	for _, row := range rows {
		if row.IsLatest && row.FileID != 0 {
			latest = row
			break
		}
	}
	if latest.FileID == 0 {
		latest = rows[0]
	}
	if latest.FileID == 0 {
		return ErrDeckPluginNoRelease
	}
	f, _, rc, err := s.files.Open(ctx, latest.FileID)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(rc, vtdplugin.MaxZipBytes+1))
	_ = rc.Close()
	if err != nil {
		return err
	}
	if len(raw) > vtdplugin.MaxZipBytes {
		return vtdplugin.ErrTooLarge
	}
	pkg, err := vtdplugin.ParseZip(raw)
	if err != nil {
		return err
	}
	ownerID := uint(0)
	if f != nil {
		ownerID = f.OwnerID
	}
	return s.fillProductCover(ctx, productID, pkg, ownerID)
}

// EnsureCover 商品封面为空且已有插件包时，从最新包的 plugin.json icon 回填。
func (s *DeckPluginService) EnsureCover(ctx context.Context, productID uint) {
	if s == nil || productID == 0 {
		return
	}
	var rows []model.ProductDeckPluginRelease
	if err := s.db.WithContext(ctx).
		Where("product_id = ?", productID).
		Order("is_latest desc, id desc").
		Find(&rows).Error; err != nil || len(rows) == 0 {
		return
	}
	if err := s.fillCoverFromReleases(ctx, productID, rows); err != nil {
		logDeckCoverWarn("deck plugin cover ensure", "product_id", productID, "err", err)
	}
}

// SyncCoverFromLatest 重新读取已上传的最新插件包，用 plugin.json icon 补空的商品封面。
func (s *DeckPluginService) SyncCoverFromLatest(ctx context.Context, productID uint) (*DeckPluginListView, error) {
	if productID == 0 {
		return nil, ErrProductNotFound
	}
	var rows []model.ProductDeckPluginRelease
	if err := s.db.WithContext(ctx).
		Where("product_id = ?", productID).
		Order("is_latest desc, id desc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrDeckPluginNoRelease
	}
	if err := s.fillCoverFromReleases(ctx, productID, rows); err != nil {
		return nil, err
	}
	readme := latestReleaseReadme(rows)
	if err := s.fillProductCopy(ctx, productID, readme, true); err != nil {
		logDeckCoverWarn("deck plugin copy sync", "product_id", productID, "err", err)
	}
	var cover string
	if err := s.db.WithContext(ctx).Model(&model.Product{}).
		Select("cover_url").Where("id = ?", productID).Scan(&cover).Error; err != nil {
		return nil, err
	}
	if strings.TrimSpace(cover) == "" {
		return nil, ErrDeckPluginNoCover
	}
	return s.List(ctx, productID)
}

// BackfillAllEmptyCovers 扫描封面为空、但已有插件包的商品，从包内 icon 补封面。
func (s *DeckPluginService) BackfillAllEmptyCovers(ctx context.Context) int {
	if s == nil || s.db == nil {
		return 0
	}
	var ids []uint
	err := s.db.WithContext(ctx).
		Table("product_deck_plugin_releases AS r").
		Select("DISTINCT r.product_id").
		Joins("JOIN products p ON p.id = r.product_id").
		Where("p.cover_url = '' OR p.cover_url IS NULL").
		Pluck("r.product_id", &ids).Error
	if err != nil || len(ids) == 0 {
		if err != nil {
			logDeckCoverWarn("deck plugin cover backfill all", "err", err)
		}
		return 0
	}
	filled := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return filled
		}
		s.EnsureCover(ctx, id)
		var cover string
		if err := s.db.WithContext(ctx).Model(&model.Product{}).
			Select("cover_url").Where("id = ?", id).Scan(&cover).Error; err != nil {
			continue
		}
		if strings.TrimSpace(cover) != "" {
			filled++
		}
	}
	return filled
}

func latestReleaseReadme(rows []model.ProductDeckPluginRelease) string {
	for _, row := range rows {
		if row.IsLatest && strings.TrimSpace(row.ReadmeMD) != "" {
			return row.ReadmeMD
		}
	}
	for _, row := range rows {
		if strings.TrimSpace(row.ReadmeMD) != "" {
			return row.ReadmeMD
		}
	}
	return ""
}

// fillProductCopy 用 readme 版本标题之前的功能介绍写入列表摘要和详情。
// force 为 true 时覆盖已有内容（上传新版本）；否则只填空（含编辑器空 HTML）。
func (s *DeckPluginService) fillProductCopy(ctx context.Context, productID uint, readme string, force bool) error {
	if s == nil || s.db == nil || productID == 0 {
		return nil
	}
	intro := vtdplugin.ReadmeIntro(readme)
	brief := vtdplugin.ReadmeBrief(intro, vtdplugin.DefaultBriefRunes)
	detail := SanitizeHTML(vtdplugin.ReadmeHTML(intro))
	if brief == "" && detail == "" {
		return nil
	}
	var product model.Product
	if err := s.db.WithContext(ctx).Select("id", "brief", "detail_md").First(&product, productID).Error; err != nil {
		return err
	}
	updates := map[string]any{}
	if brief != "" && (force || vtdplugin.IsBlankCopy(product.Brief)) {
		updates["brief"] = brief
	}
	if detail != "" && (force || vtdplugin.IsBlankCopy(product.DetailMD)) {
		updates["detail_md"] = detail
	}
	if len(updates) == 0 {
		return nil
	}
	return s.db.WithContext(ctx).Model(&model.Product{}).
		Where("id = ?", productID).
		Updates(updates).Error
}

// EnsureCopy 商品摘要或详情为空且已有插件 readme 时，从最新发行回填。
func (s *DeckPluginService) EnsureCopy(ctx context.Context, productID uint) {
	if s == nil || s.db == nil || productID == 0 {
		return
	}
	var product model.Product
	if err := s.db.WithContext(ctx).Select("id", "brief", "detail_md").First(&product, productID).Error; err != nil {
		return
	}
	if !vtdplugin.IsBlankCopy(product.Brief) && !vtdplugin.IsBlankCopy(product.DetailMD) {
		return
	}
	var latest model.ProductDeckPluginRelease
	err := s.db.WithContext(ctx).
		Where("product_id = ? AND readme_md <> ''", productID).
		Order("is_latest desc, id desc").
		First(&latest).Error
	if err != nil {
		return
	}
	if err := s.fillProductCopy(ctx, productID, latest.ReadmeMD, false); err != nil {
		logDeckCoverWarn("deck plugin copy ensure", "product_id", productID, "err", err)
	}
}

// BackfillAllEmptyCopy 扫描摘要或详情为空、但已有插件 readme 的商品并回填。
func (s *DeckPluginService) BackfillAllEmptyCopy(ctx context.Context) int {
	if s == nil || s.db == nil {
		return 0
	}
	var ids []uint
	err := s.db.WithContext(ctx).
		Table("product_deck_plugin_releases AS r").
		Select("DISTINCT r.product_id").
		Joins("JOIN products p ON p.id = r.product_id").
		Pluck("r.product_id", &ids).Error
	if err != nil || len(ids) == 0 {
		if err != nil {
			logDeckCoverWarn("deck plugin copy backfill all", "err", err)
		}
		return 0
	}
	filled := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return filled
		}
		s.EnsureCopy(ctx, id)
		var row model.Product
		if err := s.db.WithContext(ctx).Select("brief", "detail_md").First(&row, id).Error; err != nil {
			continue
		}
		if strings.TrimSpace(row.Brief) != "" || strings.TrimSpace(row.DetailMD) != "" {
			filled++
		}
	}
	return filled
}

func ListProductPluginUpdates(db *gorm.DB, productID uint) []ProductPluginUpdate {
	var rows []model.ProductDeckPluginRelease
	if err := db.Where("product_id = ?", productID).
		Order("is_latest desc, updated_at desc, id desc").
		Find(&rows).Error; err != nil {
		return nil
	}
	out := make([]ProductPluginUpdate, 0, len(rows))
	for _, r := range rows {
		notes := vtdplugin.ReadmeUpdateNotes(r.ReadmeMD, r.Version)
		if strings.TrimSpace(notes) == "" {
			continue
		}
		out = append(out, ProductPluginUpdate{
			Version:    r.Version,
			UploadedAt: r.UpdatedAt,
			ReadmeMD:   notes,
			IsLatest:   r.IsLatest,
		})
	}
	return out
}

func (s *DeckPluginService) assertPluginIDAllowed(ctx context.Context, productID uint, pluginID string) error {
	var other model.ProductDeckPluginRelease
	err := s.db.WithContext(ctx).
		Where("plugin_id = ? AND product_id <> ?", pluginID, productID).
		First(&other).Error
	if err == nil {
		return ErrDeckPluginIDTaken
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var own model.ProductDeckPluginRelease
	err = s.db.WithContext(ctx).Where("product_id = ?", productID).First(&own).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if own.PluginID != pluginID {
		return ErrDeckPluginIDLocked
	}
	return nil
}

// DeleteVersion 删除某一 version。已上架且只剩最后一个版本时拒绝。
func (s *DeckPluginService) DeleteVersion(ctx context.Context, productID uint, version string, userID uint) (*DeckPluginListView, error) {
	version = strings.TrimSpace(version)
	if productID == 0 || version == "" {
		return nil, ErrDeckPluginNotFound
	}
	var row model.ProductDeckPluginRelease
	err := s.db.WithContext(ctx).Where("product_id = ? AND version = ?", productID, version).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrDeckPluginNotFound
	}
	if err != nil {
		return nil, err
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.ProductDeckPluginRelease{}).
		Where("product_id = ?", productID).Count(&n).Error; err != nil {
		return nil, err
	}
	var product model.Product
	if err := s.db.WithContext(ctx).Select("id", "status").First(&product, productID).Error; err != nil {
		return nil, err
	}
	if n <= 1 && product.Status == model.ProductStatusListed {
		return nil, ErrDeckPluginLastRelease
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&row).Error; err != nil {
			return err
		}
		if !row.IsLatest {
			return nil
		}
		var next model.ProductDeckPluginRelease
		nerr := tx.Where("product_id = ?", productID).Order("id desc").First(&next).Error
		if errors.Is(nerr, gorm.ErrRecordNotFound) {
			return nil
		}
		if nerr != nil {
			return nerr
		}
		return tx.Model(&next).Update("is_latest", true).Error
	})
	if err != nil {
		return nil, err
	}
	if row.FileID != 0 {
		_ = s.files.Delete(ctx, row.FileID, userID)
	}
	return s.List(ctx, productID)
}

func assertDeckPluginHasRelease(db *gorm.DB, productID uint) error {
	ok, err := ProductInDeckPluginCategory(db, productID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	return deckReleaseProblem(db, productID)
}

// deckReleaseProblem 同 assertDeckPluginHasRelease，但不再判断分类。
func deckReleaseProblem(db *gorm.DB, productID uint) error {
	var n int64
	if err := db.Model(&model.ProductDeckPluginRelease{}).Where("product_id = ?", productID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrDeckPluginNoRelease
	}
	return nil
}
