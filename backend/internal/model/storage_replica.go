package model

import "time"

// StorageReplica 持久化复制任务；Generation 防止旧复制任务确认新对象。
type StorageReplica struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	Target           string     `gorm:"size:64;not null;uniqueIndex:idx_replica_key,priority:1" json:"-"`
	Key              string     `gorm:"size:1024;not null;uniqueIndex:idx_replica_key,priority:2" json:"key"`
	Generation       int64      `gorm:"not null;default:1" json:"generation"`
	State            string     `gorm:"size:16;not null;index" json:"state"`
	SourceVersion    string     `gorm:"size:64" json:"-"`
	SHA256           string     `gorm:"size:64" json:"sha256"`
	Size             int64      `json:"size"`
	TransferredBytes int64      `gorm:"not null;default:0" json:"transferred_bytes"`
	VerifiedBytes    int64      `gorm:"not null;default:0" json:"verified_bytes"`
	StartedAt        *time.Time `json:"started_at,omitempty"`
	HeartbeatAt      *time.Time `json:"heartbeat_at,omitempty"`
	Attempts         int        `json:"attempts"`
	Priority         int        `gorm:"not null;default:0" json:"-"`
	Error            string     `gorm:"type:text" json:"error,omitempty"`
	NextAttempt      time.Time  `gorm:"index" json:"next_attempt"`
	VerifiedAt       *time.Time `json:"verified_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// StorageReplicaScan 保存分页游标，重复扫描用于补偿未登记的桶写入。
type StorageReplicaScan struct {
	Target      string     `gorm:"size:64;primaryKey" json:"-"`
	Cursor      string     `gorm:"type:text" json:"-"`
	Complete    bool       `json:"complete"`
	Turns       int64      `gorm:"not null;default:0" json:"-"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	LastError   string     `gorm:"type:text" json:"last_error,omitempty"`
	UpdatedAt   time.Time  `json:"updated_at"`
}
