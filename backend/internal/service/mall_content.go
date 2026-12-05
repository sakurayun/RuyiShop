package service

import (
	"errors"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 内容区服务：媒体 / 参数 / 交付流程 / 附件。
// QA 与 Review 在 mall_qa.go 里独立。

var (
	ErrMediaNotFound        = errors.New("媒体不存在")
	ErrAttributeNotFound    = errors.New("属性不存在")
	ErrDeliveryStepNotFound = errors.New("发货流程节点不存在")
	ErrAttachmentNotFound   = errors.New("附件不存在")
	ErrInvalidMediaKind     = errors.New("无效的媒体类型")
)

type ContentService struct{ db *gorm.DB }

func NewMallContent(db *gorm.DB) *ContentService { return &ContentService{db: db} }

// === 媒体 ===

type MediaInput struct {
	Kind          string `json:"kind"`
	URL           string `json:"url"`
	SortOrder     int    `json:"sort_order"`
	Scope         string `json:"scope,omitempty"`
	SkuID         *uint  `json:"sku_id,omitempty"`
	AddonOptionID *uint  `json:"addon_option_id,omitempty"`
	SpecOptionID  *uint  `json:"spec_option_id,omitempty"`
}

func validMediaKind(k string) bool {
	switch k {
	case model.MediaKindCover, model.MediaKindGallery, model.MediaKindVideo:
		return true
	}
	return false
}

func validMediaScope(s string) bool {
	switch s {
	case "",
		model.MediaScopeProduct,
		model.MediaScopeSku,
		model.MediaScopeAddonOption,
		model.MediaScopeSpecOption:
		return true
	}
	return false
}

// normalizeMediaScope 把空字符串视作 product（保持向后兼容现有调用方）。
func normalizeMediaScope(s string) string {
	if s == "" {
		return model.MediaScopeProduct
	}
	return s
}

func (s *ContentService) ListMedia(productID uint) ([]model.ProductMedia, error) {
	var rows []model.ProductMedia
	err := s.db.Where("product_id = ?", productID).Order("sort_order asc, id asc").Find(&rows).Error
	return rows, err
}

func (s *ContentService) AddMedia(productID uint, in MediaInput) (*model.ProductMedia, error) {
	if !validMediaKind(in.Kind) {
		return nil, ErrInvalidMediaKind
	}
	if !validMediaScope(in.Scope) {
		return nil, errors.New("无效的媒体作用域")
	}
	if strings.TrimSpace(in.URL) == "" {
		return nil, errors.New("URL 不能为空")
	}
	scope := normalizeMediaScope(in.Scope)
	row := model.ProductMedia{
		ProductID:     productID,
		Kind:          in.Kind,
		URL:           in.URL,
		SortOrder:     in.SortOrder,
		Scope:         scope,
		SkuID:         in.SkuID,
		AddonOptionID: in.AddonOptionID,
		SpecOptionID:  in.SpecOptionID,
	}
	if err := s.db.Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// UpdateMedia productID 为路由 :id 商品；按 product_id 约束加载，防止「自有商品 id + 他商品 mediaId」越权。
func (s *ContentService) UpdateMedia(productID, id uint, in MediaInput) (*model.ProductMedia, error) {
	var row model.ProductMedia
	if err := s.db.Where("id = ? AND product_id = ?", id, productID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMediaNotFound
		}
		return nil, err
	}
	updates := map[string]any{"sort_order": in.SortOrder}
	if in.Kind != "" {
		if !validMediaKind(in.Kind) {
			return nil, ErrInvalidMediaKind
		}
		updates["kind"] = in.Kind
	}
	if strings.TrimSpace(in.URL) != "" {
		updates["url"] = in.URL
	}
	if in.Scope != "" {
		if !validMediaScope(in.Scope) {
			return nil, errors.New("无效的媒体作用域")
		}
		updates["scope"] = in.Scope
	}
	// FK 字段允许显式置 nil（让前端能解除关联），故只要 input 出现就尊重之
	updates["sku_id"] = in.SkuID
	updates["addon_option_id"] = in.AddonOptionID
	updates["spec_option_id"] = in.SpecOptionID
	if err := s.db.Model(&row).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := s.db.First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *ContentService) DeleteMedia(productID, id uint) error {
	res := s.db.Where("product_id = ?", productID).Delete(&model.ProductMedia{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrMediaNotFound
	}
	return nil
}

// === 参数表 ===

type AttributeInput struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Group     string `json:"group"`
	SortOrder int    `json:"sort_order"`
}

func (s *ContentService) ListAttributes(productID uint) ([]model.ProductAttribute, error) {
	var rows []model.ProductAttribute
	err := s.db.Where("product_id = ?", productID).Order("sort_order asc, id asc").Find(&rows).Error
	return rows, err
}

func (s *ContentService) AddAttribute(productID uint, in AttributeInput) (*model.ProductAttribute, error) {
	if strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("名称不能为空")
	}
	row := model.ProductAttribute{
		ProductID: productID, Name: in.Name, Value: in.Value, Group: in.Group, SortOrder: in.SortOrder,
	}
	if err := s.db.Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *ContentService) UpdateAttribute(productID, id uint, in AttributeInput) (*model.ProductAttribute, error) {
	var row model.ProductAttribute
	if err := s.db.Where("id = ? AND product_id = ?", id, productID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAttributeNotFound
		}
		return nil, err
	}
	updates := map[string]any{"value": in.Value, "group": in.Group, "sort_order": in.SortOrder}
	if strings.TrimSpace(in.Name) != "" {
		updates["name"] = in.Name
	}
	if err := s.db.Model(&row).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := s.db.First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *ContentService) DeleteAttribute(productID, id uint) error {
	res := s.db.Where("product_id = ?", productID).Delete(&model.ProductAttribute{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrAttributeNotFound
	}
	return nil
}

// === 交付流程 ===

type DeliveryStepInput struct {
	StepNo        int    `json:"step_no"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	ExpectedHours *int   `json:"expected_hours"`
	OwnerRole     string `json:"owner_role"`
}

func (s *ContentService) ListDeliverySteps(productID uint) ([]model.ProductDeliveryStep, error) {
	var rows []model.ProductDeliveryStep
	err := s.db.Where("product_id = ?", productID).Order("step_no asc, id asc").Find(&rows).Error
	return rows, err
}

func (s *ContentService) AddDeliveryStep(productID uint, in DeliveryStepInput) (*model.ProductDeliveryStep, error) {
	if strings.TrimSpace(in.Title) == "" || in.StepNo <= 0 {
		return nil, errors.New("标题和步骤序号不能为空")
	}
	row := model.ProductDeliveryStep{
		ProductID: productID, StepNo: in.StepNo, Title: in.Title,
		Description: in.Description, ExpectedHours: in.ExpectedHours, OwnerRole: in.OwnerRole,
	}
	if err := s.db.Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *ContentService) UpdateDeliveryStep(productID, id uint, in DeliveryStepInput) (*model.ProductDeliveryStep, error) {
	var row model.ProductDeliveryStep
	if err := s.db.Where("id = ? AND product_id = ?", id, productID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDeliveryStepNotFound
		}
		return nil, err
	}
	updates := map[string]any{
		"description": in.Description,
		"owner_role":  in.OwnerRole,
	}
	if in.StepNo > 0 {
		updates["step_no"] = in.StepNo
	}
	if strings.TrimSpace(in.Title) != "" {
		updates["title"] = in.Title
	}
	if in.ExpectedHours != nil {
		updates["expected_hours"] = *in.ExpectedHours
	}
	if err := s.db.Model(&row).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := s.db.First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *ContentService) DeleteDeliveryStep(productID, id uint) error {
	res := s.db.Where("product_id = ?", productID).Delete(&model.ProductDeliveryStep{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrDeliveryStepNotFound
	}
	return nil
}

// === 附件（仅 CRUD；下载流程在 mall_attachment.go） ===

type AttachmentInput struct {
	SkuID            *uint  `json:"sku_id"`
	Name             string `json:"name"`
	URL              string `json:"url"`
	SizeBytes        int64  `json:"size_bytes"`
	ContentType      string `json:"content_type"`
	RequiresPurchase *bool  `json:"requires_purchase"`
	SortOrder        int    `json:"sort_order"`
	// Scope: "attachment"（默认） / "virtual_gift"。virtual_gift 走异步加密包通道。
	Scope string `json:"scope,omitempty"`
	// RelativePath 创作者按文件夹拖入时的相对目录（不含文件名）。会走 sanitizeRelativePath 清洗。
	RelativePath string `json:"relative_path,omitempty"`
}

// sanitizeRelativePath 清洗用户提交的相对目录：
//   - 同时接受 / 和 \ 作为分隔符
//   - 拒绝绝对路径（/foo、\foo、C:\foo）
//   - 丢弃 ""、"."、".." 段，避免 zip slip
//   - 丢弃含控制字符 / NUL 的段
//   - 段长度上限 120 字符
//   - 总长度上限 480（给 ProductAttachment.RelativePath size:512 留余量）
//
// 任何完全不可恢复的输入都退化为 ""（落根目录），保持上传链路不被卡死。
func sanitizeRelativePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	// 统一分隔符
	p = strings.ReplaceAll(p, "\\", "/")
	// 去掉前导 / 等绝对路径前缀
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return ""
	}
	segs := strings.Split(p, "/")
	clean := make([]string, 0, len(segs))
	for _, raw := range segs {
		seg := strings.TrimSpace(raw)
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		// Windows 盘符段（C:）
		if len(seg) == 2 && seg[1] == ':' {
			continue
		}
		// 控制字符 / NUL
		bad := false
		for _, r := range seg {
			if r == 0 || r < 0x20 {
				bad = true
				break
			}
		}
		if bad {
			continue
		}
		if len(seg) > 120 {
			seg = seg[:120]
		}
		clean = append(clean, seg)
	}
	if len(clean) == 0 {
		return ""
	}
	out := strings.Join(clean, "/")
	if len(out) > 480 {
		out = out[:480]
	}
	return out
}

func normalizeAttachmentScope(s string) string {
	switch s {
	case model.AttachmentScopeVirtualGift:
		return model.AttachmentScopeVirtualGift
	default:
		return model.AttachmentScopeAttachment
	}
}

// 附件只能关联当前商品的规格，空值表示商品共享文件。
func (s *ContentService) validateAttachmentSKU(productID uint, skuID *uint) error {
	if skuID == nil {
		return nil
	}
	var count int64
	if err := s.db.Model(&model.Sku{}).Where("id = ? AND product_id = ?", *skuID, productID).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return errors.New("附件 SKU 不属于当前商品或已不存在")
	}
	return nil
}

// assertAttachmentURLFiles NV-23 / S7：附件 URL 里引用的每个内部文件（/api/v1/files/{public_id}）都必须属于商品所在店铺；
// 不存在或属于别家店都按「文件不存在」拒绝。不含内部文件引用的外部链接不受影响（礼包打包与下载都不会去读它们）。
func (s *ContentService) assertAttachmentURLFiles(productID uint, url string, actorID uint) error {
	matches := fileURLRE.FindAllStringSubmatch(url, -1)
	if len(matches) == 0 {
		return nil
	}
	mid, err := productMerchantID(s.db, productID)
	if err != nil {
		return err
	}
	for _, m := range matches {
		var f model.File
		if err := s.db.Where("public_id = ?", m[1]).First(&f).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrFileNotFound
			}
			return err
		}
		if err := AssertFileInMerchant(s.db, &f, mid, actorID); err != nil {
			return err
		}
	}
	return nil
}

func (s *ContentService) ListAttachments(productID uint) ([]model.ProductAttachment, error) {
	var rows []model.ProductAttachment
	err := s.db.Where("product_id = ?", productID).Order("sort_order asc, id asc").Find(&rows).Error
	return rows, err
}

// AddAttachment actorID 是操作者（超管可引用任意店铺的文件，见 AssertFileInMerchant）。
func (s *ContentService) AddAttachment(productID uint, in AttachmentInput, actorID uint) (*model.ProductAttachment, error) {
	if err := s.validateAttachmentSKU(productID, in.SkuID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.URL) == "" {
		return nil, errors.New("名称和 URL 不能为空")
	}
	if err := s.assertAttachmentURLFiles(productID, in.URL, actorID); err != nil {
		return nil, err
	}
	requires := true
	if in.RequiresPurchase != nil {
		requires = *in.RequiresPurchase
	}
	row := model.ProductAttachment{
		ProductID: productID, SkuID: in.SkuID, Name: in.Name, URL: in.URL,
		SizeBytes: in.SizeBytes, ContentType: in.ContentType,
		RequiresPurchase: requires, SortOrder: in.SortOrder,
		Scope:        normalizeAttachmentScope(in.Scope),
		RelativePath: sanitizeRelativePath(in.RelativePath),
	}
	if err := s.db.Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *ContentService) UpdateAttachment(productID, id uint, in AttachmentInput, actorID uint) (*model.ProductAttachment, error) {
	if err := s.validateAttachmentSKU(productID, in.SkuID); err != nil {
		return nil, err
	}
	var row model.ProductAttachment
	if err := s.db.Where("id = ? AND product_id = ?", id, productID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAttachmentNotFound
		}
		return nil, err
	}
	updates := map[string]any{
		"sku_id":       in.SkuID,
		"size_bytes":   in.SizeBytes,
		"content_type": in.ContentType,
		"sort_order":   in.SortOrder,
	}
	if strings.TrimSpace(in.Scope) != "" {
		updates["scope"] = normalizeAttachmentScope(in.Scope)
	}
	if strings.TrimSpace(in.Name) != "" {
		updates["name"] = in.Name
	}
	// 原样回传的旧 URL 不算新引用；换了 URL 才按 S7 校验（历史数据由投递前复核兜底）。
	if strings.TrimSpace(in.URL) != "" && in.URL != row.URL {
		if err := s.assertAttachmentURLFiles(productID, in.URL, actorID); err != nil {
			return nil, err
		}
		updates["url"] = in.URL
	}
	if in.RequiresPurchase != nil {
		updates["requires_purchase"] = *in.RequiresPurchase
	}
	// 与 Name/URL/Scope 一致：仅在非空时覆盖。要清空目录请删了重建，
	// 否则前端 Partial<Attachment> 漏传 relative_path 会误清现存目录信息。
	if strings.TrimSpace(in.RelativePath) != "" {
		updates["relative_path"] = sanitizeRelativePath(in.RelativePath)
	}
	if err := s.db.Model(&row).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := s.db.First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *ContentService) DeleteAttachment(productID, id uint) error {
	res := s.db.Where("product_id = ?", productID).Delete(&model.ProductAttachment{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrAttachmentNotFound
	}
	return nil
}

// GetAttachment 用于下载代理校验。
func (s *ContentService) GetAttachment(id uint) (*model.ProductAttachment, error) {
	var row model.ProductAttachment
	err := s.db.First(&row, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAttachmentNotFound
		}
		return nil, err
	}
	return &row, nil
}
