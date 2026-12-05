package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// AsyncTaskService 提供：
//   - Run(): 起一个后台 goroutine，把进度通过 emit() 写库 + 推 SSE
//   - Subscribe()/Unsubscribe(): 给 SSE handler 用
//   - Cancel(): 软取消（cancel 任务内 ctx）
//   - ResetStuck(): 启动时把残留的 running 状态翻面为 failed
//
// emit 写库做了 500ms 节流：高频回写（每页 / 每条）对 DB 不友好；
// 但 SSE 推送不节流，前端能拿到全量事件。

type AsyncTaskService struct {
	db *gorm.DB

	mu      sync.RWMutex
	subs    map[uint]map[chan TaskUpdate]struct{} // taskID -> set of subscribers
	cancels map[uint]context.CancelFunc           // taskID -> cancel
}

// TaskUpdate 单次进度更新；Progress / Stage / Message 只覆盖非零字段
// （为方便业务方分别在不同点 emit 不同维度）。
type TaskUpdate struct {
	Progress int    `json:"progress"`
	Stage    string `json:"stage"`
	Message  string `json:"message"`
	// Status 仅完结时由 runner 内部填，业务方一般不需要传。
	Status string `json:"status,omitempty"`
}

func NewAsyncTask(db *gorm.DB) *AsyncTaskService {
	return &AsyncTaskService{
		db:      db,
		subs:    make(map[uint]map[chan TaskUpdate]struct{}),
		cancels: make(map[uint]context.CancelFunc),
	}
}

// ResetStuck 应用启动时调用一次：
// 把 running / pending 状态全部翻为 failed，避免前端永远等不到结果。
func (s *AsyncTaskService) ResetStuck(ctx context.Context) error {
	now := time.Now()
	return s.db.WithContext(ctx).
		Model(&model.AsyncTask{}).
		Where("status IN ?", []string{model.AsyncTaskRunning, model.AsyncTaskPending}).
		Updates(map[string]any{
			"status":      model.AsyncTaskFailed,
			"message":     "服务重启时任务被中断",
			"finished_at": &now,
		}).Error
}

// TaskFn 业务回调签名。emit 在内部串行调用即可（service 自己加锁）。
// 返回 (result, error)。result 会被 json.Marshal 后存入 task.Result。
type TaskFn func(ctx context.Context, emit func(TaskUpdate)) (any, error)

// Run 创建并立即异步执行。返回 task ID（落库后的主键）。
// 调用者拿 task ID 后立即返回给前端，前端用它订阅 SSE。
func (s *AsyncTaskService) Run(parent context.Context, code string, payload any, operator uint, fn TaskFn) (uint, error) {
	payloadRaw, _ := json.Marshal(payload)
	row := &model.AsyncTask{
		Code:        code,
		PayloadJSON: ensureJSON(string(payloadRaw)),
		Status:      model.AsyncTaskPending,
		OperatorID:  operator,
		// jsonb 字段不能插空串：Result 显式给 "{}"，业务完成时会被覆盖。
		Result: "{}",
	}
	if err := s.db.WithContext(parent).Create(row).Error; err != nil {
		return 0, err
	}

	// 任务自身的 ctx 不能挂在 HTTP 请求 ctx 上，否则请求一返回任务就被取消。
	taskCtx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.cancels[row.ID] = cancel
	s.mu.Unlock()

	go s.runIn(taskCtx, row, fn)
	return row.ID, nil
}

func (s *AsyncTaskService) runIn(ctx context.Context, row *model.AsyncTask, fn TaskFn) {
	defer func() {
		s.mu.Lock()
		delete(s.cancels, row.ID)
		s.mu.Unlock()
	}()

	now := time.Now()
	row.StartedAt = &now
	row.Status = model.AsyncTaskRunning
	if err := s.db.Model(row).Updates(map[string]any{
		"status":     row.Status,
		"started_at": row.StartedAt,
	}).Error; err != nil {
		logger.L.Warn("async task: mark running", "id", row.ID, "err", err)
	}

	// emit() 给业务用：写库 + 推 SSE。写库做节流，SSE 不节流。
	var emitMu sync.Mutex
	lastWrite := time.Time{}
	emit := func(u TaskUpdate) {
		emitMu.Lock()
		defer emitMu.Unlock()
		if u.Progress > 0 {
			row.Progress = u.Progress
		}
		if u.Stage != "" {
			row.Stage = u.Stage
		}
		if u.Message != "" {
			row.Message = u.Message
		}
		// 推 SSE（永远推，不节流）
		s.publish(row.ID, TaskUpdate{
			Progress: row.Progress,
			Stage:    row.Stage,
			Message:  row.Message,
			Status:   row.Status,
		})
		// 写库节流：500ms 一次
		if time.Since(lastWrite) > 500*time.Millisecond {
			lastWrite = time.Now()
			if err := s.db.Model(row).Updates(map[string]any{
				"progress": row.Progress,
				"stage":    row.Stage,
				"message":  row.Message,
			}).Error; err != nil {
				logger.L.Warn("async task: emit write", "id", row.ID, "err", err)
			}
		}
	}

	// 兜底：业务里 panic 也要落库
	var (
		result any
		runErr error
	)
	func() {
		defer func() {
			if r := recover(); r != nil {
				runErr = errors.New("任务 panic")
				logger.L.Error("async task panic", "id", row.ID, "panic", r)
			}
		}()
		result, runErr = fn(ctx, emit)
	}()

	finished := time.Now()
	row.FinishedAt = &finished
	switch {
	case ctx.Err() != nil:
		row.Status = model.AsyncTaskCanceled
		if row.Message == "" {
			row.Message = "已取消"
		}
	case runErr != nil:
		row.Status = model.AsyncTaskFailed
		row.Message = runErr.Error()
	default:
		row.Status = model.AsyncTaskSuccess
		if row.Progress < 100 {
			row.Progress = 100
		}
	}
	resultRaw, _ := json.Marshal(result)
	if err := s.db.Model(row).Updates(map[string]any{
		"status":      row.Status,
		"progress":    row.Progress,
		"stage":       row.Stage,
		"message":     row.Message,
		"result":      ensureJSON(string(resultRaw)),
		"finished_at": row.FinishedAt,
	}).Error; err != nil {
		logger.L.Warn("async task: mark finished", "id", row.ID, "err", err)
	}
	// 终态推一次，让 SSE 客户端立即收尾
	s.publish(row.ID, TaskUpdate{
		Progress: row.Progress,
		Stage:    row.Stage,
		Message:  row.Message,
		Status:   row.Status,
	})
	// 关闭所有订阅 channel，让 handler 退出
	s.closeAllSubs(row.ID)
}

// Cancel 软取消。前端按钮点击 → handler 调本方法。
// 实际中断只发生在业务 fn 内 select<-ctx.Done() 命中时。
func (s *AsyncTaskService) Cancel(taskID uint) bool {
	s.mu.Lock()
	cancel, ok := s.cancels[taskID]
	s.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

// Get 取整行（含 result），SSE handler 在 stream 起步时先发一次快照。
func (s *AsyncTaskService) Get(ctx context.Context, taskID uint) (*model.AsyncTask, error) {
	var row model.AsyncTask
	if err := s.db.WithContext(ctx).First(&row, taskID).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

type ListTaskQuery struct {
	Code   string
	Status string
	Page   int
	Size   int
}

func (s *AsyncTaskService) List(ctx context.Context, q ListTaskQuery) ([]model.AsyncTask, int64, error) {
	tx := s.db.WithContext(ctx).Model(&model.AsyncTask{})
	if q.Code != "" {
		tx = tx.Where("code = ?", q.Code)
	}
	if q.Status != "" {
		tx = tx.Where("status = ?", q.Status)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.Size <= 0 || q.Size > 200 {
		q.Size = 20
	}
	var rows []model.AsyncTask
	if err := tx.Order("id desc").Offset((q.Page - 1) * q.Size).Limit(q.Size).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// === SSE 订阅 ===

// Subscribe 注册一个 channel；handler 读到 Status in {success,failed,canceled} 后退出循环并 Unsubscribe。
// channel 满 (1) 时旧消息被丢弃，避免阻塞 publisher。
func (s *AsyncTaskService) Subscribe(taskID uint) chan TaskUpdate {
	ch := make(chan TaskUpdate, 16)
	s.mu.Lock()
	defer s.mu.Unlock()
	subs, ok := s.subs[taskID]
	if !ok {
		subs = make(map[chan TaskUpdate]struct{})
		s.subs[taskID] = subs
	}
	subs[ch] = struct{}{}
	return ch
}

func (s *AsyncTaskService) Unsubscribe(taskID uint, ch chan TaskUpdate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if subs, ok := s.subs[taskID]; ok {
		delete(subs, ch)
		if len(subs) == 0 {
			delete(s.subs, taskID)
		}
	}
	// 安全 close（多次 close 会 panic，所以仅在仍存在时才关）
	defer func() { _ = recover() }()
	close(ch)
}

func (s *AsyncTaskService) publish(taskID uint, u TaskUpdate) {
	s.mu.RLock()
	subs := s.subs[taskID]
	chans := make([]chan TaskUpdate, 0, len(subs))
	for ch := range subs {
		chans = append(chans, ch)
	}
	s.mu.RUnlock()
	for _, ch := range chans {
		select {
		case ch <- u:
		default:
			// 订阅者跟不上，丢弃旧消息（最新一帧总会被发出）
		}
	}
}

// ensureJSON 保证写 jsonb 的字符串永远是合法 JSON。
// 业务方传 nil 时 json.Marshal 得到 "null"（合法），但若是直接传空字符串（极端情况）就给 "{}" 兜底。
func ensureJSON(s string) string {
	if s == "" {
		return "{}"
	}
	return s
}

func (s *AsyncTaskService) closeAllSubs(taskID uint) {
	s.mu.Lock()
	subs := s.subs[taskID]
	delete(s.subs, taskID)
	s.mu.Unlock()
	for ch := range subs {
		func() {
			defer func() { _ = recover() }()
			close(ch)
		}()
	}
}
