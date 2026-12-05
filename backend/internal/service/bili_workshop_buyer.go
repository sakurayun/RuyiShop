package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// 兑换记录上的B站买家：mid / 昵称来自工坊订单接口，头像来自公开的用户名片接口。
// 头像只是展示用，查不到不影响任何业务；失败后按 workshopBuyerRetry 限频，避免反复打B站。

const (
	workshopBuyerRetry     = 24 * time.Hour
	workshopBuyerFaceBatch = 20
)

// biliUserCard 查B站用户名片（昵称、头像），不需要登录。
func (c *workshopClient) biliUserCard(ctx context.Context, mid string) (name, face string, err error) {
	raw, _, err := c.request(ctx, c.http, "https://space.bilibili.com", "GET",
		c.apiURL+"/x/web-interface/card?photo=false&mid="+url.QueryEscape(mid), nil)
	if err != nil {
		return "", "", err
	}
	var res struct {
		Code *int `json:"code"`
		Data struct {
			Card struct {
				Name string `json:"name"`
				Face string `json:"face"`
			} `json:"card"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Code == nil || *res.Code != 0 {
		return "", "", errors.New("B站用户名片接口不可用")
	}
	return strings.TrimSpace(res.Data.Card.Name), normalizeBiliFace(res.Data.Card.Face), nil
}

// normalizeBiliFace 统一成 https（接口偶尔返回 http:// 或 // 开头）。只接受B站图床，防止被塞入任意外链。
func normalizeBiliFace(face string) string {
	face = strings.TrimSpace(face)
	switch {
	case strings.HasPrefix(face, "//"):
		face = "https:" + face
	case strings.HasPrefix(face, "http://"):
		face = "https://" + strings.TrimPrefix(face, "http://")
	}
	u, err := url.Parse(face)
	if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Hostname(), ".hdslb.com") {
		return ""
	}
	return truncate(face, 500)
}

// fillBuyerFace 为一条兑换记录补头像（名片上的昵称也一并刷新）。失败时只记时间，等下次重试。
func (s *BiliWorkshopService) fillBuyerFace(ctx context.Context, redemptionID uint, mid string) {
	if mid == "" {
		return
	}
	// 失败不记日志：buyer_info_at 已记下这次尝试，按 workshopBuyerRetry 之后自动重试。
	updates := map[string]any{"buyer_info_at": time.Now()}
	if name, face, err := s.client.biliUserCard(ctx, mid); err == nil {
		if face != "" {
			updates["buyer_face"] = face
		}
		if name != "" {
			updates["buyer_name"] = truncateRunes(name, 100)
		}
	}
	_ = s.db.WithContext(ctx).Model(&model.BiliWorkshopRedemption{}).Where("id = ?", redemptionID).Updates(updates).Error
}

// fillMissingBuyerFaces 补一批缺头像的兑换记录（退款巡检每轮调用），返回处理条数。
func (s *BiliWorkshopService) fillMissingBuyerFaces(ctx context.Context, limit int) int {
	var rows []model.BiliWorkshopRedemption
	if err := s.db.WithContext(ctx).Select("id", "buyer_mid").
		Where("buyer_mid <> '' AND buyer_face = ''").
		Where("buyer_info_at IS NULL OR buyer_info_at < ?", time.Now().Add(-workshopBuyerRetry)).
		Order("id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return 0
	}
	for i, r := range rows {
		if i > 0 {
			select {
			case <-ctx.Done():
				return i
			case <-time.After(workshopRefundPace):
			}
		}
		qctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		s.fillBuyerFace(qctx, r.ID, r.BuyerMid)
		cancel()
	}
	return len(rows)
}

// recordBuyer 旧兑换记录缺 mid / 昵称时，用巡检查到的订单补上。
func (s *BiliWorkshopService) recordBuyer(ctx context.Context, r *model.BiliWorkshopRedemption, mid, name string) {
	if r.BuyerMid != "" || mid == "" {
		return
	}
	_ = s.db.WithContext(ctx).Model(&model.BiliWorkshopRedemption{}).Where("id = ? AND buyer_mid = ''", r.ID).
		Updates(map[string]any{"buyer_mid": mid, "buyer_name": truncateRunes(name, 100)}).Error
}
