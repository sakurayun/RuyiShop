package model

// ProductDeckPluginRelease 商品上的一份带版本的 VtubeDeck 插件包。
// 文件走 mall-deck-plugin 场景，不写入 product_attachments。
type ProductDeckPluginRelease struct {
	Base
	ProductID        uint   `gorm:"not null;uniqueIndex:uk_deck_plugin_product_version,priority:1;index" json:"product_id"`
	PluginID         string `gorm:"size:120;not null;index" json:"plugin_id"`
	PluginIDMD5      string `gorm:"size:32;not null;index" json:"plugin_id_md5"`
	Version          string `gorm:"size:32;not null;uniqueIndex:uk_deck_plugin_product_version,priority:2" json:"version"`
	FileID           uint   `gorm:"not null;index" json:"file_id"`
	FileMD5          string `gorm:"size:32;not null;index" json:"file_md5"`
	FileSHA256       string `gorm:"size:64" json:"file_sha256"`
	Signature        string `gorm:"size:64;not null" json:"signature"`
	IsLatest         bool   `gorm:"not null;default:false;index" json:"is_latest"`
	OriginalFilename string `gorm:"size:255" json:"original_filename"`
	// ReadmeMD 上传时从包内 readme.md 快照。公开更新列表只展示对应版本分段；
	// 版本标题之前的介绍在摘要/详情为空时回填到商品 brief / detail_md。
	ReadmeMD string `gorm:"type:text" json:"readme_md"`
}
