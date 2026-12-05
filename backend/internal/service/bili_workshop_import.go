package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// 工坊商品导入：把一个B站工坊/小店商品一次性落成本系统的草稿商品
// （规格轴 + 规格值 + SKU + 挂价 + 库存 + 封面/主图/详情图 + 可选的兑换绑定）。
//
// 上游价格单位见 bili_workshop_items.go 顶部说明，本文件收到的都是「分」。

const (
	WorkshopPriceOrigin   = "origin"   // 用B站原价
	WorkshopPriceDiscount = "discount" // 用B站优惠价，没有优惠价时回退原价
)

var workshopCodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)

// WorkshopImportInput 导入选项，逐项对应前端表单上的开关。
type WorkshopImportInput struct {
	ItemID       string `json:"item_id"`
	Source       string `json:"source"`
	Code         string `json:"code"`         // 商城商品编码，留空自动取 bw-<itemsId>
	Name         string `json:"name"`         // 留空用B站商品名
	CategoryID   *uint  `json:"category_id"`  // 可空：未分类
	ProductType  string `json:"product_type"` // physical / virtual，默认 physical
	CurrencyCode string `json:"currency_code"`
	PriceSource  string `json:"price_source"` // origin / discount
	PriceRate    string `json:"price_rate"`   // B站「元」→ 商城价的倍率，默认 1
	SkuStatus    string `json:"sku_status"`   // active / hidden，默认 hidden
	SyncStock    bool   `json:"sync_stock"`
	SyncImages   bool   `json:"sync_images"`
	SyncDetail   bool   `json:"sync_detail"`
	AutoBind     bool   `json:"auto_bind"`
}

// WorkshopImportResult 导入结果，Warnings 收集「不致命但没同步上」的部分（如单张图片下载失败）。
type WorkshopImportResult struct {
	ProductID   uint     `json:"product_id"`
	ProductCode string   `json:"product_code"`
	AxisCount   int      `json:"axis_count"`
	SkuCount    int      `json:"sku_count"`
	MediaCount  int      `json:"media_count"`
	BoundCount  int      `json:"bound_count"`
	Warnings    []string `json:"warnings"`
}

// WorkshopImportPreview 导入前的预览：B站详情 + 本系统侧的冲突提示。
type WorkshopImportPreview struct {
	Detail        *WorkshopItemDetail `json:"detail"`
	SuggestedCode string              `json:"suggested_code"`
	CodeTaken     bool                `json:"code_taken"`
	BoundSkuIDs   []string            `json:"bound_sku_ids"` // 已被本店其它商品绑定的B站规格
}

type workshopValuePlan struct{ code, label, valueID string }

type workshopAxisPlan struct {
	specID, code, name string
	values             []workshopValuePlan
	valueIndex         map[string]int
	usedBy             int
}

// planWorkshopAxes 按SKU出现顺序推导规格轴与规格值，保持B站后台的排列顺序。
func planWorkshopAxes(skus []WorkshopItemSKU) []*workshopAxisPlan {
	axes := []*workshopAxisPlan{}
	index := map[string]int{}
	for _, sku := range skus {
		for _, spec := range sku.Specs {
			if spec.SpecID == "" || spec.ValueID == "" {
				continue
			}
			pos, ok := index[spec.SpecID]
			if !ok {
				pos = len(axes)
				index[spec.SpecID] = pos
				name := spec.SpecName
				if name == "" {
					name = "规格"
				}
				axes = append(axes, &workshopAxisPlan{
					specID:     spec.SpecID,
					code:       "bw-" + spec.SpecID,
					name:       name,
					valueIndex: map[string]int{},
				})
			}
			axis := axes[pos]
			if _, ok := axis.valueIndex[spec.ValueID]; !ok {
				axis.valueIndex[spec.ValueID] = len(axis.values)
				label := spec.ValueName
				if label == "" {
					label = spec.ValueID
				}
				axis.values = append(axis.values, workshopValuePlan{code: "bw-" + spec.ValueID, label: label, valueID: spec.ValueID})
			}
		}
	}
	for _, axis := range axes {
		for _, sku := range skus {
			for _, spec := range sku.Specs {
				if spec.SpecID == axis.specID {
					axis.usedBy++
					break
				}
			}
		}
	}
	return axes
}

// workshopPriceText 分 → 元 → ×倍率 → 按币种小数位取整。列是 numeric(18,2)，小数位夹到 [0,2]。
func workshopPriceText(fen int64, rate decimal.Decimal, places int) string {
	if places < 0 {
		places = 0
	}
	if places > 2 {
		places = 2
	}
	v := decimal.NewFromInt(fen).Div(decimal.NewFromInt(100)).Mul(rate).Round(int32(places))
	if v.IsNegative() {
		v = decimal.Zero
	}
	return v.StringFixed(int32(places))
}

// uniqueSkuCode SKU 编码全库唯一，重复导入同一个B站商品时补随机后缀而不是直接失败。
func uniqueSkuCode(tx *gorm.DB, base string) (string, error) {
	if len(base) > 72 {
		base = base[:72]
	}
	candidate := base
	for i := 0; i < 10; i++ {
		var n int64
		if err := tx.Model(&model.Sku{}).Where("code = ?", candidate).Count(&n).Error; err != nil {
			return "", err
		}
		if n == 0 {
			return candidate, nil
		}
		b := make([]byte, 3)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		candidate = base + "-" + hex.EncodeToString(b)
	}
	return "", errors.New("SKU 编码重复，请改用其它商品编码后重试")
}

// workshopDetailHTML 把B站的纯文本简介与详情图拼成富文本详情；经 SanitizeHTML 后入库。
func workshopDetailHTML(description string, images []string) string {
	parts := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(description, "\r\n", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, "<p>"+html.EscapeString(line)+"</p>")
		}
	}
	for _, img := range images {
		parts = append(parts, `<p><img src="`+html.EscapeString(img)+`" alt=""></p>`)
	}
	return SanitizeHTML(strings.Join(parts, "\n"))
}

// rehost 把B站图片转存到本地文件库，失败时回退成B站外链并记一条告警。
// 注意：转存发生在事务之前，事务回滚不会回收已落库的文件，依赖文件库自身的去重与清扫。
func (s *BiliWorkshopService) rehost(ctx context.Context, userID uint, raw string, warnings *[]string) string {
	remote := workshopImage(raw)
	if remote == "" || s.files == nil {
		return remote
	}
	name, data, err := s.client.image(ctx, remote)
	if err == nil {
		var file *model.File
		file, err = s.files.StoreOwnedBytes(ctx, "mall", name, data, userID, "mall.workshop-import")
		if err == nil && file != nil {
			if url := strings.TrimSpace(file.URL); url != "" {
				return url
			}
			if url, e := s.files.PublicURL(file.ID); e == nil && url != "" {
				return url
			}
		}
	}
	if err != nil {
		*warnings = append(*warnings, fmt.Sprintf("图片转存失败，已保留B站外链：%s（%v）", remote, err))
	}
	return remote
}

// ImportPreview 供前端在确认导入前展示B站详情并提示编码冲突 / 规格已被占用。
// 工坊与小店两个来源都可以导入（小店以小店商品列表为准，见 importDetail）。
func (s *BiliWorkshopService) ImportPreview(ctx context.Context, merchantID uint, source, itemID string) (*WorkshopImportPreview, error) {
	detail, err := s.importDetail(ctx, merchantID, source, itemID)
	if err != nil {
		return nil, err
	}
	// SuggestedCode 导入时会用的商品编码（后端生成，用户不能改）；CodeTaken 只为旧前端保留，恒为 false。
	out := &WorkshopImportPreview{Detail: detail, BoundSkuIDs: []string{}}
	if out.SuggestedCode, err = importProductCode(s.db, detail.ItemID); err != nil {
		return nil, err
	}
	if err := s.db.Model(&model.BiliWorkshopBinding{}).Where("merchant_id = ? AND item_id = ?", merchantID, detail.ItemID).Pluck("external_sku_id", &out.BoundSkuIDs).Error; err != nil {
		return nil, err
	}
	if out.BoundSkuIDs == nil {
		out.BoundSkuIDs = []string{}
	}
	return out, nil
}

// Import 从B站工坊/小店商品创建一个草稿商品。整个落库在单事务内完成，图片转存在事务之前。
func (s *BiliWorkshopService) Import(ctx context.Context, userID, merchantID uint, in WorkshopImportInput) (*WorkshopImportResult, error) {
	if in.CategoryID != nil && *in.CategoryID == 0 {
		in.CategoryID = nil
	}
	if in.CategoryID != nil {
		if err := AssertCategoryAssignable(ctx, s.db, userID, *in.CategoryID); err != nil {
			return nil, err
		}
	}
	source := normalizeWorkshopSource(in.Source)
	detail, err := s.importDetail(ctx, merchantID, source, in.ItemID)
	if err != nil {
		return nil, err
	}
	account, err := s.connected(merchantID)
	if err != nil {
		return nil, err
	}

	code := strings.TrimSpace(in.Code)
	if code == "" {
		if code, err = importProductCode(s.db, detail.ItemID); err != nil {
			return nil, err
		}
	}
	if !workshopCodePattern.MatchString(code) {
		return nil, errors.New("商品编码只能用字母、数字、点、下划线和连字符，且不超过80位")
	}
	name := truncateRunes(strings.TrimSpace(in.Name), 200)
	if name == "" {
		name = truncateRunes(strings.TrimSpace(detail.Name), 200)
	}
	if name == "" {
		return nil, errors.New("B站商品没有名称，请手动填写商品名")
	}
	productType := strings.TrimSpace(in.ProductType)
	if productType != model.ProductTypeVirtual {
		productType = model.ProductTypePhysical
	}
	skuStatus := strings.TrimSpace(in.SkuStatus)
	if skuStatus != model.SkuStatusActive {
		skuStatus = model.SkuStatusHidden
	}
	priceSource := strings.TrimSpace(in.PriceSource)
	if priceSource != WorkshopPriceDiscount {
		priceSource = WorkshopPriceOrigin
	}
	rate := decimal.NewFromInt(1)
	if raw := strings.TrimSpace(in.PriceRate); raw != "" {
		rate, err = decimal.NewFromString(raw)
		if err != nil || !rate.IsPositive() || rate.GreaterThan(decimal.NewFromInt(100000)) {
			return nil, errors.New("价格倍率必须是 0 到 100000 之间的正数")
		}
	}
	var currency model.Currency
	if err := s.db.Where("code = ? AND is_enabled = ?", strings.TrimSpace(in.CurrencyCode), true).First(&currency).Error; err != nil {
		return nil, errors.New("请选择一个已启用的币种")
	}

	warnings := []string{}
	cover, gallery, detailImgs := "", []string{}, []string{}
	if in.SyncImages {
		if detail.Cover != "" {
			cover = s.rehost(ctx, userID, detail.Cover, &warnings)
		}
		for _, img := range detail.MainImages {
			if img == detail.Cover && cover != "" {
				gallery = append(gallery, cover)
				continue
			}
			gallery = append(gallery, s.rehost(ctx, userID, img, &warnings))
		}
	}
	if in.SyncDetail {
		for _, img := range detail.DetailImages {
			if in.SyncImages {
				detailImgs = append(detailImgs, s.rehost(ctx, userID, img, &warnings))
			} else {
				detailImgs = append(detailImgs, img)
			}
		}
	}

	axes := planWorkshopAxes(detail.SKUs)
	result := &WorkshopImportResult{ProductCode: code, Warnings: warnings}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		product := model.Product{
			MerchantID:      merchantID,
			Code:            code,
			Name:            name,
			CategoryID:      in.CategoryID,
			ProductType:     productType,
			CoverURL:        truncateRunes(cover, 500),
			Brief:           truncateRunes(strings.TrimSpace(detail.Description), 500),
			Status:          model.ProductStatusDraft,
			CreatedByUserID: userID,
			SpecSnapshot:    "{}",
		}
		if in.SyncDetail {
			product.DetailMD = workshopDetailHTML(detail.Description, detailImgs)
			product.DeliveryNote = strings.Join(detail.DeliveryNotes, "\n")
		}
		if err := tx.Create(&product).Error; err != nil {
			if isUniqueViolation(err) {
				return errors.New("商品编码 " + code + " 刚被占用，请重新导入")
			}
			return err
		}
		result.ProductID = product.ID

		axisIDs := map[string]uint{}
		optionIDs := map[string]uint{}
		for i, plan := range axes {
			axis := model.SpecAxis{
				ProductID:   product.ID,
				Code:        truncateRunes(plan.code, 60),
				Name:        truncateRunes(plan.name, 120),
				SortOrder:   i,
				IsRequired:  plan.usedBy == len(detail.SKUs),
				IsEnabled:   true,
				DisplayMode: model.SpecDisplayText,
			}
			if err := tx.Create(&axis).Error; err != nil {
				return err
			}
			axisIDs[plan.specID] = axis.ID
			for j, value := range plan.values {
				option := model.SpecOption{
					AxisID:    axis.ID,
					Code:      truncateRunes(value.code, 60),
					Label:     truncateRunes(value.label, 120),
					SortOrder: j,
					IsEnabled: true,
				}
				if err := tx.Create(&option).Error; err != nil {
					return err
				}
				optionIDs[plan.specID+"/"+value.valueID] = option.ID
			}
		}
		result.AxisCount = len(axes)

		for _, remote := range detail.SKUs {
			fen := remote.Price
			compareAt := model.NullableNumeric("")
			if priceSource == WorkshopPriceDiscount && remote.DiscountPrice > 0 {
				fen = remote.DiscountPrice
				if remote.Price > remote.DiscountPrice {
					compareAt = model.NullableNumeric(workshopPriceText(remote.Price, rate, currency.DecimalPlaces))
				}
			}
			assignments := []SkuOptionAssignment{}
			for _, spec := range remote.Specs {
				axisID, ok := axisIDs[spec.SpecID]
				if !ok {
					continue
				}
				assignment := SkuOptionAssignment{AxisID: axisID}
				if optionID, ok := optionIDs[spec.SpecID+"/"+spec.ValueID]; ok {
					assignment.OptionID = &optionID
				}
				assignments = append(assignments, assignment)
			}
			skuCode, err := uniqueSkuCode(tx, code+"-"+remote.SkuID)
			if err != nil {
				return err
			}
			sku := model.Sku{
				ProductID: product.ID,
				Code:      skuCode,
				ComboHash: computeComboHash(assignments),
				Status:    skuStatus,
				CoverURL:  truncateRunes(remote.Image, 500),
				Memo:      fmt.Sprintf("B站%s 商品 %s / 规格 %s（%s）", workshopSourceLabel(source), remote.ItemID, remote.SkuID, remote.Label),
				ExtraMeta: "{}",
			}
			if in.SyncStock && remote.Stock > 0 {
				sku.StockTotal = remote.Stock
			}
			if err := tx.Create(&sku).Error; err != nil {
				if isUniqueViolation(err) {
					return errors.New("该B站商品存在重复的规格组合，无法导入")
				}
				return err
			}
			for _, assignment := range assignments {
				if err := tx.Create(&model.SkuOption{SkuID: sku.ID, AxisID: assignment.AxisID, OptionID: assignment.OptionID}).Error; err != nil {
					return err
				}
			}
			if err := tx.Create(&model.SkuPrice{
				SkuID:          sku.ID,
				CurrencyID:     currency.ID,
				Price:          workshopPriceText(fen, rate, currency.DecimalPlaces),
				CompareAtPrice: compareAt,
				IsEnabled:      true,
			}).Error; err != nil {
				return err
			}
			result.SkuCount++

			if in.AutoBind {
				// 兑换按 account_id 定位店铺：不挂账号的绑定查不到单。
				image := remote.Image
				if image == "" {
					image = detail.Cover
				}
				binding := model.BiliWorkshopBinding{
					AccountID:     account.ID,
					MerchantID:    merchantID,
					ShopID:        account.ShopID,
					ProductID:     product.ID,
					SkuID:         sku.ID,
					ItemID:        remote.ItemID,
					ExternalSkuID: remote.SkuID,
					Label:         truncateRunes(strings.TrimSpace(detail.Name+" "+remote.Label), 200),
					Source:        source,
					ItemName:      truncateRunes(strings.TrimSpace(detail.Name), 200),
					SpecLabel:     truncateRunes(remote.Label, 200),
					Image:         workshopImage(image),
					Price:         remote.Price,
				}
				if err := tx.Create(&binding).Error; err != nil {
					if isUniqueViolation(err) {
						return errors.New("B站规格 " + remote.SkuID + " 已绑定到其它商城规格，请先解除旧绑定或关闭自动绑定")
					}
					return err
				}
				result.BoundCount++
			}
		}

		for i, img := range gallery {
			if img == "" {
				continue
			}
			if err := tx.Create(&model.ProductMedia{
				ProductID: product.ID,
				Kind:      model.MediaKindGallery,
				URL:       truncateRunes(img, 500),
				SortOrder: i,
				Scope:     model.MediaScopeProduct,
			}).Error; err != nil {
				return err
			}
			result.MediaCount++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
