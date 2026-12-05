// Package ws 实现自定义二进制消息协议 + 简单 AES-CTR 混淆。
//
// 帧格式 (网络字节序):
//
//	+------+------+--------+--------------------+----------------+
//	| MAGIC|  T   |  LEN   |        IV          |   CIPHERTEXT   |
//	|  1B  |  1B  |   2B   |        16B         |     N bytes    |
//	+------+------+--------+--------------------+----------------+
//
//	MAGIC      = 0xA7
//	T          = 事件类型（见 Event* 常量）
//	LEN        = 16 + N（IV + 密文长度），uint16 BE
//	IV         = 每帧随机 16 字节
//	CIPHERTEXT = AES-256-CTR( JSON 序列化的事件 payload )
//
// session key 通过 HMAC-SHA256(共享盐, accessToken) 派生 —— 每个用户每次登录得到的 key 不同；
// 服务端在用户首次连入时用其 access token 重新派生即可，无需在帧中携带。
package ws

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
)

const (
	Magic byte = 0xA7

	EventHello         byte = 0x10 // 服务器主动 hello / 心跳确认
	EventTokenRefresh  byte = 0x20 // 通知客户端刷新 access token
	EventMenuChanged   byte = 0x21 // 当前用户菜单变化
	EventPermsChanged  byte = 0x22 // 当前用户权限/角色变化（需要重新拉取 me 与菜单）
	EventForceLogout   byte = 0x23 // 强制下线（账号被禁用 / 删除）
	EventBroadcastInfo byte = 0x30 // 全员公告（payload.text）

	// 公告/通知系统事件（受众用 Hub.NotifyUsers 精确下发）
	EventAnnouncementNew byte = 0x40 // 新公告：payload {id, title, priority, force_popup}
	EventNotificationNew byte = 0x41 // 新通知：payload {id, title, category}
)

// kdfSalt 是与前端协商好的常量盐；只决定密钥派生公式，并非"绝对秘密"。
// 修改它需要前后端同步。
var kdfSalt = []byte("pointshop.realtime.kdf.v1")

// DeriveKey 根据 access token 派生 32B AES key
func DeriveKey(accessToken string) []byte {
	h := hmac.New(sha256.New, kdfSalt)
	h.Write([]byte(accessToken))
	return h.Sum(nil) // 32B
}

var ErrShortFrame = errors.New("ws: short frame")
var ErrBadMagic = errors.New("ws: bad magic")

// Encode 序列化一个事件帧
func Encode(key []byte, evt byte, payload any) ([]byte, error) {
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, aes.BlockSize) // 16
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	cipherText := make([]byte, len(plain))
	cipher.NewCTR(block, iv).XORKeyStream(cipherText, plain)

	body := append(iv, cipherText...) // 16 + N
	if len(body) > 0xFFFF {
		return nil, errors.New("ws: payload too large")
	}

	frame := make([]byte, 4+len(body))
	frame[0] = Magic
	frame[1] = evt
	binary.BigEndian.PutUint16(frame[2:4], uint16(len(body)))
	copy(frame[4:], body)
	return frame, nil
}

// Decode 解析一个事件帧；返回事件类型 + 反序列化的 payload（map / 任意 JSON）
func Decode(key, frame []byte) (byte, map[string]any, error) {
	if len(frame) < 4+aes.BlockSize {
		return 0, nil, ErrShortFrame
	}
	if frame[0] != Magic {
		return 0, nil, ErrBadMagic
	}
	evt := frame[1]
	bodyLen := int(binary.BigEndian.Uint16(frame[2:4]))
	if len(frame) < 4+bodyLen {
		return 0, nil, ErrShortFrame
	}
	iv := frame[4 : 4+aes.BlockSize]
	ct := frame[4+aes.BlockSize : 4+bodyLen]

	block, err := aes.NewCipher(key)
	if err != nil {
		return 0, nil, err
	}
	plain := make([]byte, len(ct))
	cipher.NewCTR(block, iv).XORKeyStream(plain, ct)

	out := map[string]any{}
	if len(plain) > 0 {
		if err := json.Unmarshal(plain, &out); err != nil {
			return 0, nil, err
		}
	}
	return evt, out, nil
}
