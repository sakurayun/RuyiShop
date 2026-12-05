package model

import (
	"database/sql/driver"
	"fmt"
	"strings"
)

// NullableNumeric 承载可空 numeric 列（如 sku_prices.compare_at_price）。
//
// 底层是 string，JSON 序列化仍表现为字符串，对前端契约透明；但落库时会把
// 空串规范化为 SQL NULL —— 否则 GORM 会把 "" 塞进 INSERT，Postgres 拒绝把
// '' 转成 numeric 并报 22P02（invalid input syntax for type numeric: ""）。
// 读回 NULL 时呈现为空串，与旧的 string 字段行为一致。
type NullableNumeric string

// Value 实现 driver.Valuer：空白串 → NULL，其余原样下发交给 Postgres 解析。
func (n NullableNumeric) Value() (driver.Value, error) {
	if strings.TrimSpace(string(n)) == "" {
		return nil, nil
	}
	return string(n), nil
}

// Scan 实现 sql.Scanner：NULL → 空串，字符串/字节切片原样接收。
func (n *NullableNumeric) Scan(v any) error {
	switch s := v.(type) {
	case nil:
		*n = ""
	case string:
		*n = NullableNumeric(s)
	case []byte:
		*n = NullableNumeric(s)
	default:
		*n = NullableNumeric(fmt.Sprintf("%v", v))
	}
	return nil
}
