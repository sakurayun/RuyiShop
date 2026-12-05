package database

import (
	"errors"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 通知模板种子。仅"创建"，不覆盖管理员手工修改。
//
// 模板变量约定（NotificationService.SendByTemplate vars）：
//   - {{order_code}}    订单号
//   - {{carrier}}       快递公司名（中文/编码）
//   - {{tracking}}      快递单号
var defaultNotificationTemplates = []model.NotificationTemplate{
	{
		Code:     "order.form_required",
		Title:    "订单需要填写表单",
		Content:  "订单 {{order_code}} 还需要您填写 {{count}} 份表单后才能进入下一步，请尽快完成。",
		Category: "order",
		Enabled:  true,
	},
	{
		Code:     "order.form_completed",
		Title:    "表单已完成",
		Content:  "订单 {{order_code}} 的表单已全部填写完毕，订单进入下一步。",
		Category: "order",
		Enabled:  true,
	},
	{
		Code:     "order.dispatched",
		Title:    "您的订单已发货",
		Content:  "订单 {{order_code}} · {{carrier}} {{tracking}} 已发货，您可以在订单详情中查看物流轨迹。",
		Category: "order",
		Enabled:  true,
	},
	{
		Code:     "order.delivered",
		Title:    "您的订单已签收",
		Content:  "订单 {{order_code}} · {{carrier}} {{tracking}} 已签收，感谢使用！",
		Category: "order",
		Enabled:  true,
	},
	{
		Code:     "gift.published",
		Title:    "您收到一份礼物",
		Content:  "管理员为您派发了礼物订单 {{order_code}}，请在「我的订单」中查看并领取。",
		Category: "order",
		Enabled:  true,
	},
}

func upsertNotificationTemplates(db *gorm.DB) error {
	for i := range defaultNotificationTemplates {
		t := defaultNotificationTemplates[i]
		var existing model.NotificationTemplate
		err := db.Where("code = ?", t.Code).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := db.Create(&t).Error; err != nil {
				return err
			}
		case err == nil:
			// 已存在则跳过：保留管理员的修改
		default:
			return err
		}
	}
	return nil
}
