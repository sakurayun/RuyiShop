package service

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

func TestPhoneStorageSMSFlow(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	phone := "13800138701"
	if err := svc.SendPublicSMS(ctx, SMSSendPublicInput{Phone: "+86 138-0013-8701", Scene: SMSSceneLogin}); err != nil {
		t.Fatal(err)
	}
	// Fake 只为实际收到的号码存验证码，摘要或密文误传到阿里云将无法登录。
	u, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: phone, Code: "000000"})
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Phone     string
		PhoneHash string
	}
	if err := svc.db.Table("users").Select("phone", "phone_hash").Where("id = ?", u.ID).Scan(&raw).Error; err != nil {
		t.Fatal(err)
	}
	if raw.Phone == phone || !strings.HasPrefix(raw.Phone, "enc:v1:") || len(raw.PhoneHash) != 64 {
		t.Fatal("数据库仍有明文或摘要未保存")
	}
	digest, err := model.PhoneDigest(svc.db, phone)
	if err != nil || raw.PhoneHash != digest {
		t.Fatal("摘要不一致")
	}
	var count int64
	if err := svc.db.Table("sms_daily_counts").Where("phone = ?", digest).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("日额度没有使用摘要")
	}
	if err := svc.db.Table("sms_daily_counts").Where("phone = ?", phone).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("日额度含明文号码")
	}
	// 旧号发码从数据库解密，不采纳请求中的替代号码。
	if err := svc.SendMeSMS(ctx, u.ID, SMSSendMeInput{Phone: "13900138701", Scene: SMSSceneRebindOld}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := fake.Check(ctx, phone, SMSSceneRebindOld, "000000"); !ok {
		t.Fatal("旧号发码未使用解密号码")
	}
	fake.Plant(phone, SMSSceneReset, "123456")
	if err := svc.ResetPasswordBySMS(ctx, SMSResetInput{Phone: phone, Code: "123456", NewPassword: "new-password-123"}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.AuthenticatePassword(ctx, "+86 13800138701", "new-password-123", true)
	if err != nil || got.ID != u.ID {
		t.Fatalf("摘要密码登录失败: %v", err)
	}
	body, err := json.Marshal(got)
	if err != nil || strings.Contains(string(body), raw.Phone) || strings.Contains(string(body), raw.PhoneHash) {
		t.Fatal("密文或摘要泄漏到 API")
	}
	fake.Plant(phone, SMSSceneUnbind, "654321")
	if _, err := svc.UnbindPhone(ctx, u.ID, "654321"); err != nil {
		t.Fatal(err)
	}
	if err := svc.db.Table("users").Where("id = ? AND (phone IS NOT NULL OR phone_hash IS NOT NULL)", u.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("解绑未清理密文和摘要")
	}
}

func TestPhoneStorageWritesAndUniqueness(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	phone := "13800138711"
	u := mkPhoneUser(t, svc, "storage-writes", phone, "password-123")
	duplicate := model.User{Username: "duplicate-phone", Email: "duplicate@test.invalid", Phone: &phone, PasswordHash: "x"}
	if err := svc.db.Create(&duplicate).Error; err == nil {
		t.Fatal("随机密文绕过了号码唯一约束")
	}
	firstCipher := *u.PhoneCipher
	u.Nickname = "新昵称"
	if err := svc.db.Save(&u).Error; err != nil {
		t.Fatal(err)
	}
	if *u.PhoneCipher == firstCipher {
		t.Fatal("保存时密文应使用新的随机 nonce")
	}
	changed := "13900138711"
	if err := svc.db.Model(&u).Update("phone", changed).Error; err != nil {
		t.Fatal(err)
	}
	got := storedUser(t, svc, u.ID)
	if got.Phone == nil || *got.Phone != changed {
		t.Fatal("map 更新号码失败")
	}
	if found, err := svc.AuthenticatePassword(context.Background(), changed, "password-123", true); err != nil || found.ID != u.ID {
		t.Fatalf("map 更新未同步摘要: %v", err)
	}
	var n int64
	if err := phoneLookup(svc.db.Model(&model.User{}), phone).Count(&n).Error; err != nil || n != 0 {
		t.Fatal("旧号码摘要仍生效")
	}
	protection, err := model.PhoneProtectionFor(svc.db)
	if err != nil {
		t.Fatal(err)
	}
	wrong, _ := model.NewPhoneProtection(bytes.Repeat([]byte{8}, 32))
	svc.db.Config.Plugins[protection.Name()] = wrong
	if err := svc.db.First(&model.User{}, u.ID).Error; err == nil {
		t.Fatal("错误密钥读取成功")
	}
	svc.db.Config.Plugins[protection.Name()] = protection
	delete(svc.db.Config.Plugins, protection.Name())
	if err := svc.db.Create(&duplicate).Error; err == nil {
		t.Fatal("未配置密钥仍允许写号码")
	}
	svc.db.Config.Plugins[protection.Name()] = protection
}
