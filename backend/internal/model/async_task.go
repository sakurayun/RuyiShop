package model

import "time"

// AsyncTask 通用异步任务表。
//
// 任何可能 > 2s 的后台动作（B 站收益拉取 / 周期生成 / 批量发放等）都包到一个 AsyncTask 里，
// 业务方在 goroutine 内通过 emit() 实时回写 progress/stage/message，
// 前端通过 SSE 订阅 (GET /api/v1/admin/tasks/:id/stream) 取得实时进度，
// 断流后用 GET /api/v1/admin/tasks/:id 拉一次快照即可对齐。
//
// 服务器重启后，所有 status=running 的行会被一次性置为 failed（数据库里残留的"运行中"
// 不可能再被恢复，只能让用户重新触发；详见 service.AsyncTaskService.ResetStuck）。
type AsyncTask struct {
	Base

	// Code 业务类型；用于过滤列表。约定：
	//   bili.fetch          B 站月度收益拉取
	//   bili.cycle.create   周期生成
	//   bili.payout.issue   批量发放
	Code string `gorm:"size:32;not null;index" json:"code"`

	// PayloadJSON 启动时的入参快照（JSON）；便于后续重做。
	// jsonb 不接受空串；服务层 Run() 强制保证为合法 JSON（最差 "null"）。
	PayloadJSON string `gorm:"type:jsonb;not null;default:'{}'" json:"payload"`

	// Status 状态机：pending -> running -> success / failed / canceled
	Status string `gorm:"size:16;not null;default:pending;index" json:"status"`

	// Progress 0..100 区间。中间未必单调（业务可能多阶段），仅作 UI 提示。
	Progress int `gorm:"not null;default:0" json:"progress"`

	// Stage 阶段标识（短）；前端可按枚举做高亮，比如 "warming_up_3_of_20" / "page_5_of_13"。
	Stage string `gorm:"size:64" json:"stage"`

	// Message 末次更新时的人类可读文本（"已抓 88 / 258 条"）。
	Message string `gorm:"size:255" json:"message"`

	// Result 完成时回填的 JSON（成功结果或失败摘要）。同上，必为合法 JSON。
	Result string `gorm:"type:jsonb;not null;default:'{}'" json:"result"`

	OperatorID uint       `gorm:"index" json:"operator_id"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// AsyncTask 状态常量。
const (
	AsyncTaskPending  = "pending"
	AsyncTaskRunning  = "running"
	AsyncTaskSuccess  = "success"
	AsyncTaskFailed   = "failed"
	AsyncTaskCanceled = "canceled"
)
