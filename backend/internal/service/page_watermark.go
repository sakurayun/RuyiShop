package service

import (
	"context"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// PageWatermarkRetention 登记记录保留期：截图溯源只需覆盖近期，过期的行定期删除（匿名可登记，不能无限增长）。
	PageWatermarkRetention = 90 * 24 * time.Hour
	// pageWatermarkPurgeBatch 每批删除的行数（created_at 无索引，分批避免长事务）。
	pageWatermarkPurgeBatch = 5000
	// pageWatermarkPurgeInterval 清理间隔；启动后先等 pageWatermarkPurgeDelay 再跑第一轮。
	pageWatermarkPurgeInterval = 6 * time.Hour
	pageWatermarkPurgeDelay    = time.Minute
)

// PageWatermarkService 前端全站盲水印审计日志的业务逻辑。
type PageWatermarkService struct{ db *gorm.DB }

func NewPageWatermark(db *gorm.DB) *PageWatermarkService {
	return &PageWatermarkService{db: db}
}

// PageWMRegisterInput 前端登记请求的入参。
type PageWMRegisterInput struct {
	Token     string // 16~64 位 hex，由前端 BlindWatermark 生成
	GuestID   string // localStorage 持久化的访客指纹
	Page      string // 登记时所在前端路由
	UserID    uint   // 0 = 未登录访客
	Username  string // 未登录时为空串
	IsGuest   bool
	AccessIP  string
	UserAgent string
}

// Register 幂等写入：token 已存在则直接返回已有记录，不重复插入。
func (s *PageWatermarkService) Register(in PageWMRegisterInput) (*model.PageWatermarkAudit, error) {
	// 各 varchar 列按模型 size 截断，避免长 UA / 代理 IP / 深路径触发 SQLSTATE 22001。
	record := model.PageWatermarkAudit{
		Token:     truncate(in.Token, 64),
		UserID:    in.UserID,
		Username:  truncateRunes(in.Username, 64),
		GuestID:   truncate(in.GuestID, 64),
		IsGuest:   in.IsGuest,
		AccessIP:  truncate(in.AccessIP, 45),
		UserAgent: truncate(in.UserAgent, 512),
		Page:      truncate(in.Page, 255),
	}
	// OnConflict DoNothing：token 已存在时静默跳过，不更新已有行。
	result := s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "token"}},
		DoNothing: true,
	}).Create(&record)
	if result.Error != nil {
		return nil, result.Error
	}
	// 若因 DoNothing 跳过导致 ID=0（已存在），重新查出已有行。
	if record.ID == 0 {
		if err := s.db.Where("token = ?", in.Token).First(&record).Error; err != nil {
			return nil, err
		}
	}
	return &record, nil
}

// LookupByToken 按 token 反查审计行。第二个返回值表示是否找到。
func (s *PageWatermarkService) LookupByToken(token string) (*model.PageWatermarkAudit, bool) {
	var audit model.PageWatermarkAudit
	if err := s.db.Where("token = ?", token).First(&audit).Error; err != nil {
		return nil, false
	}
	return &audit, true
}

// ListAuditsResult ListAudits 返回结果。
type ListAuditsResult struct {
	Items []model.PageWatermarkAudit `json:"items"`
	Total int64                      `json:"total"`
	Page  int                        `json:"page"`
	Size  int                        `json:"size"`
}

// ListAudits 分页查询审计列表，按创建时间倒序。
func (s *PageWatermarkService) ListAudits(page, size int) (ListAuditsResult, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	var total int64
	var items []model.PageWatermarkAudit

	q := s.db.Model(&model.PageWatermarkAudit{})
	if err := q.Count(&total).Error; err != nil {
		return ListAuditsResult{}, err
	}
	offset := (page - 1) * size
	if err := q.Order("created_at DESC").Offset(offset).Limit(size).Find(&items).Error; err != nil {
		return ListAuditsResult{}, err
	}
	return ListAuditsResult{
		Items: items,
		Total: total,
		Page:  page,
		Size:  size,
	}, nil
}

// PurgeExpired 删除 before 之前登记的记录，返回删除行数。
func (s *PageWatermarkService) PurgeExpired(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		res := s.db.WithContext(ctx).Exec(`DELETE FROM page_watermark_audits WHERE id IN (
			SELECT id FROM page_watermark_audits WHERE created_at < ? LIMIT ?)`, before, pageWatermarkPurgeBatch)
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if res.RowsAffected < pageWatermarkPurgeBatch || ctx.Err() != nil {
			return total, ctx.Err()
		}
	}
}

// StartRetentionSweeper 启动后台清理：删除超过 PageWatermarkRetention 的登记记录，ctx 取消即停。
func (s *PageWatermarkService) StartRetentionSweeper(ctx context.Context) {
	go func() {
		wait := time.NewTimer(pageWatermarkPurgeDelay)
		defer wait.Stop()
		select {
		case <-ctx.Done():
			return
		case <-wait.C:
		}
		t := time.NewTicker(pageWatermarkPurgeInterval)
		defer t.Stop()
		for {
			if n, err := s.PurgeExpired(ctx, time.Now().Add(-PageWatermarkRetention)); err != nil {
				logger.L.Warn("page watermark: purge expired", "err", err)
			} else if n > 0 {
				logger.L.Info("page watermark: purged expired audits", "rows", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}
