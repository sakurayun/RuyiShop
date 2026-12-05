package model

type File struct {
	Base
	// PublicID 32 位不可枚举随机 token（base62），对外唯一引用键，取代自增 id 防顺序遍历。
	// 不写 not null：AutoMigrate 在已有数据表上加非空列会失败；由迁移回填后再 SET NOT NULL。
	PublicID  string `gorm:"size:32;uniqueIndex" json:"public_id"`
	SceneCode string `gorm:"size:64;index;not null" json:"scene_code"`
	// StorageKey 由 uniqueIndex 改普通 index：内容去重时多行可共享同一 blob（同 sha256+size）。
	StorageKey string `gorm:"size:512;index;not null" json:"-"`
	Filename   string `gorm:"size:255;not null" json:"filename"`
	Mime       string `gorm:"size:128;not null" json:"mime"`
	Size       int64  `gorm:"not null" json:"size"`
	SHA256     string `gorm:"size:64;index" json:"sha256"`
	// SHA256Verified StorageKey 背后的字节确实是这个 SHA256：服务端算过（本机写入、回读、复制前已校验的补丁文件），
	// 或存储按整对象校验值确认过。只有已确认的行之间才按 (sha256, size) 共用对象（去重 / 存量去重，NV-22）。
	// 旧行由启动迁移按来源标记，单次 PUT 直传写入的对象（当时没回读）保持 false。
	SHA256Verified bool   `gorm:"column:sha256_verified;not null;default:false" json:"-"`
	OwnerID        uint   `gorm:"index" json:"owner_id"`
	OwnerType      string `gorm:"size:64" json:"owner_type"`
	// MerchantID 店铺交付文件（mall-attachment / mall-application / mall-virtual-gift / mall-deck-plugin）
	// 上传时归属的店铺。空 = 未绑定：旧文件（启动迁移按商品引用回填，有歧义的留空）、超管未选店铺时上传、
	// 以及不属于店铺交付的场景。读取（role 场景）、商品引用、删除都按它判定（access-control C4）。
	MerchantID *uint `gorm:"index" json:"merchant_id,omitempty"`
	// Width / Height 仅对图片有意义（上传时 image.DecodeConfig 读出，0 表示未知）。
	// 用途：前端按容器宽度 × Height/Width 预留占位高度，避免图片加载完成时大幅 reflow。
	Width  int `gorm:"not null;default:0" json:"width"`
	Height int `gorm:"not null;default:0" json:"height"`

	// URL 计算字段（不入库）：对外即时引用地址 /api/v1/files/{public_id}。
	// 由 service 层在 Get/List/Meta/Upload 填充，前端直接用，无需从数值 id 拼接。
	URL string `gorm:"-" json:"url,omitempty"`
}
