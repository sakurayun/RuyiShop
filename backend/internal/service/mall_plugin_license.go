package service

import (
	"errors"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// ResolveSkuPluginLicense 读取 SKU 上 duration 规格选项，得到许可证时长。
// 没有有效期轴时视为永久有效，兼容非插件商品与旧数据。
func ResolveSkuPluginLicense(db *gorm.DB, skuID uint) (permanent bool, seconds int64, err error) {
	if skuID == 0 {
		return true, 0, nil
	}
	var skuOpts []model.SkuOption
	if err := db.Where("sku_id = ?", skuID).Find(&skuOpts).Error; err != nil {
		return true, 0, err
	}
	if len(skuOpts) == 0 {
		return true, 0, nil
	}
	axisIDs := make([]uint, 0, len(skuOpts))
	for _, o := range skuOpts {
		axisIDs = append(axisIDs, o.AxisID)
	}
	var axes []model.SpecAxis
	if err := db.Where("id IN ? AND display_mode = ?", axisIDs, model.SpecDisplayDuration).
		Find(&axes).Error; err != nil {
		return true, 0, err
	}
	if len(axes) == 0 {
		return true, 0, nil
	}
	durationAxis := map[uint]struct{}{}
	for _, a := range axes {
		durationAxis[a.ID] = struct{}{}
	}
	for _, so := range skuOpts {
		if _, ok := durationAxis[so.AxisID]; !ok || so.OptionID == nil {
			continue
		}
		var opt model.SpecOption
		if err := db.First(&opt, *so.OptionID).Error; err != nil {
			return true, 0, err
		}
		if opt.ValidityPermanent {
			return true, 0, nil
		}
		sec, nerr := model.NormalizeSpecValidity(false, opt.ValidityDays, opt.ValidityHours, opt.ValidityMinutes, opt.ValiditySeconds)
		if nerr != nil {
			// 轴改成 duration 后旧选项可能尚未填写时长，下单按永久处理，避免结账失败。
			if errors.Is(nerr, model.ErrSpecValidityEmpty) {
				return true, 0, nil
			}
			return false, 0, nerr
		}
		return false, sec, nil
	}
	return true, 0, nil
}

func stampOrderItemPluginLicense(db *gorm.DB, item *model.OrderItem) error {
	if item == nil {
		return nil
	}
	perm, sec, err := ResolveSkuPluginLicense(db, item.SkuID)
	if err != nil {
		return err
	}
	item.PluginLicensePermanent = perm
	item.PluginValiditySeconds = sec
	return nil
}
