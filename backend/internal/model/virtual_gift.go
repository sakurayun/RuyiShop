package model

import "time"

// 虚拟礼物·一次性加密包模型。
//
// 设计要点（与设计文档保持一致）：
//   - 用户每次发起"打包下载"都生成一个 VirtualGiftJob；密钥仅在 Status 接口首次
//     成为 ready 时返回一次，**仅 sha256 入库以做审计**，明文密钥从不落库。
//   - 处理过程中按附件零散写入 VirtualGiftFile（含水印产物 sha256），便于事后追溯
//     某次泄漏来自哪份订单 / 哪次下载。
//   - DownloadToken 与 buyer 强绑定，一次性消费，消费后立即异步删除 archive。
//   - ExpiresAt：未在期限内下载 → cleaner 删除归档并把状态改为 expired。

const (
	VirtualGiftStateQueued     = "queued"
	VirtualGiftStateProcessing = "processing"
	VirtualGiftStateReady      = "ready"
	VirtualGiftStateDownloaded = "downloaded"
	VirtualGiftStateFailed     = "failed"
	VirtualGiftStateExpired    = "expired"
)

// VirtualGiftJob 单次"打包下载"任务。
type VirtualGiftJob struct {
	Base
	OrderID        uint   `gorm:"not null;index" json:"order_id"`
	OrderCode      string `gorm:"size:32;not null;index" json:"order_code"`
	UserID         uint   `gorm:"not null;index" json:"user_id"`
	State          string `gorm:"size:20;not null;default:queued;index" json:"state"`
	ErrorMessage   string `gorm:"size:500" json:"error_message,omitempty"`
	TotalFiles     int    `gorm:"default:0" json:"total_files"`
	ProcessedFiles int    `gorm:"default:0" json:"processed_files"`
	// 仅在 processing 阶段非空：当前正在加密 / 嵌水印的附件文件名（截断到 ≤ 300 字节）
	CurrentFile     string `gorm:"size:300" json:"current_file,omitempty"`
	ArchiveFilename string `gorm:"size:200" json:"archive_filename,omitempty"`
	ArchivePath     string `gorm:"size:500" json:"-"`
	ArchiveSHA256   string `gorm:"size:64" json:"archive_sha256,omitempty"`
	ArchiveSize     int64  `gorm:"default:0" json:"archive_size"`
	// 仅密钥的 sha256 入库；明文密钥从不落库。
	KeySHA256 string `gorm:"size:64;index" json:"-"`
	// 一次性下载令牌，被消费后置空（避免重放）。
	// 注意：唯一约束改为"部分唯一索引"，仅约束非空 token；多个 job 完成后置空 ('') 不会撞唯一索引。
	// 索引在 database.go 里手工 CREATE UNIQUE INDEX ... WHERE download_token <> ''。
	DownloadToken  string     `gorm:"size:64;index" json:"-"`
	KeyDeliveredAt *time.Time `json:"key_delivered_at,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	ReadyAt        *time.Time `json:"ready_at,omitempty"`
	DownloadedAt   *time.Time `json:"downloaded_at,omitempty"`
	CleanedAt      *time.Time `json:"cleaned_at,omitempty"`
	ExpiresAt      time.Time  `gorm:"index" json:"expires_at"`
}

// VirtualGiftFile 单个被嵌入水印的素材记录。
type VirtualGiftFile struct {
	Base
	JobID             uint   `gorm:"not null;index" json:"job_id"`
	AttachmentID      uint   `gorm:"not null;index" json:"attachment_id"`
	OriginalFileID    uint   `gorm:"index" json:"original_file_id"`
	OriginalSHA256    string `gorm:"size:64" json:"original_sha256"`
	OriginalSize      int64  `json:"original_size"`
	WatermarkedSHA256 string `gorm:"size:64;index" json:"watermarked_sha256"`
	WatermarkedSize   int64  `json:"watermarked_size"`
	// 嵌入的 JSON payload（uid/uname/order_code/ts/nonce 等）；jsonb 便于事后审计查询。
	WatermarkPayload string `gorm:"type:jsonb" json:"watermark_payload,omitempty"`
	EmbedStrategy    string `gorm:"size:32" json:"embed_strategy"` // trailer / jpeg / png / pdf / mp4
}
