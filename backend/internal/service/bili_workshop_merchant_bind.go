package service

import (
	"context"
	"errors"

	"github.com/pointshop/backend/internal/model"
)

// 商家自助绑定：店主 / 管理员（与编辑商品同一权限）可以把本店登记的B站店铺（工坊 / 小店）里的商品规格
// 绑到本店商品的 SKU 上。用到的B站店铺账号必须属于商品所在的商家——商家不能把自己的商品挂到别人的店上。
// 超管配置的跨店代售绑定（账号属于别的商家）商家只能看，不能改、不能解除。员工只读。
// 超管仍走 /super 下的接口，不受这里的限制。

var (
	ErrWorkshopBindNoAccess     = errors.New("无权查看该商品的B站绑定")
	ErrWorkshopBindForbidden    = errors.New("只有本店店主或管理员可以修改B站绑定")
	ErrWorkshopBindForeignShop  = errors.New("只能使用本店登记的B站店铺")
	ErrWorkshopBindForeignEntry = errors.New("这条绑定由超级管理员配置（其它店铺代售），本店不能修改")
)

// WorkshopBindContext 商品编辑页绑定面板的上下文：本店登记的B站店铺账号，以及当前用户能否修改。
type WorkshopBindContext struct {
	CanEdit  bool                  `json:"can_edit"`
	Accounts []WorkshopAccountView `json:"accounts"`
}

// bindProduct 读商品并校验当前用户对其所属商家的权限：至少要能读，返回是否可写（店主 / 管理员 / 超管）。
func (s *BiliWorkshopService) bindProduct(userID, productID uint) (*model.Product, bool, error) {
	p, err := s.Product(productID)
	if err != nil {
		return nil, false, errors.New("商品不存在")
	}
	read, err := CanAccessMerchant(s.db, userID, p.MerchantID, MerchantActionRead)
	if err != nil {
		return nil, false, err
	}
	if !read {
		return nil, false, ErrWorkshopBindNoAccess
	}
	write, err := CanAccessMerchant(s.db, userID, p.MerchantID, MerchantActionWrite)
	return p, write, err
}

// editableProduct 同 bindProduct，但要求可写。
func (s *BiliWorkshopService) editableProduct(userID, productID uint) (*model.Product, error) {
	p, write, err := s.bindProduct(userID, productID)
	if err != nil {
		return nil, err
	}
	if !write {
		return nil, ErrWorkshopBindForbidden
	}
	return p, nil
}

// MerchantBindContext 本店登记的B站店铺账号（不含凭据）与当前用户能否修改绑定。
func (s *BiliWorkshopService) MerchantBindContext(userID, productID uint) (*WorkshopBindContext, error) {
	p, write, err := s.bindProduct(userID, productID)
	if err != nil {
		return nil, err
	}
	rows := []model.BiliWorkshopAccount{}
	if err := s.db.Where("merchant_id = ?", p.MerchantID).Order("id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	var m model.Merchant
	if err := s.db.Select("id", "name").First(&m, p.MerchantID).Error; err != nil {
		return nil, err
	}
	out := &WorkshopBindContext{CanEdit: write, Accounts: make([]WorkshopAccountView, 0, len(rows))}
	for _, r := range rows {
		var n int64
		if err := s.db.Model(&model.BiliWorkshopBinding{}).Where("account_id = ?", r.ID).Count(&n).Error; err != nil {
			return nil, err
		}
		out.Accounts = append(out.Accounts, workshopAccountView(r, m.Name, n))
	}
	return out, nil
}

// MerchantProductBindings 商品的全部绑定（含超管配置的跨店绑定），Editable 标出本店能改的那些。
func (s *BiliWorkshopService) MerchantProductBindings(userID, productID uint) ([]WorkshopProductBindingView, error) {
	p, write, err := s.bindProduct(userID, productID)
	if err != nil {
		return nil, err
	}
	rows, err := s.productBindings(productID)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].Editable = write && rows[i].MerchantID == p.MerchantID
	}
	return rows, nil
}

// MerchantMallSkus 商品的SKU及规格文案（绑定下拉框用），读权限即可。
func (s *BiliWorkshopService) MerchantMallSkus(userID, productID uint) ([]MallSkuOption, error) {
	if _, _, err := s.bindProduct(userID, productID); err != nil {
		return nil, err
	}
	return s.MallSkuOptions(productID)
}

// MerchantBindAccount 校验账号可用于该商品的自助绑定：当前用户可写，且账号属于商品所在的商家。
// 浏览商品目录、订单反查、体检账号都先过这一关。
func (s *BiliWorkshopService) MerchantBindAccount(userID, productID, accountID uint) (*model.BiliWorkshopAccount, error) {
	p, err := s.editableProduct(userID, productID)
	if err != nil {
		return nil, err
	}
	a, err := s.AccountByID(accountID)
	if err != nil {
		return nil, errors.New("B站店铺不存在")
	}
	if a.MerchantID != p.MerchantID {
		return nil, ErrWorkshopBindForeignShop
	}
	return a, nil
}

// MerchantBindItem 商家保存一个B站商品全部规格与本商品SKU的对照（只能用本店的B站店铺）。
func (s *BiliWorkshopService) MerchantBindItem(ctx context.Context, userID, productID uint, in WorkshopItemBindInput) (*WorkshopItemBindResult, error) {
	if _, err := s.MerchantBindAccount(userID, productID, in.AccountID); err != nil {
		return nil, err
	}
	return s.BindItem(ctx, productID, in)
}

// MerchantUnbind 商家解除本商品上、本店B站店铺的一条绑定；超管配置的跨店绑定不能动。
func (s *BiliWorkshopService) MerchantUnbind(ctx context.Context, userID, productID, bindingID uint) error {
	p, err := s.editableProduct(userID, productID)
	if err != nil {
		return err
	}
	var b model.BiliWorkshopBinding
	if err := s.db.WithContext(ctx).Where("id = ? AND product_id = ?", bindingID, p.ID).First(&b).Error; err != nil {
		return errors.New("绑定不存在")
	}
	if b.MerchantID != p.MerchantID {
		return ErrWorkshopBindForeignEntry
	}
	return s.db.WithContext(ctx).Where("id = ? AND product_id = ? AND merchant_id = ?", b.ID, p.ID, p.MerchantID).
		Delete(&model.BiliWorkshopBinding{}).Error
}

// IsWorkshopBindDenied 权限类错误（handler 回 403）。
func IsWorkshopBindDenied(err error) bool {
	return errors.Is(err, ErrWorkshopBindNoAccess) || errors.Is(err, ErrWorkshopBindForbidden) ||
		errors.Is(err, ErrWorkshopBindForeignShop) || errors.Is(err, ErrWorkshopBindForeignEntry)
}
