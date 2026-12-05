package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 超管专属的跨商家配置面。
//
// 权限分工（与 RequireSuperAdmin 中间件配合）：
//   - 跨店绑定（账号属于别的商家）的增删改：仅超管。商家不能把自己的商品挂到别人的店上。
//   - 商家店主 / 管理员只能用本店登记的账号绑定本店商品（bili_workshop_merchant_bind.go），员工只读。
//   - 商品目录浏览：商家仅限自己名下账号，超管不限。

// WorkshopAccountView 账号池条目。刻意不含 Cookie —— 凭据只在服务端使用。
type WorkshopAccountView struct {
	ID           uint   `json:"id"`
	MerchantID   uint   `json:"merchant_id"`
	MerchantName string `json:"merchant_name"`
	ShopID       string `json:"shop_id"`
	ShopName     string `json:"shop_name"`
	Label        string `json:"label"`
	BiliUID      string `json:"bili_uid"`
	IsEnabled    bool   `json:"is_enabled"`
	Connected    bool   `json:"connected"`
	BindingCount int64  `json:"binding_count"`
	// 两套后台各自的店铺编号与最近一次体检结果（见 CheckAccount）。
	ShopMerchantID string     `json:"shop_merchant_id"`
	MallShopID     string     `json:"mall_shop_id"`
	CheckedAt      *time.Time `json:"checked_at,omitempty"`
	WorkshopOK     bool       `json:"workshop_ok"`
	ShopOK         bool       `json:"shop_ok"`
	CheckNote      string     `json:"check_note"`
}

func workshopAccountView(r model.BiliWorkshopAccount, merchantName string, bindings int64) WorkshopAccountView {
	return WorkshopAccountView{
		ID: r.ID, MerchantID: r.MerchantID, MerchantName: merchantName,
		ShopID: r.ShopID, ShopName: r.ShopName, Label: r.Label, BiliUID: r.BiliUID,
		IsEnabled: r.IsEnabled, Connected: r.Cookie != "" && r.ShopID != "",
		BindingCount: bindings, ShopMerchantID: r.ShopMerchantID, MallShopID: r.MallShopID,
		CheckedAt: r.CheckedAt, WorkshopOK: r.WorkshopOK, ShopOK: r.ShopOK, CheckNote: r.CheckNote,
	}
}

// AdminAccounts 列出全部B站店铺账号（超管视角）。
func (s *BiliWorkshopService) AdminAccounts() ([]WorkshopAccountView, error) {
	rows := []model.BiliWorkshopAccount{}
	if err := s.db.Order("id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]WorkshopAccountView, 0, len(rows))
	names := map[uint]string{}
	if len(rows) > 0 {
		ids := make([]uint, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.MerchantID)
		}
		var ms []model.Merchant
		if err := s.db.Select("id", "name").Where("id IN ?", ids).Find(&ms).Error; err != nil {
			return nil, err
		}
		for _, m := range ms {
			names[m.ID] = m.Name
		}
	}
	for _, r := range rows {
		var n int64
		if err := s.db.Model(&model.BiliWorkshopBinding{}).Where("account_id = ?", r.ID).Count(&n).Error; err != nil {
			return nil, err
		}
		out = append(out, workshopAccountView(r, names[r.MerchantID], n))
	}
	return out, nil
}

// CheckAccount 体检一个店铺账号：工坊与小店两套后台的接口各自是否可用，结果存回账号供后台展示。
// 小店会话失效时会先自动重新选店；SESSDATA 本身过期则两边都不可用，只能让商家重新登录。
func (s *BiliWorkshopService) CheckAccount(ctx context.Context, id uint) (*WorkshopAccountView, error) {
	a, err := s.AccountByID(id)
	if err != nil {
		return nil, errors.New("账号不存在")
	}
	if a.Cookie == "" {
		return nil, errors.New("该B站店铺尚未登录")
	}
	notes := []string{}
	workshopOK := s.client.probeUp(ctx, a.Cookie) == nil
	if workshopOK {
		if a.MallShopID == "" {
			if mall, err := s.client.mallShopID(ctx, a.Cookie); err == nil {
				a.MallShopID = mall
			}
		}
	} else {
		notes = append(notes, "工坊接口不可用（登录过期或没有工坊权限）")
	}
	shopErr := s.client.probeMerchantS(ctx, s.shopSessionFor(a))
	if shopErr == nil && a.ShopMerchantID == "" {
		if identity, err := s.client.identity(ctx, a.Cookie); err == nil && len(identity.Shops) == 1 {
			a.ShopMerchantID = string(identity.Shops[0].ID)
		}
	}
	switch {
	case shopErr == nil:
	case errors.Is(shopErr, errShopSession):
		notes = append(notes, "小店未登录：请商家用小店商家账号重新扫码登录")
	default:
		notes = append(notes, "小店接口不可用："+shopErr.Error())
	}
	if !workshopOK && shopErr != nil {
		notes = append(notes, "两套后台都不可用，通常是B站登录已过期")
	}
	now := time.Now()
	updates := map[string]any{"checked_at": &now, "workshop_ok": workshopOK, "shop_ok": shopErr == nil,
		"check_note": truncateRunes(strings.Join(notes, "；"), 500), "shop_merchant_id": a.ShopMerchantID, "mall_shop_id": a.MallShopID}
	if err := s.db.WithContext(ctx).Model(&model.BiliWorkshopAccount{}).Where("id = ?", a.ID).Updates(updates).Error; err != nil {
		return nil, err
	}
	var fresh model.BiliWorkshopAccount
	if err := s.db.WithContext(ctx).First(&fresh, a.ID).Error; err != nil {
		return nil, err
	}
	var name string
	s.db.WithContext(ctx).Model(&model.Merchant{}).Where("id = ?", fresh.MerchantID).Pluck("name", &name)
	var n int64
	s.db.WithContext(ctx).Model(&model.BiliWorkshopBinding{}).Where("account_id = ?", fresh.ID).Count(&n)
	view := workshopAccountView(fresh, name, n)
	return &view, nil
}

// AdminUpdateAccount 改备注与启用开关。停用后该店铺不再参与兑换查单。
func (s *BiliWorkshopService) AdminUpdateAccount(ctx context.Context, id uint, label *string, enabled *bool) error {
	updates := map[string]any{}
	if label != nil {
		v := strings.TrimSpace(*label)
		if len([]rune(v)) > 200 {
			return errors.New("备注最多200字")
		}
		updates["label"] = v
	}
	if enabled != nil {
		updates["is_enabled"] = *enabled
	}
	if len(updates) == 0 {
		return nil
	}
	res := s.db.WithContext(ctx).Model(&model.BiliWorkshopAccount{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("账号不存在")
	}
	return nil
}

// AdminDeleteAccount 删除账号。还挂着绑定时拒绝，避免兑换链路突然断掉。
func (s *BiliWorkshopService) AdminDeleteAccount(ctx context.Context, id uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&model.BiliWorkshopBinding{}).Where("account_id = ?", id).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return errors.New("该店铺还有绑定的商品规格，请先解除绑定")
		}
		res := tx.Delete(&model.BiliWorkshopAccount{}, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("账号不存在")
		}
		return nil
	})
}

// WorkshopProductBindingView 某商品的一条跨店绑定，带上店铺与规格的可读信息。
type WorkshopProductBindingView struct {
	ID            uint   `json:"id"`
	AccountID     uint   `json:"account_id"`
	AccountLabel  string `json:"account_label"`
	MerchantID    uint   `json:"merchant_id"`
	ShopID        string `json:"shop_id"`
	SkuID         uint   `json:"sku_id"`
	SkuCode       string `json:"sku_code"`
	ItemID        string `json:"item_id"`
	ExternalSkuID string `json:"external_sku_id"`
	Label         string `json:"label"`
	Source        string `json:"source"`
	AccountActive bool   `json:"account_active"`
	ItemName      string `json:"item_name"`
	SpecLabel     string `json:"spec_label"`
	Image         string `json:"image"`
	Price         int64  `json:"price"`
	// Editable 当前用户能否修改 / 解除这条绑定：超管全部可以；商家只能动本店账号的绑定。
	Editable bool `json:"editable"`
}

// AdminProductBindings 某商品在所有店铺上的绑定，供超管核对。
func (s *BiliWorkshopService) AdminProductBindings(productID uint) ([]WorkshopProductBindingView, error) {
	rows, err := s.productBindings(productID)
	for i := range rows {
		rows[i].Editable = true
	}
	return rows, err
}

func (s *BiliWorkshopService) productBindings(productID uint) ([]WorkshopProductBindingView, error) {
	out := []WorkshopProductBindingView{}
	err := s.db.Table("bili_workshop_bindings b").
		Joins("LEFT JOIN bili_workshop_accounts a ON a.id = b.account_id").
		Joins("LEFT JOIN skus k ON k.id = b.sku_id").
		Where("b.product_id = ?", productID).
		Select(`b.id, b.account_id, b.merchant_id, b.shop_id, b.sku_id,
			COALESCE(k.code, '') AS sku_code, b.item_id, b.external_sku_id, b.label, b.source,
			b.item_name, b.spec_label, b.image, b.price,
			COALESCE(NULLIF(a.label, ''), NULLIF(a.shop_name, ''), b.shop_id) AS account_label,
			COALESCE(a.is_enabled, false) AND COALESCE(a.cookie, '') <> '' AS account_active`).
		Order("b.sku_id asc, b.account_id asc").Scan(&out).Error
	return out, err
}

// AdminUnbind 按绑定主键解除（超管跨商家操作，不走商品归属校验）。
func (s *BiliWorkshopService) AdminUnbind(ctx context.Context, bindingID uint) error {
	res := s.db.WithContext(ctx).Delete(&model.BiliWorkshopBinding{}, bindingID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("绑定不存在")
	}
	return nil
}

// CanBrowseAccount 能否浏览该账号的B站商品目录。
// 超管不限；商家仅限自己名下的账号——别人家的商品目录不该被看见。
func (s *BiliWorkshopService) CanBrowseAccount(userID, accountID uint) error {
	super, err := IsSuperAdmin(s.db, userID)
	if err != nil {
		return err
	}
	if super {
		return nil
	}
	var a model.BiliWorkshopAccount
	if err := s.db.Select("id", "merchant_id").First(&a, accountID).Error; err != nil {
		return errors.New("店铺不存在")
	}
	ok, err := CanAccessMerchant(s.db, userID, a.MerchantID, MerchantActionRead)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("无权查看该B站店铺的商品")
	}
	return nil
}
