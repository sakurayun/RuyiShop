package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 超管绑定页的「选商品 → 选规格 → 对到商城SKU」流程。
//
// 按商家取账号（Account/connected）只能拿到该商家的第一个店铺；跨店绑定要精确到
// 某个账号，所以这里的浏览、反查、批量写入全部按 account_id 走。

// connectedAccount 按主键取已登录、未停用的账号。
func (s *BiliWorkshopService) connectedAccount(id uint) (*model.BiliWorkshopAccount, error) {
	a, err := s.AccountByID(id)
	if err != nil {
		return nil, errors.New("B站店铺不存在")
	}
	if a.Cookie == "" || a.ShopID == "" {
		return nil, errors.New("该B站店铺尚未完成登录")
	}
	if !a.IsEnabled {
		return nil, errors.New("该B站店铺已停用")
	}
	return a, nil
}

// WorkshopAccountItemQuery 绑定页浏览商品目录的筛选。工坊用 Tab/SubTab；小店用 Status（0 = 不限）与 Name。
type WorkshopAccountItemQuery struct {
	Source      string
	Tab, SubTab int
	Status      int
	Name        string
	Page, Size  int
}

// AccountItems 列出指定店铺的商品：小店走小店商家后台的商品列表（带全部规格），工坊走工坊目录。
func (s *BiliWorkshopService) AccountItems(ctx context.Context, accountID uint, q WorkshopAccountItemQuery) (*WorkshopItemPage, error) {
	a, err := s.connectedAccount(accountID)
	if err != nil {
		return nil, err
	}
	return s.itemsFor(ctx, a, q)
}

// itemsFor 按来源浏览一个店铺账号的商品目录；按商家与按账号两个入口共用。
func (s *BiliWorkshopService) itemsFor(ctx context.Context, a *model.BiliWorkshopAccount, q WorkshopAccountItemQuery) (*WorkshopItemPage, error) {
	if normalizeWorkshopSource(q.Source) == WorkshopSourceShop {
		if len([]rune(q.Name)) > 60 {
			return nil, errors.New("搜索关键字最多60字")
		}
		return s.client.shopItems(ctx, s.shopSessionFor(a), shopItemQuery{Page: q.Page, Size: q.Size, Name: q.Name, Status: q.Status})
	}
	if name := strings.TrimSpace(q.Name); name != "" {
		return s.searchWorkshopItems(ctx, a.Cookie, name, q.Page, q.Size)
	}
	return s.listItems(ctx, a.Cookie, q.Tab, q.SubTab, q.Page, q.Size)
}

// workshopSearchPages 工坊按名称搜索时每个标签页最多翻的页数（每页 50 个）。
const workshopSearchPages = 5

// searchWorkshopItems 工坊商品列表接口没有关键字参数：把在售 / 草稿 / 已下架三个标签页逐页取回，
// 按商品名（不区分大小写）或商品ID匹配，结果再分页返回。
func (s *BiliWorkshopService) searchWorkshopItems(ctx context.Context, cookie, name string, page, size int) (*WorkshopItemPage, error) {
	if len([]rune(name)) > 60 {
		return nil, errors.New("搜索关键字最多60字")
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 50 {
		size = 20
	}
	kw := strings.ToLower(name)
	out := &WorkshopItemPage{Items: []WorkshopItemSummary{}, Page: page, Size: size}
	matches := []WorkshopItemSummary{}
	seen := map[string]bool{}
	fetched := false
	for tab := 1; tab <= 3; tab++ {
		for p := 1; p <= workshopSearchPages; p++ {
			res, err := s.client.items(ctx, cookie, tab, 1, p, 50)
			if err != nil {
				if !fetched {
					return nil, err
				}
				break
			}
			if !fetched {
				fetched = true
				out.ShopID, out.OnSaleTotal, out.DraftTotal, out.OffSaleTotal, out.AllTotal =
					res.ShopID, res.OnSaleTotal, res.DraftTotal, res.OffSaleTotal, res.AllTotal
			}
			for _, it := range res.Items {
				if seen[it.ItemID] {
					continue
				}
				if it.ItemID == name || strings.Contains(strings.ToLower(it.Name), kw) {
					seen[it.ItemID] = true
					matches = append(matches, it)
				}
			}
			if len(res.Items) == 0 || p*50 >= res.Total {
				break
			}
		}
	}
	out.Total = len(matches)
	if from := (page - 1) * size; from < len(matches) {
		to := from + size
		if to > len(matches) {
			to = len(matches)
		}
		out.Items = matches[from:to]
	}
	return out, nil
}

// AccountItemDetail 读取指定店铺某商品的全部规格。小店商品按 hintSkuIDs（已知的规格编号，编辑已有绑定时）
// 精确查找，否则翻商品列表；工坊商品走商品详情接口。
func (s *BiliWorkshopService) AccountItemDetail(ctx context.Context, accountID uint, source, itemID string, hintSkuIDs []string) (*WorkshopItemDetail, error) {
	itemID = strings.TrimSpace(itemID)
	if !workshopIDPattern.MatchString(itemID) {
		return nil, errors.New("请输入有效的B站商品ID")
	}
	a, err := s.connectedAccount(accountID)
	if err != nil {
		return nil, err
	}
	return s.itemDetailFor(ctx, a, source, itemID, hintSkuIDs)
}

// itemDetailFor 按来源取商品详情。两套后台是同一套商品/规格ID，小店列表里找不到（或小店接口不可用）时
// 退回工坊商品详情；两边都失败时报小店的错误（会话失效要提示商家用小店账号重新登录）。
func (s *BiliWorkshopService) itemDetailFor(ctx context.Context, a *model.BiliWorkshopAccount, source, itemID string, hintSkuIDs []string) (*WorkshopItemDetail, error) {
	if normalizeWorkshopSource(source) == WorkshopSourceShop {
		hints := []string{}
		for _, id := range hintSkuIDs {
			if id = strings.TrimSpace(id); workshopIDPattern.MatchString(id) && len(hints) < 50 {
				hints = append(hints, id)
			}
		}
		detail, err := s.client.shopItemDetail(ctx, s.shopSessionFor(a), itemID, hints)
		if err == nil {
			return detail, nil
		}
		if fallback, ferr := s.client.itemDetail(ctx, a.Cookie, itemID); ferr == nil {
			return fallback, nil
		}
		return nil, err
	}
	return s.client.itemDetail(ctx, a.Cookie, itemID)
}

// WorkshopOrderLine 订单号反查出的一行商品规格，供绑定页直接选用。
type WorkshopOrderLine struct {
	ItemID   string `json:"item_id"`
	SkuID    string `json:"sku_id"`
	Name     string `json:"name"`
	Label    string `json:"label"`
	Qty      int    `json:"qty"`
	Source   string `json:"source"` // 哪套订单接口查到的
	Resolved bool   `json:"resolved"`
}

// AccountOrderLines 用一张真实订单反查商品ID与规格ID。
//
// 这是小店商品的主要定位手段：只在小店后台上架的商品未必出现在工坊目录里，
// 但它的订单一定查得到，且小店订单接口直接返回 skuId。
// 与兑换不同，这里不关心订单是否完成/退款——只借它读规格。
func (s *BiliWorkshopService) AccountOrderLines(ctx context.Context, accountID uint, orderID string) ([]WorkshopOrderLine, error) {
	orderID = strings.TrimSpace(orderID)
	if !workshopIDPattern.MatchString(orderID) {
		return nil, errors.New("请输入有效的B站订单号")
	}
	a, err := s.connectedAccount(accountID)
	if err != nil {
		return nil, err
	}
	lines := []WorkshopOrderLine{}
	if row, shopErr := s.client.orderS(ctx, s.shopSessionFor(a), orderID); shopErr == nil {
		for _, sku := range row.SKUs {
			lines = append(lines, WorkshopOrderLine{
				ItemID: string(sku.ItemID), SkuID: string(sku.SkuID), Name: sku.Name, Label: strings.TrimSpace(sku.SkuSpec),
				Qty: sku.Qty, Source: WorkshopSourceShop, Resolved: sku.SkuID != "",
			})
		}
	} else {
		up, upErr := s.client.upOrder(ctx, a.Cookie, orderID)
		if upErr != nil {
			return nil, fmt.Errorf("两套订单接口都没有查到该订单：%v；%v", shopErr, upErr)
		}
		row := up.normalize().SKUs[0]
		lines = append(lines, WorkshopOrderLine{
			ItemID: row.ItemID, SkuID: row.SkuID, Name: up.OrderSku.Name, Label: row.SpecDesc,
			Qty: row.Qty, Source: WorkshopSourceWorkshop, Resolved: row.SkuID != "",
		})
	}
	// 补规格文案 / 用 specDesc 反查 skuId。商品详情拿不到（小店独有商品）时保留已知信息。
	details := map[string]*WorkshopItemDetail{}
	for i := range lines {
		l := &lines[i]
		detail, ok := details[l.ItemID]
		if !ok {
			detail, _ = s.client.itemDetail(ctx, a.Cookie, l.ItemID)
			details[l.ItemID] = detail
		}
		if detail == nil {
			continue
		}
		if l.Name == "" {
			l.Name = detail.Name
		}
		if l.SkuID == "" {
			if id, err := matchWorkshopSpecDesc(detail.SKUs, l.Label); err == nil {
				l.SkuID, l.Resolved = id, true
			}
		}
		for _, sku := range detail.SKUs {
			if sku.SkuID == l.SkuID {
				l.Label = sku.Label
			}
		}
	}
	return lines, nil
}

// MallSkuOption 商城SKU的可读名称，绑定下拉框里代替光秃秃的 SKU 编码。
type MallSkuOption struct {
	ID     uint   `json:"id"`
	Code   string `json:"code"`
	Label  string `json:"label"` // 「颜色：黑色 / 尺码：L」
	Status string `json:"status"`
}

// MallSkuOptions 拼出商品每个SKU的规格文案。
func (s *BiliWorkshopService) MallSkuOptions(productID uint) ([]MallSkuOption, error) {
	var skus []model.Sku
	if err := s.db.Where("product_id = ?", productID).Order("id asc").Find(&skus).Error; err != nil {
		return nil, err
	}
	var axes []model.SpecAxis
	if err := s.db.Where("product_id = ?", productID).Order("sort_order asc, id asc").Find(&axes).Error; err != nil {
		return nil, err
	}
	axisIDs := make([]uint, 0, len(axes))
	for _, a := range axes {
		axisIDs = append(axisIDs, a.ID)
	}
	optLabel := map[uint]string{}
	if len(axisIDs) > 0 {
		var opts []model.SpecOption
		if err := s.db.Where("axis_id IN ?", axisIDs).Find(&opts).Error; err != nil {
			return nil, err
		}
		for _, o := range opts {
			optLabel[o.ID] = o.Label
		}
	}
	skuIDs := make([]uint, 0, len(skus))
	for _, k := range skus {
		skuIDs = append(skuIDs, k.ID)
	}
	chosen := map[uint]map[uint]uint{} // sku -> axis -> option
	if len(skuIDs) > 0 {
		var rows []model.SkuOption
		if err := s.db.Where("sku_id IN ?", skuIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.OptionID == nil {
				continue
			}
			if chosen[r.SkuID] == nil {
				chosen[r.SkuID] = map[uint]uint{}
			}
			chosen[r.SkuID][r.AxisID] = *r.OptionID
		}
	}
	out := make([]MallSkuOption, 0, len(skus))
	for _, k := range skus {
		parts := []string{}
		for _, ax := range axes {
			if opt, ok := chosen[k.ID][ax.ID]; ok && optLabel[opt] != "" {
				parts = append(parts, ax.Name+"："+optLabel[opt])
			}
		}
		label := strings.Join(parts, " / ")
		if label == "" {
			label = "默认规格"
		}
		out = append(out, MallSkuOption{ID: k.ID, Code: k.Code, Label: label, Status: string(k.Status)})
	}
	return out, nil
}

// WorkshopItemBindRow 一个B站规格要对到哪个商城SKU；SkuID=0 表示不绑定（已有绑定会被解除）。
// SpecLabel / Image / Price 只在后端读不到商品详情时（订单反查、手动填写）作为展示信息兜底。
type WorkshopItemBindRow struct {
	ExternalSkuID string `json:"external_sku_id"`
	SkuID         uint   `json:"sku_id"`
	Label         string `json:"label"`
	SpecLabel     string `json:"spec_label"`
	Image         string `json:"image"`
	Price         int64  `json:"price"`
}

// WorkshopItemBindInput 一个B站商品在某店铺下的整体对照表。
type WorkshopItemBindInput struct {
	AccountID uint                  `json:"account_id"`
	Source    string                `json:"source"`
	ItemID    string                `json:"item_id"`
	ItemName  string                `json:"item_name"` // 读不到详情时的商品名兜底
	Rows      []WorkshopItemBindRow `json:"rows"`
}

// WorkshopItemBindResult 批量保存的结果计数。
type WorkshopItemBindResult struct {
	Bound int `json:"bound"`
}

// BindItem 按「一个B站商品的全部规格 → 商城SKU」的对照表一次保存。
//
// 语义是「以本次提交为准」：提交里出现的外部规格，旧绑定先删后建。只动本商品、本店铺范围内的行；
// 如果外部规格已被**别的商品**占用，报错而不是静默抢过来。多个外部规格可以对应同一个商城SKU
// （如小店首发款与常规款都对应「月卡」），一个外部规格只对应一个商城SKU。
func (s *BiliWorkshopService) BindItem(ctx context.Context, productID uint, in WorkshopItemBindInput) (*WorkshopItemBindResult, error) {
	in.ItemID = strings.TrimSpace(in.ItemID)
	if in.AccountID == 0 {
		return nil, errors.New("请选择供货的B站店铺")
	}
	if !workshopIDPattern.MatchString(in.ItemID) {
		return nil, errors.New("请填写有效的B站商品ID")
	}
	if len(in.Rows) == 0 {
		return nil, errors.New("没有要保存的规格")
	}
	seenExt := map[string]bool{}
	exts := make([]string, 0, len(in.Rows))
	for i := range in.Rows {
		r := &in.Rows[i]
		r.ExternalSkuID = strings.TrimSpace(r.ExternalSkuID)
		r.Label = strings.TrimSpace(r.Label)
		if !workshopIDPattern.MatchString(r.ExternalSkuID) {
			return nil, errors.New("B站规格ID无效：" + r.ExternalSkuID)
		}
		if seenExt[r.ExternalSkuID] {
			return nil, errors.New("B站规格重复：" + r.ExternalSkuID)
		}
		seenExt[r.ExternalSkuID] = true
		exts = append(exts, r.ExternalSkuID)
		r.Label = truncateRunes(r.Label, 200)
		r.SpecLabel = truncateRunes(strings.TrimSpace(r.SpecLabel), 200)
		r.Image = workshopImage(r.Image) // 只收B站图片地址
		if r.Price < 0 {
			r.Price = 0
		}
	}
	itemName := truncateRunes(strings.TrimSpace(in.ItemName), 200)
	account, err := s.connectedAccount(in.AccountID)
	if err != nil {
		return nil, err
	}
	// 事务外核对规格确实属于该商品，并记下展示信息（商品名、规格名、图、价格）。详情取不到时
	// 无法核对，放行——订单反查与手动填写本来就是为这类商品准备的，展示信息用提交里的兜底值。
	if detail, derr := s.itemDetailFor(ctx, account, in.Source, in.ItemID, exts); derr == nil {
		byID := map[string]WorkshopItemSKU{}
		for _, sku := range detail.SKUs {
			byID[sku.SkuID] = sku
		}
		itemName = truncateRunes(strings.TrimSpace(detail.Name), 200)
		for i := range in.Rows {
			r := &in.Rows[i]
			sku, ok := byID[r.ExternalSkuID]
			if !ok {
				return nil, fmt.Errorf("B站规格 %s 不属于商品 %s，请重新选择", r.ExternalSkuID, in.ItemID)
			}
			r.SpecLabel = truncateRunes(sku.Label, 200)
			r.Price = sku.Price
			if img := sku.Image; img != "" {
				r.Image = img
			} else if detail.Cover != "" {
				r.Image = detail.Cover
			}
			if r.Label == "" {
				r.Label = truncateRunes(strings.TrimSpace(detail.Name+" "+sku.Label), 200)
			}
		}
	} else if errors.Is(derr, errShopSession) {
		return nil, derr
	}

	result := &WorkshopItemBindResult{}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var p model.Product
		if err := tx.First(&p, productID).Error; err != nil {
			return errors.New("商品不存在")
		}
		var a model.BiliWorkshopAccount
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&a, in.AccountID).Error; err != nil {
			return errors.New("B站店铺不存在")
		}
		if a.Cookie == "" || a.ShopID == "" || !a.IsEnabled {
			return errors.New("该B站店铺未登录或已停用")
		}
		// 外部规格被别的商品占着：唯一索引是 (merchant, shop, item, external_sku)，跨商品也冲突。
		var foreign []model.BiliWorkshopBinding
		if err := tx.Where("merchant_id = ? AND shop_id = ? AND item_id = ? AND external_sku_id IN ? AND product_id <> ?",
			a.MerchantID, a.ShopID, in.ItemID, exts, p.ID).Find(&foreign).Error; err != nil {
			return err
		}
		for _, f := range foreign {
			if row := findRow(in.Rows, f.ExternalSkuID); row != nil && row.SkuID > 0 {
				return fmt.Errorf("B站规格 %s 已绑定到其它商品（商品ID %d），请先在该商品下解除", f.ExternalSkuID, f.ProductID)
			}
		}
		// 先删：本商品本店铺内，提交里涉及的外部规格（商城SKU可以被多个外部规格共用，不再按它删）。
		if err := tx.Where("product_id = ? AND account_id = ? AND item_id = ? AND external_sku_id IN ?", p.ID, a.ID, in.ItemID, exts).
			Delete(&model.BiliWorkshopBinding{}).Error; err != nil {
			return err
		}
		// 再建。
		rows := append([]WorkshopItemBindRow(nil), in.Rows...)
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].ExternalSkuID < rows[j].ExternalSkuID })
		for _, r := range rows {
			if r.SkuID == 0 {
				continue
			}
			if err := bindTx(tx, &p, &a, WorkshopBindingInput{
				SkuID: r.SkuID, ItemID: in.ItemID, ExternalSkuID: r.ExternalSkuID,
				Label: r.Label, Source: in.Source, AccountID: a.ID,
				ItemName: itemName, SpecLabel: r.SpecLabel, Image: r.Image, Price: r.Price,
			}); err != nil {
				return err
			}
			result.Bound++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func findRow(rows []WorkshopItemBindRow, ext string) *WorkshopItemBindRow {
	for i := range rows {
		if rows[i].ExternalSkuID == ext {
			return &rows[i]
		}
	}
	return nil
}
