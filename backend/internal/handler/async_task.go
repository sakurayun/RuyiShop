package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

type AsyncTaskHandler struct {
	svc *service.AsyncTaskService
}

func NewAsyncTask(svc *service.AsyncTaskService) *AsyncTaskHandler {
	return &AsyncTaskHandler{svc: svc}
}

// taskView 给前端返回的扁平结构（解开 PayloadJSON / Result 为对象）。
type taskView struct {
	ID         uint       `json:"id"`
	Code       string     `json:"code"`
	Payload    any        `json:"payload,omitempty"`
	Status     string     `json:"status"`
	Progress   int        `json:"progress"`
	Stage      string     `json:"stage"`
	Message    string     `json:"message"`
	Result     any        `json:"result,omitempty"`
	OperatorID uint       `json:"operator_id"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func toTaskView(row *model.AsyncTask) taskView {
	v := taskView{
		ID:         row.ID,
		Code:       row.Code,
		Status:     row.Status,
		Progress:   row.Progress,
		Stage:      row.Stage,
		Message:    row.Message,
		OperatorID: row.OperatorID,
		StartedAt:  row.StartedAt,
		FinishedAt: row.FinishedAt,
		CreatedAt:  row.CreatedAt,
		UpdatedAt:  row.UpdatedAt,
	}
	if row.PayloadJSON != "" {
		var raw any
		if err := json.Unmarshal([]byte(row.PayloadJSON), &raw); err == nil {
			v.Payload = raw
		}
	}
	if row.Result != "" {
		var raw any
		if err := json.Unmarshal([]byte(row.Result), &raw); err == nil {
			v.Result = raw
		}
	}
	return v
}

// Get GET /admin/tasks/:id
func (h *AsyncTaskHandler) Get(c *gin.Context) {
	id, err := parseUintParam(c, "id")
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "任务不存在")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, toTaskView(row))
}

// List GET /admin/tasks?code=&status=&page=&size=
func (h *AsyncTaskHandler) List(c *gin.Context) {
	q := service.ListTaskQuery{
		Code:   c.Query("code"),
		Status: c.Query("status"),
	}
	q.Page, _ = strconv.Atoi(c.Query("page"))
	q.Size, _ = strconv.Atoi(c.Query("size"))
	rows, total, err := h.svc.List(c.Request.Context(), q)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	views := make([]taskView, 0, len(rows))
	for i := range rows {
		views = append(views, toTaskView(&rows[i]))
	}
	response.OK(c, gin.H{"items": views, "total": total})
}

// Cancel POST /admin/tasks/:id/cancel
func (h *AsyncTaskHandler) Cancel(c *gin.Context) {
	id, err := parseUintParam(c, "id")
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	ok := h.svc.Cancel(id)
	response.OK(c, gin.H{"ok": ok})
}

// Stream GET /admin/tasks/:id/stream  — Server-Sent Events
//
// 流程：
//  1. 立即取一次快照写入 event:snapshot；如果任务已结束，直接发 done 后关闭
//  2. 订阅内存 bus；每次推送写 event:update
//  3. 超过 30s 没消息发一次 :ping (注释行) 防代理超时
//  4. 业务终态时 channel 被 close，循环退出，再补一条 event:done
//
// 鉴权和 SSE 不冲突：access_token 走 Authorization header；
// 浏览器 EventSource 不能自定义 header，所以前端必须用 fetch + ReadableStream
// 来订阅（或 token 走 query）。本实现支持两者：默认 header；若没有则尝试 ?token= 查询参数。
func (h *AsyncTaskHandler) Stream(c *gin.Context) {
	id, err := parseUintParam(c, "id")
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "任务不存在")
			return
		}
		response.ServerError(c, err.Error())
		return
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache, no-transform")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no") // 禁用 nginx 缓冲
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		// 退化为普通 JSON
		response.OK(c, toTaskView(row))
		return
	}

	writeEvent := func(name string, payload any) bool {
		raw, _ := json.Marshal(payload)
		if _, err := fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", name, raw); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// 1) 先发快照
	if !writeEvent("snapshot", toTaskView(row)) {
		return
	}
	// 终态直接发 done
	if isTerminal(row.Status) {
		writeEvent("done", toTaskView(row))
		return
	}

	// 2) 订阅
	ch := h.svc.Subscribe(id)
	defer h.svc.Unsubscribe(id, ch)

	clientGone := c.Request.Context().Done()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()

	for {
		select {
		case <-clientGone:
			return
		case <-ping.C:
			if _, err := io.WriteString(c.Writer, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case u, ok := <-ch:
			if !ok {
				// publisher 已关闭：再 GET 一次最新行作为 done 帧
				if final, err := h.svc.Get(c.Request.Context(), id); err == nil {
					writeEvent("done", toTaskView(final))
				}
				return
			}
			if !writeEvent("update", u) {
				return
			}
			if isTerminal(u.Status) {
				if final, err := h.svc.Get(c.Request.Context(), id); err == nil {
					writeEvent("done", toTaskView(final))
				}
				return
			}
		}
	}
}

func isTerminal(status string) bool {
	switch status {
	case model.AsyncTaskSuccess, model.AsyncTaskFailed, model.AsyncTaskCanceled:
		return true
	}
	return false
}

func parseUintParam(c *gin.Context, key string) (uint, error) {
	raw := c.Param(key)
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("无效的 %s 参数", key)
	}
	return uint(id), nil
}
