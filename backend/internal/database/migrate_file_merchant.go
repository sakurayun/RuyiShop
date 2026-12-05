package database

import (
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

// migrateFileMerchant 给已有的店铺交付文件回填 files.merchant_id（S6，access-control C4）。
//
// 新上传的文件在上传时就记下所属店铺；这里处理加列之前的旧文件。依据是商品里对文件的引用：
// 附件 URL、交付表单附件（按表单主体所在商品）、应用制品、Deck 插件包。
// 只在没有歧义时绑定，宁可留空（留空的旧文件按原来的规则读取，引用和投递时再按上传者核对）：
//   - 文件只被一家店的商品引用；
//   - 上传者不是「只属于别家店」：匿名、是这家店的成员，或当前不属于任何店铺（已离开的成员、超管）。
//     上传者只是别家店的成员时，说明这个引用可能是越权挂上去的别家店文件，不绑定。
//
// 被多家店引用的、上传者属于别家店的、没有任何商品引用的都保持为空。只记数量日志。
// 幂等：marker file.merchant_backfilled_at 存在即跳过；UPDATE 只改 merchant_id 仍为空的行。
const fileMerchantMarkerKey = "file.merchant_backfilled_at"

// fileMerchantRefsSQL 店铺交付文件被哪些店铺的商品引用（file_id, merchant_id 去重）。
const fileMerchantRefsSQL = `
SELECT DISTINCT r.file_id, r.merchant_id FROM (
	SELECT f.id AS file_id, p.merchant_id
	  FROM product_attachments pa
	  JOIN products p ON p.id = pa.product_id
	  JOIN files f ON f.public_id = substring(pa.url from '/api/v1/files/([0-9A-Za-z]{32})')
	UNION ALL
	SELECT a.file_id, p.merchant_id
	  FROM product_app_assets a JOIN products p ON p.id = a.product_id
	UNION ALL
	SELECT d.file_id, p.merchant_id
	  FROM product_deck_plugin_releases d JOIN products p ON p.id = d.product_id
	UNION ALL
	SELECT f.id, p.merchant_id
	  FROM form_attachments fa
	  JOIN form_schemas fs ON fs.id = fa.schema_id
	  JOIN product_attachments pa ON pa.id = fa.attachment_id
	  JOIN files f ON f.public_id = substring(pa.url from '/api/v1/files/([0-9A-Za-z]{32})')
	  LEFT JOIN skus sk ON fs.subject_type = 'sku' AND sk.id = fs.subject_id
	  LEFT JOIN product_addon_options o ON fs.subject_type = 'addon_option' AND o.id = fs.subject_id
	  LEFT JOIN product_addons ad ON ad.id = o.addon_id
	  JOIN products p ON p.id = COALESCE(sk.product_id, ad.product_id)
) r
JOIN files ff ON ff.id = r.file_id
WHERE ff.merchant_id IS NULL AND ff.scene_code IN ?`

func migrateFileMerchant(db *gorm.DB) error {
	var count int64
	if err := db.Table("system_settings").Where("key = ?", fileMerchantMarkerKey).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	rep, err := backfillFileMerchant(db)
	if err != nil {
		return err
	}
	val := `"` + time.Now().UTC().Format(time.RFC3339) + `"`
	if err := db.Exec(
		`INSERT INTO system_settings (created_at, updated_at, key, value, description, updated_by)
		 VALUES (NOW(), NOW(), ?, ?::jsonb, ?, 0)
		 ON CONFLICT (key) DO NOTHING`,
		fileMerchantMarkerKey, val,
		"店铺交付文件按商品引用回填所属店铺（files.merchant_id）完成时间；存在即跳过",
	).Error; err != nil {
		return err
	}
	logger.L.Info("file merchant backfill",
		"referenced", rep.Referenced, "bound", rep.Bound, "ambiguous", rep.Ambiguous, "foreign_uploader", rep.ForeignUploader)
	return nil
}

// fileMerchantReport 回填结果（只有数量）。
type fileMerchantReport struct {
	Referenced      int // 被商品引用、尚未绑定店铺的店铺交付文件
	Bound           int // 已绑定
	Ambiguous       int // 被多家店引用，留空
	ForeignUploader int // 上传者只属于别家店，留空
}

func backfillFileMerchant(db *gorm.DB) (fileMerchantReport, error) {
	var rep fileMerchantReport
	type refRow struct {
		FileID     uint
		MerchantID uint
	}
	var refs []refRow
	if err := db.Raw(fileMerchantRefsSQL, service.MerchantFileSceneCodes()).Scan(&refs).Error; err != nil {
		return rep, err
	}
	merchantsOf := map[uint]map[uint]struct{}{}
	for _, r := range refs {
		set := merchantsOf[r.FileID]
		if set == nil {
			set = map[uint]struct{}{}
			merchantsOf[r.FileID] = set
		}
		set[r.MerchantID] = struct{}{}
	}
	rep.Referenced = len(merchantsOf)
	if rep.Referenced == 0 {
		return rep, nil
	}

	candidates := map[uint]uint{} // file → merchant（只被一家店引用的）
	ids := make([]uint, 0, len(merchantsOf))
	for fid, set := range merchantsOf {
		if len(set) != 1 {
			rep.Ambiguous++
			continue
		}
		for mid := range set {
			if mid == 0 {
				rep.Ambiguous++
				continue
			}
			candidates[fid] = mid
			ids = append(ids, fid)
		}
	}

	// 上传者当前的店铺成员关系。
	owners := map[uint]uint{}
	membership := map[uint]map[uint]struct{}{}
	const batch = 500
	for start := 0; start < len(ids); start += batch {
		end := start + batch
		if end > len(ids) {
			end = len(ids)
		}
		var rows []struct {
			ID      uint
			OwnerID uint
		}
		if err := db.Table("files").Select("id, owner_id").Where("id IN ?", ids[start:end]).Scan(&rows).Error; err != nil {
			return rep, err
		}
		users := make([]uint, 0, len(rows))
		for _, r := range rows {
			owners[r.ID] = r.OwnerID
			if r.OwnerID != 0 {
				users = append(users, r.OwnerID)
			}
		}
		if len(users) == 0 {
			continue
		}
		var mm []struct {
			UserID     uint
			MerchantID uint
		}
		if err := db.Table("merchant_members").Select("user_id, merchant_id").Where("user_id IN ?", users).Scan(&mm).Error; err != nil {
			return rep, err
		}
		for _, m := range mm {
			set := membership[m.UserID]
			if set == nil {
				set = map[uint]struct{}{}
				membership[m.UserID] = set
			}
			set[m.MerchantID] = struct{}{}
		}
	}

	byMerchant := map[uint][]uint{}
	for fid, mid := range candidates {
		owner := owners[fid]
		if shops := membership[owner]; owner != 0 && len(shops) > 0 {
			if _, ok := shops[mid]; !ok {
				rep.ForeignUploader++
				continue
			}
		}
		byMerchant[mid] = append(byMerchant[mid], fid)
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		for mid, fids := range byMerchant {
			for start := 0; start < len(fids); start += batch {
				end := start + batch
				if end > len(fids) {
					end = len(fids)
				}
				res := tx.Exec(`UPDATE files SET merchant_id = ? WHERE id IN ? AND merchant_id IS NULL`, mid, fids[start:end])
				if res.Error != nil {
					return res.Error
				}
				rep.Bound += int(res.RowsAffected)
			}
		}
		return nil
	})
	return rep, err
}
