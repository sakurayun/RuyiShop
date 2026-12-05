package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

func listingTools() []*Tool {
	return []*Tool{
		{
			Name:  "listing_check",
			Title: "上架清单",
			Description: `检查商品离上架还差什么。每一项有 level（blocker 必须补全 / warning 建议 / ok 已完成）、detail（原因）、` +
				`tools（能修好它的工具；为空表示只能在网页后台完成）、forcible（超管能否跳过）。按 blocker 逐项修，直到 can_submit 为 true。` +
				`skus 里是每个 SKU 能不能买、为什么。规则详见资源 vup-shop://guide/listing-rules。`,
			Scope: "mall:product:read", ReadOnly: true,
			Schema: obj(props(req("product_id", idSchema("商品 id")))),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					ProductID ID `json:"product_id"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				p, err := c.product(a.ProductID)
				if err != nil {
					return nil, err
				}
				r, err := c.readiness(p.ID)
				if err != nil {
					return nil, err
				}
				return map[string]any{"product": productBrief(p), "can_submit": r.CanSubmit, "can_force": r.CanForce,
					"items": r.Items, "skus": r.Skus, "next_steps": nextSteps(p, r)}, nil
			},
		},
		{
			Name:  "listing_submit",
			Title: "提交上架",
			Description: `上架商品：商家 = 提交平台审核（状态变为 pending_review，审核通过后自动在售）；平台超管 = 直接上架。` +
				`先用 listing_check 确认 can_submit，并把商品信息给用户确认。没满足条件时返回失败和完整清单（按 blocker 修好再提交）。` +
				`note 是给审核人的说明。force 只对超管有效：跳过「可售 SKU」「封面」检查（交付物检查不能跳过），除非用户明确要求不要用。`,
			Scope: "mall:product:write", Destructive: true,
			Schema: obj(props(req("product_id", idSchema("商品 id")), opt("note", str("给审核人的说明（可选，最多 500 字）")),
				opt("force", boolean("超管：仍然上架（跳过可跳过的检查）")))),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					ProductID ID     `json:"product_id"`
					Note      string `json:"note"`
					Force     bool   `json:"force"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				var res struct {
					Status string                      `json:"status"`
					Review *model.ProductListingReview `json:"review"`
				}
				err := c.send(http.MethodPut, fmt.Sprintf("/admin/mall/products/%d/status", a.ProductID),
					map[string]any{"status": model.ProductStatusListed, "note": a.Note, "force": a.Force}, &res)
				var ae *APIError
				if errors.As(err, &ae) && ae.Code == response.CodeListingBlocked {
					var r service.ProductReadiness
					_ = json.Unmarshal(ae.Data, &r)
					return map[string]any{"readiness": compactReadiness(&r)}, fmt.Errorf("%s。按 readiness.blockers 里的 tools 逐项补全后再提交", ae.Msg)
				}
				if err != nil {
					return nil, err
				}
				msg := "已上架，买家现在可以购买"
				if res.Status == model.ProductStatusPendingReview {
					msg = "已提交上架审核，平台审核通过后自动上架；审核期间可以 listing_withdraw 撤回"
				}
				return map[string]any{"status": res.Status, "message": msg}, nil
			},
		},
		{
			Name:        "listing_withdraw",
			Title:       "撤回上架申请",
			Description: `撤回审核中的上架申请，商品回到提交前的状态（可以修改后重新提交）。`,
			Scope:       "mall:product:write",
			Schema:      obj(props(req("product_id", idSchema("商品 id")))),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					ProductID ID `json:"product_id"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				if err := c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/listing-review/withdraw", a.ProductID), nil, nil); err != nil {
					return nil, err
				}
				return c.productOutcome(uint(a.ProductID), []string{"已撤回上架申请"})
			},
		},
		{
			Name:        "product_delist",
			Title:       "下架商品",
			Description: `把在售商品下架（买家看不到、不能购买；已有订单不受影响）。之后重新上架商家需要再次审核。需要 confirm: true。`,
			Scope:       "mall:product:write", Destructive: true,
			Schema: obj(props(req("product_id", idSchema("商品 id")), confirmProp)),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					ProductID ID   `json:"product_id"`
					Confirm   bool `json:"confirm"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				if err := c.send(http.MethodPut, fmt.Sprintf("/admin/mall/products/%d/status", a.ProductID),
					map[string]any{"status": model.ProductStatusDelisted}, nil); err != nil {
					return nil, err
				}
				return map[string]any{"status": model.ProductStatusDelisted, "message": "已下架"}, nil
			},
		},
	}
}
