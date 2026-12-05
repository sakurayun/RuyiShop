// Package binarytag 在任意格式文件中嵌入"二进制溯源水印"，不破坏文件可打开性。
//
// 嵌入策略（双重保险）：
//  1. 通用尾部追加（适配所有格式）：
//     [MAGIC1 8B] [len 8B BE] [zlib(json) N B] [len 8B BE] [MAGIC2 8B]
//     绝大多数解码器忽略 trailing bytes，文件依然能正常打开。
//  2. 主流格式元数据嵌入（best-effort，失败不阻断）：
//     - JPEG：APP15 段
//     - PNG：tEXt chunk
//     - PDF：Info dict 注释（incremental update）
//     - MP4：顶层 udta atom
//
// 输出 = 原文件原始字节 + 水印附加，不修改任何已有字节，保持哈希之外的所有视觉/听觉/语义不变。
package binarytag

import (
	"encoding/json"
	"time"
)

// Payload 嵌入到文件中的溯源信息。字段名缩写以减小尾部体积。
type Payload struct {
	UID          uint      `json:"uid"`
	Username     string    `json:"u,omitempty"`
	OrderCode    string    `json:"oc"`
	OrderID      uint      `json:"oid,omitempty"`
	JobID        uint      `json:"jid"`
	AttachmentID uint      `json:"aid"`
	Timestamp    time.Time `json:"ts"`
	Nonce        string    `json:"n"`
	// Version 便于以后演进 trailer 协议。
	Version int `json:"v"`
}

// Marshal 把 Payload 序列化为紧凑 JSON（无空格）。
func (p Payload) Marshal() ([]byte, error) {
	if p.Version == 0 {
		p.Version = 1
	}
	return json.Marshal(p)
}

// Unmarshal 反序列化（用于水印提取/审计）。
func Unmarshal(b []byte) (*Payload, error) {
	var p Payload
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	return &p, nil
}
