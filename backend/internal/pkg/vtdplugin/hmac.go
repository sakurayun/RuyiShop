package vtdplugin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// SignPayload 规范签名串：v1|{plugin_id}|{version}|{file_md5}
func SignPayload(pluginID, version, fileMD5 string) string {
	return SignaturePayloadPrefix + pluginID + "|" + version + "|" + fileMD5
}

// Sign HMAC-SHA256(secret, payload)，小写 hex。
func Sign(secret []byte, pluginID, version, fileMD5 string) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(SignPayload(pluginID, version, fileMD5)))
	return hex.EncodeToString(mac.Sum(nil))
}

// Verify 恒定时间比较。
func Verify(secret []byte, pluginID, version, fileMD5, signature string) bool {
	want := Sign(secret, pluginID, version, fileMD5)
	return hmac.Equal([]byte(want), []byte(signature))
}
