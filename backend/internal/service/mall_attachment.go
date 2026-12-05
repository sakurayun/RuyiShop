package service

import (
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 附件下载代理：购买校验 + 审计。
//
// 校验语义：
//   - requires_purchase=false：直接放行
//   - userID==0：拒绝（DownloadDenyNotPurchased）
//   - 否则查买家是否拥有"已支付"订单（status ∈ {in_progress,pending_accept,completed} 或 paid_at 非空），
//     且该订单内有订单项的 SKU 归属附件所属商品；若附件指定了 sku_id，则订单项必须正好是该 SKU。
//     注意：用 order_items→skus 反查商品，而非 orders.product_id —— 后者只是首个订单项的商品，
//     批量派发的礼物订单可跨多个商品（虚拟 + 实体混合），直接比对会漏判。
//   - super-admin / mall_operator 内部下载始终放行。

type AttachmentDownloadService struct{ db *gorm.DB }

func NewMallAttachmentDownload(db *gorm.DB) *AttachmentDownloadService {
	return &AttachmentDownloadService{db: db}
}

type DownloadDecision int

const (
	DownloadAllow DownloadDecision = iota
	DownloadDenyNotPurchased
	// DownloadDenyOrderNotImplemented 已废弃；保留枚举值避免外部 case 漏接，但不再返回。
	DownloadDenyOrderNotImplemented
)

// Authorize 返回放行判定。
//
// 调用方在拿到 DownloadAllow 时再写审计日志并执行 302。
func (s *AttachmentDownloadService) Authorize(att *model.ProductAttachment, userID uint) DownloadDecision {
	if !att.RequiresPurchase {
		return DownloadAllow
	}
	if userID == 0 {
		return DownloadDenyNotPurchased
	}
	// 内部角色旁路（运营/超管内部测试）
	var roleC int64
	_ = s.db.Table("users u").
		Joins("JOIN user_roles ur ON ur.user_id = u.id").
		Joins("JOIN roles r ON r.id = ur.role_id").
		Where("u.id = ? AND r.code IN ?", userID, []string{model.RoleSuperAdmin, "mall_operator"}).
		Count(&roleC).Error
	if roleC > 0 {
		return DownloadAllow
	}

	// 真实校验：买家是否有已支付订单覆盖该附件。
	// 经 order_items→skus 反查订单项所属商品，礼物订单可跨多商品，不能比对 orders.product_id。
	q := s.db.Table("orders o").
		Joins("JOIN order_items oi ON oi.order_id = o.id").
		Joins("JOIN skus sk ON sk.id = oi.sku_id").
		Where("o.buyer_user_id = ?", userID).
		Where("sk.product_id = ?", att.ProductID).
		Where(paidOrderSQL) // S1：关闭的订单不算已购买
	if att.SkuID != nil {
		q = q.Where("oi.sku_id = ?", *att.SkuID)
	}
	var c int64
	if err := q.Count(&c).Error; err != nil || c == 0 {
		return DownloadDenyNotPurchased
	}
	return DownloadAllow
}

// LogDownload 写审计行；非阻塞错误：失败也不影响下载流程。
func (s *AttachmentDownloadService) LogDownload(attID, userID uint, ip, ua string) {
	row := model.AttachmentDownloadLog{
		AttachmentID: attID,
		UserID:       userID,
		IP:           truncate(ip, 64),
		// 微信等 WebView UA 常超 300，列宽 500 仍可能被异常头顶破。
		UserAgent: truncate(ua, 500),
	}
	_ = s.db.Create(&row).Error
}

// LookupBuyerOrder 找一笔覆盖该附件的买家"已支付"订单（供水印 payload 写入 order_code）。
//
// 单文件下载并不直接绑定订单号，但水印 payload 里希望尽量带上订单号便于事后追溯。
// 这里做 best-effort：返回最近一条匹配 product_id（+ sku_id 若指定）的已付订单；
// 都没有则返回 nil（payload.OrderCode 留空，仍能用 uid + ts + nonce 完成溯源）。
// 同 Authorize：经 order_items→skus 反查订单项所属商品，兼容跨多商品的礼物订单。
func (s *AttachmentDownloadService) LookupBuyerOrder(userID, productID uint, skuID *uint) *model.Order {
	q := s.db.Table("orders").
		Select("orders.*").
		Joins("JOIN order_items oi ON oi.order_id = orders.id").
		Joins("JOIN skus sk ON sk.id = oi.sku_id").
		Where("orders.buyer_user_id = ?", userID).
		Where("sk.product_id = ?", productID).
		Where(paidOrderCond("orders"))
	if skuID != nil {
		q = q.Where("oi.sku_id = ?", *skuID)
	}
	var ord model.Order
	if err := q.Order("orders.placed_at DESC").First(&ord).Error; err != nil {
		return nil
	}
	return &ord
}

// DB 暴露给 handler 用于补查 user 等扩展信息。
func (s *AttachmentDownloadService) DB() *gorm.DB { return s.db }
