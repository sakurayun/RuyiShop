package service

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

// 后台的各种编码一律由后端生成，用户不再手填（接口里传了也忽略，见各 handler）：
//   - 商品：p- + 8 位随机（全站不重复；商品链接里用它）
//   - 规格轴 spec1、spec2…（商品内）；规格值 opt1、opt2…（轴内）
//   - 增项 addon1…（商品内）；增项选项 opt1…（增项内）
//   - SKU：p<商品ID>- + 8 位随机（全站不重复；按规格补齐的 SKU 仍是 p<商品ID>-auto-<组合哈希>）
// 已有的编码不变：购物车、订单、增项选择、外部链接都按它引用。
// 服务层的 Create 系列在编码为空时生成，内部调用（导入、种子、测试）仍可指定编码。

const autoCodeAlphabet = "23456789abcdefghjkmnpqrstuvwxyz"

// autoCodeTries 生成的编码撞了唯一索引（并发创建）时重试的次数。
const autoCodeTries = 5

func randomAutoCode(n int) (string, error) {
	max := big.NewInt(int64(len(autoCodeAlphabet)))
	b := make([]byte, n)
	for i := range b {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = autoCodeAlphabet[v.Int64()]
	}
	return string(b), nil
}

// newProductCode 一个全站没用过的商品编码。
func newProductCode(db *gorm.DB) (string, error) {
	for i := 0; i < 10; i++ {
		r, err := randomAutoCode(8)
		if err != nil {
			return "", err
		}
		code := "p-" + r
		var n int64
		if err := db.Model(&model.Product{}).Where("code = ?", code).Count(&n).Error; err != nil {
			return "", err
		}
		if n == 0 {
			return code, nil
		}
	}
	return "", errors.New("生成商品编码失败，请重试")
}

// newSkuCode 一个全站没用过的 SKU 编码。
func newSkuCode(db *gorm.DB, productID uint) (string, error) {
	for i := 0; i < 10; i++ {
		r, err := randomAutoCode(8)
		if err != nil {
			return "", err
		}
		code := fmt.Sprintf("p%d-%s", productID, r)
		var n int64
		if err := db.Model(&model.Sku{}).Where("code = ?", code).Count(&n).Error; err != nil {
			return "", err
		}
		if n == 0 {
			return code, nil
		}
	}
	return "", errors.New("生成 SKU 编码失败，请重试")
}

// importProductCode 从B站导入的商品编码：bw-<B站商品ID>，全站已被占用（同一商品导入过）时用随机编码。
func importProductCode(db *gorm.DB, itemID string) (string, error) {
	code := "bw-" + itemID
	var n int64
	if err := db.Model(&model.Product{}).Where("code = ?", code).Count(&n).Error; err != nil {
		return "", err
	}
	if n == 0 && workshopCodePattern.MatchString(code) {
		return code, nil
	}
	return newProductCode(db)
}

// nextSeqCode 同一父级下的下一个序号编码 prefix1、prefix2…：从现有数量 + 1 起找第一个没用过的。
func nextSeqCode(db *gorm.DB, table any, scopeCol string, scopeID uint, prefix string) (string, error) {
	var n int64
	if err := db.Model(table).Where(scopeCol+" = ?", scopeID).Count(&n).Error; err != nil {
		return "", err
	}
	for i := n + 1; i < n+1000; i++ {
		code := fmt.Sprintf("%s%d", prefix, i)
		var used int64
		if err := db.Model(table).Where(scopeCol+" = ? AND code = ?", scopeID, code).Count(&used).Error; err != nil {
			return "", err
		}
		if used == 0 {
			return code, nil
		}
	}
	return "", errors.New("生成编码失败，请重试")
}

// createWithCode 编码为空时生成后再建；生成的编码撞了唯一索引（同时有人在建）就换一个重试。
// gen 生成编码，create 用这个编码建行（返回原始的数据库错误，以便识别唯一冲突）。
func createWithCode(code string, gen func() (string, error), create func(code string) error) error {
	if code != "" {
		return create(code)
	}
	var err error
	for i := 0; i < autoCodeTries; i++ {
		var c string
		if c, err = gen(); err != nil {
			return err
		}
		if err = create(c); err == nil || !isUniqueViolation(err) {
			return err
		}
	}
	return err
}
