package database

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/config"
	applog "github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/secretbox"
	"github.com/pointshop/backend/internal/service"
)

// newRotationTestDB 在 POSTGRES_TEST_DSN 指向的实例上建一个临时库（只建 system_settings 表），测试结束删除。
func newRotationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	kv := map[string]string{}
	for _, part := range strings.Fields(dsn) {
		if k, v, ok := strings.Cut(part, "="); ok {
			kv[k] = v
		}
	}
	port, _ := strconv.Atoi(kv["port"])
	applog.Init("test")
	silent := &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)}
	admin, err := gorm.Open(postgres.Open(dsn), silent)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("jwt_rotate_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	d := config.Database{Host: kv["host"], Port: port, User: kv["user"], Password: kv["password"],
		DBName: name, SSLMode: kv["sslmode"], Timezone: "Asia/Shanghai"}
	db, err := gorm.Open(postgres.Open(d.DSN()), silent)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeDB(db)
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		closeDB(admin)
	})
	if err := db.AutoMigrate(&model.SystemSetting{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// clearRotationEnv 去掉会影响配置来源的环境变量（尤其 JWT_SECRET / APP_ENV）。
func clearRotationEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"DATABASE_URL", "POSTGRES_URI", "REDIS_URL", "REDIS_URI", "APP_ENV", "JWT_SECRET",
		"DATABASE_PASSWORD", "REDIS_PASSWORD", "POINTSHOP_CONFIG"} {
		t.Setenv(k, "")
	}
}

// writeReleaseTemplateConfig 把发布模板原样写成 dir/config.yaml（旧发布包的形态：jwt.secret 是公开占位值）。
func writeReleaseTemplateConfig(t *testing.T, dir string) (string, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(config.TemplateJWTSecretPlaceholder)) {
		t.Fatal("config.example.yaml no longer carries the template placeholder")
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, raw
}

func rotRandHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func keyFor(secret string) []byte {
	return (&config.Config{JWT: config.JWT{Secret: secret}}).SettingsSecret()
}

func mustSeal(t *testing.T, key []byte, plain, aad string) string {
	t.Helper()
	s, err := secretbox.Seal(key, plain, aad)
	if err != nil || s == "" {
		t.Fatalf("seal: %v", err)
	}
	return s
}

func putSetting(t *testing.T, db *gorm.DB, key string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SystemSetting{Key: key, Value: string(raw)}).Error; err != nil {
		t.Fatal(err)
	}
}

func settingValues(t *testing.T, db *gorm.DB) map[string]string {
	t.Helper()
	var rows []model.SystemSetting
	if err := db.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		out[r.Key] = r.Value
	}
	return out
}

func storedJSON(t *testing.T, db *gorm.DB, key string, out any) {
	t.Helper()
	var row model.SystemSetting
	if err := db.Where("key = ?", key).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(row.Value), out); err != nil {
		t.Fatal(err)
	}
}

// NV-03 追加：发布模板原样当 config.yaml 用，后台已经用占位值派生的 key 加密保存过短信 / 存储密钥。
// 启动时自动轮换：配置文件换成新的强密钥（其余字节不变）且留有备份；加密设置用新 key 能解开、明文不变；
// 其他 key 加密的字段与不含密文的设置原样保留；prod 校验通过。
func TestRotatePlaceholderJWTSecretResealsSettings(t *testing.T) {
	db := newRotationTestDB(t)
	clearRotationEnv(t)
	ctx := context.Background()
	path, orig := writeReleaseTemplateConfig(t, t.TempDir())

	oldKey := keyFor(config.TemplateJWTSecretPlaceholder)
	smsPlain, captchaPlain, s3Plain := rotRandHex(t, 20), rotRandHex(t, 20), rotRandHex(t, 20)
	sms := service.AuthSMSSettings{PhoneLoginEnabled: true, AccessKeyID: "test-access-key-id", SignName: "测试签名",
		Region: "cn-hangzhou", AccessKeySecret: mustSeal(t, oldKey, smsPlain, service.SettingKeyAuthSMS)}
	sms.Captcha = service.AuthCaptchaSettings{Enabled: true, Region: "cn", AccessKeyID: "test-captcha-id",
		AccessKeySecret: mustSeal(t, oldKey, captchaPlain, service.SettingKeyAuthSMS)}
	putSetting(t, db, service.SettingKeyAuthSMS, sms)

	// 2^53+1：经 float64 往返会变成 2^53，用来确认重新封装时数字按原文保留。
	const bigInt = int64(1)<<53 + 1
	var st service.StorageSettings
	st.S3 = service.StorageS3Settings{Enabled: true, Region: "ap-east-1", Bucket: "test-bucket", AccessKeyID: "test-s3-id",
		SecretAccessKey: mustSeal(t, oldKey, s3Plain, model.SettingKeyStorage)}
	st.Defaults.SinglePutMax = bigInt
	putSetting(t, db, model.SettingKeyStorage, st)

	// 别的 key 加密的字段：新旧 key 都解不开，原样保留（只告警）。
	foreignKey := make([]byte, 32)
	if _, err := rand.Read(foreignKey); err != nil {
		t.Fatal(err)
	}
	putSetting(t, db, "custom.sealed", map[string]any{"token": mustSeal(t, foreignKey, rotRandHex(t, 16), "custom.sealed")})
	putSetting(t, db, "appearance.theme", map[string]any{"primary": "#e10e14"})
	before := settingValues(t, db)

	cfg, rot, err := config.LoadForStartup(path)
	if err != nil || rot == nil {
		t.Fatalf("expected a rotation plan for the template placeholder, got rot=%v err=%v", rot != nil, err)
	}
	if err := RotatePlaceholderJWTSecret(ctx, db, rot); err != nil {
		t.Fatal(err)
	}

	// 配置文件：新的强密钥，其余逐字节不变；备份是原文件；旁路文件已删除。
	newSecret := cfg.JWT.Secret
	if newSecret == config.TemplateJWTSecretPlaceholder || len(newSecret) != 96 {
		t.Fatalf("expected a fresh 48-byte hex secret, got length %d", len(newSecret))
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bytes.Replace(orig, []byte(config.TemplateJWTSecretPlaceholder), []byte(newSecret), 1)) {
		t.Fatal("config.yaml must differ from the original only in the jwt.secret value")
	}
	backups, _ := filepath.Glob(path + ".bak-*")
	if len(backups) != 1 {
		t.Fatalf("expected exactly one backup, found %d", len(backups))
	}
	if b, _ := os.ReadFile(backups[0]); !bytes.Equal(b, orig) {
		t.Fatal("backup must hold the original config")
	}
	if m, _ := filepath.Glob(path + ".jwt-rotation"); len(m) != 0 {
		t.Fatal("sidecar must be removed after a successful rotation")
	}
	reloaded, err := config.Load(path)
	if err != nil {
		t.Fatalf("rotated config must pass prod validation: %v", err)
	}
	if reloaded.IsDev() || reloaded.JWT.Secret != newSecret {
		t.Fatal("reloaded config must be prod with the rotated secret")
	}

	// 用新密钥经真实服务读取：明文不变；旧 key 再也解不开。
	newKey := reloaded.SettingsSecret()
	smsSvc := service.NewSMSSettings(service.NewSettingService(db), config.Dypns{})
	smsSvc.SetSecretKey(newKey)
	loaded, err := smsSvc.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.AccessKeySecret != smsPlain || loaded.Captcha.AccessKeySecret != captchaPlain {
		t.Fatal("SMS secrets must decrypt with the new key to the original plaintext")
	}
	if loaded.AccessKeyID != "test-access-key-id" || loaded.SignName != "测试签名" || !loaded.Captcha.Enabled {
		t.Fatal("non-secret SMS fields must be preserved")
	}
	var storedSMS service.AuthSMSSettings
	storedJSON(t, db, service.SettingKeyAuthSMS, &storedSMS)
	if _, err := secretbox.Open(oldKey, storedSMS.AccessKeySecret, service.SettingKeyAuthSMS); err == nil {
		t.Fatal("the placeholder-derived key must no longer open the SMS secret")
	}
	var storedStorage service.StorageSettings
	storedJSON(t, db, model.SettingKeyStorage, &storedStorage)
	if p, err := secretbox.Open(newKey, storedStorage.S3.SecretAccessKey, model.SettingKeyStorage); err != nil || p != s3Plain {
		t.Fatalf("S3 secret must decrypt with the new key: %v", err)
	}
	if storedStorage.Defaults.SinglePutMax != bigInt || storedStorage.S3.Bucket != "test-bucket" {
		t.Fatal("non-secret storage fields (including large integers) must be preserved exactly")
	}
	after := settingValues(t, db)
	for _, k := range []string{"custom.sealed", "appearance.theme"} {
		if after[k] != before[k] {
			t.Errorf("%s must stay unchanged", k)
		}
	}
}

// 恢复：事务已提交（数据库改用新 key），写回配置文件时 rename 失败 → 拒绝启动，配置文件仍是占位值、旁路文件保留。
// 下次启动复用旁路文件里的新密钥：已迁移的字段用新 key 能解开、保持不变，配置写回后正常启动，明文不丢。
func TestRotatePlaceholderJWTSecretRecoversAfterFailedConfigWrite(t *testing.T) {
	db := newRotationTestDB(t)
	clearRotationEnv(t)
	ctx := context.Background()
	dir := t.TempDir()
	path, orig := writeReleaseTemplateConfig(t, dir)

	oldKey := keyFor(config.TemplateJWTSecretPlaceholder)
	plain := rotRandHex(t, 20)
	putSetting(t, db, service.SettingKeyAuthSMS, service.AuthSMSSettings{AccessKeyID: "test-access-key-id",
		AccessKeySecret: mustSeal(t, oldKey, plain, service.SettingKeyAuthSMS)})

	// 第一次启动：事务提交后把 config.yaml 换成一个非空目录，让「临时文件 rename 覆盖原文件」这一步真实失败。
	_, rot, err := config.LoadForStartup(path)
	if err != nil || rot == nil {
		t.Fatalf("expected a rotation plan, got rot=%v err=%v", rot != nil, err)
	}
	moved := path + ".moved"
	_, err = rot.Rotate(func(oldKey, newKey []byte) error {
		if _, err := ResealSettingSecrets(ctx, db, oldKey, newKey); err != nil {
			return err
		}
		if err := os.Rename(path, moved); err != nil {
			return err
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(path, "keep"), []byte("x"), 0o600)
	})
	if err == nil || !strings.Contains(err.Error(), "写回") {
		t.Fatalf("expected refusal after the config rename failed, got %v", err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, path); err != nil {
		t.Fatal(err)
	}
	if tmp, _ := filepath.Glob(filepath.Join(dir, ".config.yaml.tmp-*")); len(tmp) != 0 {
		t.Fatal("failed rename must not leave temp files behind")
	}

	// 中断后的状态：配置文件仍是占位值；数据库已是旁路文件里那把新 key。
	if got, _ := os.ReadFile(path); !bytes.Equal(got, orig) {
		t.Fatal("config.yaml must still be the original")
	}
	pendingRaw, err := os.ReadFile(path + ".jwt-rotation")
	if err != nil {
		t.Fatalf("sidecar must survive the failed config write: %v", err)
	}
	pending := strings.TrimSpace(string(pendingRaw))
	var mid service.AuthSMSSettings
	storedJSON(t, db, service.SettingKeyAuthSMS, &mid)
	if _, err := secretbox.Open(oldKey, mid.AccessKeySecret, service.SettingKeyAuthSMS); err == nil {
		t.Fatal("transaction should have committed with the new key")
	}
	if p, err := secretbox.Open(keyFor(pending), mid.AccessKeySecret, service.SettingKeyAuthSMS); err != nil || p != plain {
		t.Fatalf("committed value must open with the pending key: %v", err)
	}
	// 重试时已迁移的字段按「已是新 key」识别，不改写、也不当作解不开而告警。
	if stats, err := ResealSettingSecrets(ctx, db, oldKey, keyFor(pending)); err != nil ||
		stats.AlreadyRotated != 1 || stats.Skipped != 0 || stats.Resealed != 0 || stats.Rows != 0 {
		t.Fatalf("retry must classify the migrated field as already rotated: %+v err=%v", stats, err)
	}

	// 第二次启动：接着完成轮换。
	cfg, rot2, err := config.LoadForStartup(path)
	if err != nil || rot2 == nil {
		t.Fatalf("second start must resume the rotation, got rot=%v err=%v", rot2 != nil, err)
	}
	if err := RotatePlaceholderJWTSecret(ctx, db, rot2); err != nil {
		t.Fatal(err)
	}
	if cfg.JWT.Secret != pending {
		t.Fatal("resumed rotation must reuse the pending secret, not generate another one")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, bytes.Replace(orig, []byte(config.TemplateJWTSecretPlaceholder), []byte(pending), 1)) {
		t.Fatal("config.yaml must now carry the pending secret")
	}
	if m, _ := filepath.Glob(path + ".jwt-rotation"); len(m) != 0 {
		t.Fatal("sidecar must be removed once the rotation completes")
	}
	smsSvc := service.NewSMSSettings(service.NewSettingService(db), config.Dypns{})
	smsSvc.SetSecretKey(cfg.SettingsSecret())
	loaded, err := smsSvc.Load(ctx)
	if err != nil || loaded.AccessKeySecret != plain {
		t.Fatalf("SMS secret must survive the interrupted rotation: %v", err)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatalf("rotated config must pass prod validation: %v", err)
	}
}

// 同一份配置同时启动两个进程：两边都读到了占位值。没有锁时两边各生成一个新密钥，后提交的一方解不开前一方迁移过的
// 字段，配置文件最后可能写成另一把，加密设置就丢了。有锁：后到的一方等前一方完成，发现配置已变，拒绝启动；明文不丢。
func TestRotatePlaceholderJWTSecretSerializesConcurrentStarts(t *testing.T) {
	db := newRotationTestDB(t)
	clearRotationEnv(t)
	ctx := context.Background()
	path, orig := writeReleaseTemplateConfig(t, t.TempDir())

	oldKey := keyFor(config.TemplateJWTSecretPlaceholder)
	plain := rotRandHex(t, 20)
	putSetting(t, db, service.SettingKeyAuthSMS, service.AuthSMSSettings{AccessKeyID: "test-access-key-id",
		AccessKeySecret: mustSeal(t, oldKey, plain, service.SettingKeyAuthSMS)})

	cfgA, rotA, err := config.LoadForStartup(path)
	if err != nil || rotA == nil {
		t.Fatalf("expected a rotation plan, got rot=%v err=%v", rotA != nil, err)
	}
	_, rotB, err := config.LoadForStartup(path)
	if err != nil || rotB == nil {
		t.Fatalf("expected a rotation plan, got rot=%v err=%v", rotB != nil, err)
	}

	// A 持锁轮换期间，B 必须等着，什么都不能动。
	unlock, err := lockJWTRotation(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- RotatePlaceholderJWTSecret(ctx, db, rotB) }()
	time.Sleep(700 * time.Millisecond)
	select {
	case err := <-done:
		unlock()
		t.Fatalf("second process must wait for the rotation lock, returned %v", err)
	default:
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, orig) {
		t.Fatal("waiting process must not touch config.yaml")
	}
	if _, err := os.Stat(path + ".jwt-rotation"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("waiting process must not write a sidecar")
	}
	if _, err := rotA.Rotate(func(o, n []byte) error {
		_, err := ResealSettingSecrets(ctx, db, o, n)
		return err
	}); err != nil {
		unlock()
		t.Fatal(err)
	}
	unlock()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "被改动") {
			t.Fatalf("second process must refuse after the first one rotated, got %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("second process never acquired the rotation lock")
	}

	reloaded, err := config.Load(path)
	if err != nil || reloaded.JWT.Secret != cfgA.JWT.Secret {
		t.Fatalf("config must carry the first process's secret: %v", err)
	}
	smsSvc := service.NewSMSSettings(service.NewSettingService(db), config.Dypns{})
	smsSvc.SetSecretKey(reloaded.SettingsSecret())
	if loaded, err := smsSvc.Load(ctx); err != nil || loaded.AccessKeySecret != plain {
		t.Fatalf("SMS secret must survive concurrent starts: %v", err)
	}
	// 被拒绝的进程重启后正常加载，不再轮换。
	if _, rot, err := config.LoadForStartup(path); err != nil || rot != nil {
		t.Fatalf("restart must load the rotated config without another rotation: rot=%v err=%v", rot != nil, err)
	}
}
