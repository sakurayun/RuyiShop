package service

import (
	"errors"
	"fmt"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrSkuInput SKU 入参不合法（库存为负、币种重复……），handler 回 400。
var ErrSkuInput = errors.New("SKU 参数不合法")

type skuInputError string

func (e skuInputError) Error() string { return string(e) }
func (e skuInputError) Unwrap() error { return ErrSkuInput }

// SkuRowUpdate 逐行改 SKU（后台 SKU 表格直接改价 / 改库存 / 开售，MCP sku_update_batch）。
// 每个字段 nil = 不动。
type SkuRowUpdate struct {
	SkuID  uint    `json:"sku_id"`
	Status *string `json:"status"`
	// StockTotal 设成这个总库存；StockDelta 在当前总库存上加减（两者都给时以 StockTotal 为准）。
	StockTotal *int    `json:"stock_total"`
	StockDelta *int    `json:"stock_delta"`
	Memo       *string `json:"memo"`
	// Prices 按币种合并：给出的币种新增或覆盖，没给的币种保持原样（要删一个币种的价用单个 SKU 的改价）。
	Prices []SkuPriceItem `json:"prices"`
}

// BulkUpdateRows 逐行尽力执行（每行一个事务，一行失败不影响其他行），返回成功 / 失败明细。
// 每行都校验 SKU 属于 productID（越权防护 C1）。
func (s *SkuService) BulkUpdateRows(productID uint, rows []SkuRowUpdate) (BulkResult, error) {
	res := BulkResult{Success: []uint{}, Failed: []BulkFailedItem{}}
	if len(rows) == 0 {
		return res, errors.New("rows 不能为空")
	}
	if len(rows) > 500 {
		return res, errors.New("一次最多修改 500 个 SKU")
	}
	for _, row := range rows {
		if err := s.updateRow(productID, row); err != nil {
			res.Failed = append(res.Failed, BulkFailedItem{SkuID: row.SkuID, Reason: err.Error()})
			continue
		}
		res.Success = append(res.Success, row.SkuID)
	}
	return res, nil
}

func (s *SkuService) updateRow(productID uint, row SkuRowUpdate) error {
	var prices []model.SkuPrice
	if len(row.Prices) > 0 {
		parsed, err := s.parsePriceItems(row.Prices)
		if err != nil {
			return err
		}
		prices = parsed
	}
	if row.Status != nil && !validSkuStatus(*row.Status) {
		return ErrInvalidSkuStatus
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		var sk model.Sku
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&sk, row.SkuID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSkuNotFound
			}
			return err
		}
		if sk.ProductID != productID {
			return ErrSkuNotFound
		}
		updates := map[string]any{}
		if row.Status != nil {
			updates["status"] = *row.Status
		}
		if row.Memo != nil {
			updates["memo"] = strings.TrimSpace(*row.Memo)
		}
		if row.StockTotal != nil || row.StockDelta != nil {
			total := sk.StockTotal
			if row.StockTotal != nil {
				total = *row.StockTotal
			} else {
				total += *row.StockDelta
			}
			if total < 0 {
				return errors.New("总库存不能为负")
			}
			if total < sk.StockReserved {
				return fmt.Errorf("总库存 (%d) 不能低于已冻结库存 (%d)", total, sk.StockReserved)
			}
			updates["stock_total"] = total
			updates["stock_version"] = gorm.Expr("stock_version + 1")
		}
		if len(updates) > 0 {
			if err := tx.Model(&sk).Updates(updates).Error; err != nil {
				return err
			}
		}
		for _, p := range prices {
			p.SkuID = sk.ID
			enabled := p.IsEnabled // Create 会用库里的默认值（true）回填这个字段，先记下来
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "sku_id"}, {Name: "currency_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"price", "compare_at_price", "is_enabled"}),
			}).Create(&p).Error; err != nil {
				return err
			}
			// is_enabled 列有 default:true，插入时零值 false 会被省掉：显式写一次。
			if !enabled {
				if err := tx.Model(&model.SkuPrice{}).Where("sku_id = ? AND currency_id = ?", sk.ID, p.CurrencyID).
					Update("is_enabled", false).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}
