package database

import (
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// migrateFileSHA256Verified 给加列之前的文件标记 files.sha256_verified（NV-22）。
//
// FileService.commit 把 (sha256, size) 当作跨用户、跨店铺的内容身份去重；现在只在两边的哈希都确认过时才共用对象。
// 旧行的哈希来源：
//   - 本机写入（POST /files、各种内部写入）：边写边算，确认过；
//   - 分片直传：completeStaged 复制时由存储重算，或回读计算，确认过；
//   - 补丁文件登记成安装包（CopyObjectAsFile）：组装 / 合并时算过，确认过；
//   - 单次 PUT 直传（storage_uploads.mode = single）：记的是客户端声明的值。存储不校验签名里的校验和、
//     也不返回整对象校验值时没人核对过；当时存储有没有校验现在无从得知，按未确认处理。
//
// 判定按对象 key：storage_key 是某次单次 PUT 直传写入的对象时保持 false——不论这一行是不是那次上传本身
// （去重和存量去重会让别的行也指向它）；其余有哈希的行标记为 true。直传会话行不会被删除，判定依据一直在。
// 幂等：marker file.sha256_verified_at 存在即跳过；只把 false 改成 true。
const fileSHA256VerifiedMarkerKey = "file.sha256_verified_at"

func migrateFileSHA256Verified(db *gorm.DB) error {
	var count int64
	if err := db.Table("system_settings").Where("key = ?", fileSHA256VerifiedMarkerKey).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	verified, err := markFileSHA256Verified(db)
	if err != nil {
		return err
	}
	var unverified int64
	if err := db.Model(&model.File{}).Where("NOT sha256_verified").Count(&unverified).Error; err != nil {
		return err
	}
	val := `"` + time.Now().UTC().Format(time.RFC3339) + `"`
	if err := db.Exec(
		`INSERT INTO system_settings (created_at, updated_at, key, value, description, updated_by)
		 VALUES (NOW(), NOW(), ?, ?::jsonb, ?, 0)
		 ON CONFLICT (key) DO NOTHING`,
		fileSHA256VerifiedMarkerKey, val,
		"按来源标记文件哈希是否确认过（files.sha256_verified，单次 PUT 直传写入的对象保持未确认）完成时间；存在即跳过",
	).Error; err != nil {
		return err
	}
	logger.L.Info("file sha256 verified backfill", "verified", verified, "unverified", unverified)
	return nil
}

// markFileSHA256Verified 把哈希来源可信的旧行标记为已确认，返回改动行数。
func markFileSHA256Verified(db *gorm.DB) (int64, error) {
	res := db.Exec(`
UPDATE files f SET sha256_verified = true
 WHERE NOT f.sha256_verified
   AND f.sha256 <> ''
   AND NOT EXISTS (
	SELECT 1 FROM storage_uploads su
	 WHERE su.mode = ? AND su.object_key = f.storage_key)`, model.UploadModeSingle)
	return res.RowsAffected, res.Error
}
