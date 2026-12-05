package service

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// NV-22：单次 PUT 直传完成时，什么情况下可以信任存储在 HEAD 里报的整对象 SHA-256、不再回读。
//
// 客户端声明的 SHA-256 会成为跨用户去重的内容身份，必须是这份字节真实的值。签名 PUT 带着 x-amz-checksum-sha256，
// AWS S3 按它校验正文、不一致就拒绝；兼容存储不一定校验，有的还把客户端带来的值原样存下、在 HEAD 里返回
// （gofakes3 就是这样），只看 HEAD 与「存储确认过」无法区分。所以：
//   - 「测试连接」的「写入校验 SHA-256」一项故意给错 SHA-256，分别走服务端 SDK 写入与网页直传用的预签名单次 PUT，
//     两条都被存储拒绝才算「会校验」。结论连同 S3 后端指纹（storage.S3Storage.Fingerprint：Endpoint、区域、桶、
//     路径风格、根前缀、Access Key ID 等非密钥设置的哈希，不含 Secret）与时间记到 system_settings 的
//     storage.checksum_probe（只保留最近一次测试）。
//   - 完成单次 PUT 时：当前 S3 后端的指纹与记录一致、结论是「会校验」，且 HEAD 报的值等于声明值 → 信任，不回读；
//     其余情况（没测过、测出来不校验或测试出错、设置改过、HEAD 没报或报的不一致）一律回读计算后比较。

// 每条写入路径的测试结果。
const (
	probeRejected = "rejected" // 存储按校验值拒绝了错误内容
	probeAccepted = "accepted" // 存储收下了与声明不符的内容
	probeError    = "error"    // 出错，无法判断
)

// storageChecksumProbe 落库的测试结论（不含密钥）。
type storageChecksumProbe struct {
	Fingerprint  string    `json:"fingerprint"`
	Enforcing    bool      `json:"enforcing"`
	ServerPut    string    `json:"server_put"`
	PresignedPut string    `json:"presigned_put"`
	TestedAt     time.Time `json:"tested_at"`
}

// 后台显示的状态。
const (
	ChecksumTrustInactive     = "inactive"      // S3 没有生效
	ChecksumTrustUntested     = "untested"      // 没有测过
	ChecksumTrustStale        = "stale"         // 最近一次测的是另一组 S3 设置（之后改过设置，或测的是没保存的设置）
	ChecksumTrustEnforcing    = "enforcing"     // 当前设置测过：存储会校验，单次直传完成时不回读
	ChecksumTrustNotEnforcing = "not_enforcing" // 当前设置测过：存储不校验（或测试出错），单次直传完成时回读
)

// StorageChecksumTrust 当前生效的 S3 后端能不能信任存储的 SHA-256 校验（后台存储设置页显示）。
type StorageChecksumTrust struct {
	State    string     `json:"state"`
	TestedAt *time.Time `json:"tested_at,omitempty"`
}

// loadChecksumProbe 直接读库（不走设置缓存：多实例部署时别的实例刚测过 / 刚改过也立刻生效）。
func loadChecksumProbe(ctx context.Context, db *gorm.DB) (storageChecksumProbe, bool, error) {
	var rows []model.SystemSetting
	if err := db.WithContext(ctx).Where("key = ?", model.SettingKeyStorageChecksumProbe).Limit(1).Find(&rows).Error; err != nil {
		return storageChecksumProbe{}, false, err
	}
	if len(rows) == 0 || rows[0].Value == "" {
		return storageChecksumProbe{}, false, nil
	}
	var p storageChecksumProbe
	if err := json.Unmarshal([]byte(rows[0].Value), &p); err != nil {
		return storageChecksumProbe{}, false, err
	}
	return p, true, nil
}

// checksumTrustOf 记录对当前后端意味着什么。
func checksumTrustOf(p storageChecksumProbe, found bool, backend *storage.S3Storage) StorageChecksumTrust {
	switch {
	case backend == nil:
		return StorageChecksumTrust{State: ChecksumTrustInactive}
	case !found:
		return StorageChecksumTrust{State: ChecksumTrustUntested}
	case p.Fingerprint == "" || p.Fingerprint != backend.Fingerprint():
		return StorageChecksumTrust{State: ChecksumTrustStale}
	}
	at := p.TestedAt
	if p.Enforcing {
		return StorageChecksumTrust{State: ChecksumTrustEnforcing, TestedAt: &at}
	}
	return StorageChecksumTrust{State: ChecksumTrustNotEnforcing, TestedAt: &at}
}

// storeEnforcesChecksum 当前 S3 后端经连接测试确认会校验 SHA-256（指纹一致）。读不到记录、出错都按「没确认」。
func storeEnforcesChecksum(ctx context.Context, db *gorm.DB, backend *storage.S3Storage) bool {
	if backend == nil {
		return false
	}
	p, found, err := loadChecksumProbe(ctx, db)
	if err != nil {
		logger.L.Warn("storage: read checksum probe", "err", err)
		return false
	}
	return checksumTrustOf(p, found, backend).State == ChecksumTrustEnforcing
}

// ChecksumTrust 当前生效的 S3 后端的校验信任状态（后台显示）。
func (s *StorageSettingsService) ChecksumTrust(ctx context.Context) StorageChecksumTrust {
	var backend *storage.S3Storage
	if s.mux != nil {
		backend = s.mux.S3()
	}
	if backend == nil {
		return StorageChecksumTrust{State: ChecksumTrustInactive}
	}
	p, found, err := loadChecksumProbe(ctx, s.settings.db)
	if err != nil {
		logger.L.Warn("storage: read checksum probe", "err", err)
		return StorageChecksumTrust{State: ChecksumTrustUntested}
	}
	return checksumTrustOf(p, found, backend)
}

// recordChecksumProbe 记下这次测试的结论（覆盖上一次）。
func (s *StorageSettingsService) recordChecksumProbe(ctx context.Context, p storageChecksumProbe, operator uint) error {
	return s.settings.Set(context.WithoutCancel(ctx), model.SettingKeyStorageChecksumProbe, p, operator,
		"存储是否校验 SHA-256（测试连接写入；按 S3 设置指纹判断是否仍适用，不含密钥）")
}
