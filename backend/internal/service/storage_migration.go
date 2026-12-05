package service

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// 一键迁移（后台「存储与 CDN → 迁移」）：
//   local_to_s3   本地磁盘上没有登记的文件 + 数据库字节列里的内容 → S3（只迁存储策略是 S3 的子系统 / 场景）。
//                 本地文件上传时带 SHA-256 让 S3 校验，登记后读取就改走 S3；本地副本保留，便于回滚。
//                 数据库内容写成对象后按「key 仍为空且内容未变」写回 key、清空字节列（之后需要 VACUUM 才回收空间）。
//   delete_local  删掉已经迁到 S3 的本地副本（先核对 S3 上的大小）。
// 同一时刻只运行一个任务；可以暂停 / 继续 / 取消、重试失败项；服务重启后自动继续。重复执行是幂等的。

var (
	ErrMigrationBusy  = errors.New("已有迁移任务在进行，请先暂停或等待它完成")
	ErrMigrationState = errors.New("任务当前的状态不能执行这个操作")
	ErrMigrationNoS3  = errors.New("S3 未启用或不可用，不能迁移")
)

// MigrationOptions 任务参数。
type MigrationOptions struct {
	// Sources local = 本地磁盘文件，db = 数据库里的内容（只对 local_to_s3）。
	Sources []string `json:"sources"`
	// MaxMBps 限速（MB/s，0 = 不限）。
	MaxMBps int `json:"max_mbps"`
	// Concurrency 并行上传的文件数（1～16，默认 4）。
	Concurrency int `json:"concurrency"`
}

func (o *MigrationOptions) normalize(kind string) {
	if kind == model.MigrationKindLocalToS3 {
		seen := map[string]bool{}
		var out []string
		for _, s := range o.Sources {
			if (s == "local" || s == "db") && !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			out = []string{"local", "db"}
		}
		o.Sources = out
	} else {
		o.Sources = nil
	}
	if o.Concurrency <= 0 {
		o.Concurrency = 4
	}
	o.Concurrency = min(o.Concurrency, 16)
	if o.MaxMBps < 0 {
		o.MaxMBps = 0
	}
}

func (o MigrationOptions) has(src string) bool {
	for _, s := range o.Sources {
		if s == src {
			return true
		}
	}
	return false
}

// migrationCursor 续传位置。
type migrationCursor struct {
	Estimated bool            `json:"estimated"`
	Phase     string          `json:"phase"`           // local / db / delete
	Local     string          `json:"local,omitempty"` // 本地文件：这个 key 之前的都处理过了
	DB        map[string]uint `json:"db,omitempty"`    // 数据库：每张表处理到的主键
	Object    uint            `json:"object,omitempty"`
}

type migrationRun struct {
	mu     sync.Mutex
	signal string // pause / cancel
	done   chan struct{}
}

func (r *migrationRun) stopRequested() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.signal
}

// StorageMigrationService 一键迁移。
type StorageMigrationService struct {
	db     *gorm.DB
	mux    *storage.Mux
	policy *StoragePolicyService
	blobs  *BlobStore

	mu  sync.Mutex
	run map[uint]*migrationRun
}

func NewStorageMigration(db *gorm.DB, mux *storage.Mux, policy *StoragePolicyService, blobs *BlobStore) *StorageMigrationService {
	return &StorageMigrationService{db: db, mux: mux, policy: policy, blobs: blobs, run: map[uint]*migrationRun{}}
}

// ---------- 数据库里的内容 ----------

type dbBlobKind int

const (
	blobManifest dbBlobKind = iota // 补丁清单 gzip → app-manifests/<商品>/<sha256(gz)>.gz
)

// dbBlobSource 一张存了文件内容的表。
type dbBlobSource struct {
	Name      string // 表名，同时是统计里的来源名
	Subsystem string
	Inline    string // 字节 / 文本列
	KeyCol    string
	SizeCol   string
	Owner     string // 归属者（用户 / 商品）的 SQL 表达式，t 为本表
	Kind      dbBlobKind
	Text      bool
}

var dbBlobSources = []dbBlobSource{
	{Name: "product_app_manifests", Subsystem: storage.SubsystemAppManifest, Inline: "manifest_gz", KeyCol: "manifest_key", SizeCol: "manifest_size", Owner: "t.product_id", Kind: blobManifest},
}

// objectOf 数据库内容对应的对象 key、写入的内容与类型（与各服务写新数据时的 key 规则一致）。
func (src dbBlobSource) objectOf(owner uint, data []byte) (key string, contentType string, err error) {
	switch src.Kind {
	case blobManifest:
		return appManifestKey(owner, data), "application/gzip", nil
	default:
		return "", "", fmt.Errorf("未知的内容类型 %d", src.Kind)
	}
}

// bytesExpr 读内容的 SQL（文本列按 UTF-8 转成字节；不能用 ::bytea，那会按转义格式解析反斜杠）。
func (src dbBlobSource) bytesExpr() string {
	if src.Text {
		return fmt.Sprintf("convert_to(t.%s, 'UTF8')", src.Inline)
	}
	return "t." + src.Inline
}

func (src dbBlobSource) pendingWhere() string {
	return fmt.Sprintf("t.%s = '' AND octet_length(t.%s) > 0", src.KeyCol, src.Inline)
}

// ---------- 概览 ----------

// MigrationSourceEstimate 一个来源还有多少要迁。
type MigrationSourceEstimate struct {
	Source    string `json:"source"`
	Subsystem string `json:"subsystem"`
	Count     int64  `json:"count"`
	Bytes     int64  `json:"bytes"`
	// ToS3 这个来源的存储策略是不是 S3（不是的不会被迁移）。
	ToS3 bool `json:"to_s3"`
}

// MigrationEstimate 待迁移的数量（本地文件按子系统汇总）。
type MigrationEstimate struct {
	Local       []MigrationSourceEstimate `json:"local"`
	DB          []MigrationSourceEstimate `json:"db"`
	LocalCopies MigrationSourceEstimate   `json:"local_copies"` // 已迁到 S3、本地还留着副本的
	Truncated   bool                      `json:"truncated,omitempty"`
}

// MigrationOverview 后台页面的数据。
type MigrationOverview struct {
	Current *model.StorageMigrationJob  `json:"current"`
	Recent  []model.StorageMigrationJob `json:"recent"`
	// VacuumHint 数据库内容迁走以后，建议执行 VACUUM 回收表空间。
	VacuumHint bool `json:"vacuum_hint"`
}

func (s *StorageMigrationService) Overview(ctx context.Context) (*MigrationOverview, error) {
	var recent []model.StorageMigrationJob
	if err := s.db.WithContext(ctx).Order("id DESC").Limit(10).Find(&recent).Error; err != nil {
		return nil, err
	}
	out := &MigrationOverview{Recent: recent}
	for i := range recent {
		j := &recent[i]
		if j.State == model.MigrationStateRunning || j.State == model.MigrationStatePaused || j.State == model.MigrationStatePending {
			if out.Current == nil {
				out.Current = j
			}
		}
		if j.Kind == model.MigrationKindLocalToS3 && j.State == model.MigrationStateDone && strings.Contains(j.Options, `"db"`) && j.Done > 0 {
			out.VacuumHint = true
		}
	}
	return out, nil
}

const estimateWalkMax = 2_000_000

// Estimate 统计待迁移的内容（本地文件逐个列出，量大时稍慢）。
func (s *StorageMigrationService) Estimate(ctx context.Context) (*MigrationEstimate, error) {
	out := &MigrationEstimate{Local: []MigrationSourceEstimate{}, DB: []MigrationSourceEstimate{}}
	bySub := map[string]*MigrationSourceEstimate{}
	n := 0
	err := s.walkLocal(ctx, "", func(info storage.ObjectInfo) error {
		if n++; n > estimateWalkMax {
			out.Truncated = true
			return errStopWalk
		}
		sc := storage.InferScope(info.Key)
		if sc.Subsystem == storage.SubsystemTmp {
			return nil
		}
		if name, _, _, err := s.mux.Locate(ctx, info.Key); err == nil && name != storage.BackendLocal {
			return nil
		}
		e := bySub[sc.Subsystem]
		if e == nil {
			e = &MigrationSourceEstimate{Source: "local", Subsystem: sc.Subsystem, ToS3: s.subsystemToS3(ctx, sc.Subsystem)}
			bySub[sc.Subsystem] = e
		}
		e.Count++
		e.Bytes += info.Size
		return nil
	})
	if err != nil && !errors.Is(err, errStopWalk) {
		return nil, err
	}
	for _, e := range bySub {
		out.Local = append(out.Local, *e)
	}
	sort.Slice(out.Local, func(i, j int) bool { return out.Local[i].Bytes > out.Local[j].Bytes })
	for _, src := range dbBlobSources {
		e := MigrationSourceEstimate{Source: src.Name, Subsystem: src.Subsystem, ToS3: s.blobs.ToObjects(ctx, src.Subsystem)}
		row := s.db.WithContext(ctx).Raw(fmt.Sprintf("SELECT COUNT(*), COALESCE(SUM(octet_length(t.%s)), 0) FROM %s t WHERE %s",
			src.Inline, src.Name, src.pendingWhere())).Row()
		if err := row.Scan(&e.Count, &e.Bytes); err != nil {
			if isMissingRelation(err) {
				continue
			}
			return nil, err
		}
		out.DB = append(out.DB, e)
	}
	if err := s.db.WithContext(ctx).Model(&model.StorageObject{}).
		Where("backend = ? AND migrated_at IS NOT NULL", storage.BackendS3).
		Select("COUNT(*), COALESCE(SUM(size), 0)").Row().Scan(&out.LocalCopies.Count, &out.LocalCopies.Bytes); err != nil {
		return nil, err
	}
	out.LocalCopies.Source = "local_copies"
	return out, nil
}

var errStopWalk = errors.New("stop walk")

func isMissingRelation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "42P01")
}

// subsystemToS3 子系统（文件子系统看全局默认）的策略是不是 S3。
func (s *StorageMigrationService) subsystemToS3(ctx context.Context, subsystem string) bool {
	return s.policy.Effective(ctx, storage.Scope{Subsystem: subsystem}).Backend == storage.BackendS3
}

func (s *StorageMigrationService) walkLocal(ctx context.Context, prefix string, fn func(storage.ObjectInfo) error) error {
	l, ok := s.mux.Backend(storage.BackendLocal).(storage.Lister)
	if !ok {
		return errors.New("本地存储不支持列出文件")
	}
	return l.Walk(ctx, prefix, fn)
}

// ---------- 任务控制 ----------

// Start 新建并开始一个任务。
func (s *StorageMigrationService) Start(ctx context.Context, kind string, opts MigrationOptions, operator uint) (*model.StorageMigrationJob, error) {
	if kind != model.MigrationKindLocalToS3 && kind != model.MigrationKindDeleteLocal {
		return nil, fmt.Errorf("%w：未知的任务类型", ErrMigrationState)
	}
	if s.mux.S3() == nil {
		return nil, ErrMigrationNoS3
	}
	opts.normalize(kind)
	var busy int64
	if err := s.db.WithContext(ctx).Model(&model.StorageMigrationJob{}).
		Where("state IN ?", []string{model.MigrationStatePending, model.MigrationStateRunning, model.MigrationStatePaused}).
		Count(&busy).Error; err != nil {
		return nil, err
	}
	if busy > 0 {
		return nil, ErrMigrationBusy
	}
	rawOpts, _ := json.Marshal(opts)
	now := time.Now()
	job := model.StorageMigrationJob{Kind: kind, State: model.MigrationStateRunning, Options: string(rawOpts), Cursor: "{}",
		CreatedBy: operator, StartedAt: &now}
	if err := s.db.WithContext(ctx).Create(&job).Error; err != nil {
		return nil, err
	}
	s.launch(job.ID)
	return &job, nil
}

// Pause 暂停（当前正在传的文件传完后停下）。
func (s *StorageMigrationService) Pause(ctx context.Context, id uint, operator uint) error {
	return s.signal(ctx, id, "pause", operator)
}

// Cancel 取消（已经迁移的内容保留）。
func (s *StorageMigrationService) Cancel(ctx context.Context, id uint, operator uint) error {
	return s.signal(ctx, id, "cancel", operator)
}

func (s *StorageMigrationService) signal(ctx context.Context, id uint, sig string, operator uint) error {
	var job model.StorageMigrationJob
	if err := s.db.WithContext(ctx).First(&job, id).Error; err != nil {
		return err
	}
	s.mu.Lock()
	r := s.run[id]
	s.mu.Unlock()
	switch {
	case r != nil:
		r.mu.Lock()
		r.signal = sig
		r.mu.Unlock()
		select {
		case <-r.done:
		case <-time.After(30 * time.Second):
		case <-ctx.Done():
		}
	case job.State == model.MigrationStatePaused && sig == "cancel":
		now := time.Now()
		if err := s.db.WithContext(ctx).Model(&job).Updates(map[string]any{"state": model.MigrationStateCancelled, "finished_at": &now}).Error; err != nil {
			return err
		}
	case job.State == model.MigrationStateRunning:
		// 任务在别的进程 / 已中断：直接改状态，重启后的续传会看到。
		state := model.MigrationStatePaused
		if sig == "cancel" {
			state = model.MigrationStateCancelled
		}
		if err := s.db.WithContext(ctx).Model(&job).Update("state", state).Error; err != nil {
			return err
		}
	default:
		return ErrMigrationState
	}
	return nil
}

// Resume 继续暂停的任务。
func (s *StorageMigrationService) Resume(ctx context.Context, id uint, operator uint) error {
	res := s.db.WithContext(ctx).Model(&model.StorageMigrationJob{}).Where("id = ? AND state = ?", id, model.MigrationStatePaused).
		Updates(map[string]any{"state": model.MigrationStateRunning, "error": ""})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrMigrationState
	}
	s.launch(id)
	return nil
}

// RetryFailures 重新处理任务的失败项（任务结束后才能重试）。
func (s *StorageMigrationService) RetryFailures(ctx context.Context, id uint, operator uint) error {
	var job model.StorageMigrationJob
	if err := s.db.WithContext(ctx).First(&job, id).Error; err != nil {
		return err
	}
	if job.State == model.MigrationStateRunning || job.State == model.MigrationStatePending || job.Failed == 0 {
		return ErrMigrationState
	}
	var busy int64
	s.db.WithContext(ctx).Model(&model.StorageMigrationJob{}).Where("id <> ? AND state IN ?", id,
		[]string{model.MigrationStatePending, model.MigrationStateRunning, model.MigrationStatePaused}).Count(&busy)
	if busy > 0 {
		return ErrMigrationBusy
	}
	if err := s.db.WithContext(ctx).Model(&job).Updates(map[string]any{"state": model.MigrationStateRunning, "error": "",
		"finished_at": nil}).Error; err != nil {
		return err
	}
	s.launchWith(id, true)
	return nil
}

// Failures 任务的失败项。
func (s *StorageMigrationService) Failures(ctx context.Context, id uint, page, size int) ([]model.StorageMigrationFailure, int64, error) {
	if size <= 0 || size > 200 {
		size = 50
	}
	page = max(page, 1)
	var total int64
	q := s.db.WithContext(ctx).Model(&model.StorageMigrationFailure{}).Where("job_id = ?", id)
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.StorageMigrationFailure
	err := q.Order("id").Offset((page - 1) * size).Limit(size).Find(&rows).Error
	return rows, total, err
}

// ResumeInterrupted 服务启动时继续上次没跑完的任务。
func (s *StorageMigrationService) ResumeInterrupted(ctx context.Context) {
	var ids []uint
	if err := s.db.WithContext(ctx).Model(&model.StorageMigrationJob{}).Where("state = ?", model.MigrationStateRunning).
		Pluck("id", &ids).Error; err != nil {
		logger.L.Warn("storage-migration: resume", "err", err)
		return
	}
	for _, id := range ids {
		s.launch(id)
	}
}

func (s *StorageMigrationService) launch(id uint) { s.launchWith(id, false) }

func (s *StorageMigrationService) launchWith(id uint, retry bool) {
	s.mu.Lock()
	if _, ok := s.run[id]; ok {
		s.mu.Unlock()
		return
	}
	r := &migrationRun{done: make(chan struct{})}
	s.run[id] = r
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.run, id)
			s.mu.Unlock()
			close(r.done)
		}()
		s.execute(context.Background(), id, r, retry)
	}()
}

// Wait 等任务的当前运行结束（测试用）。
func (s *StorageMigrationService) Wait(id uint) {
	s.mu.Lock()
	r := s.run[id]
	s.mu.Unlock()
	if r != nil {
		<-r.done
	}
}

// ---------- 执行 ----------

// migrationExec 一次运行的状态（进度定期写回任务行）。
type migrationExec struct {
	s     *StorageMigrationService
	job   model.StorageMigrationJob
	opts  MigrationOptions
	cur   migrationCursor
	run   *migrationRun
	limit *byteLimiter

	mu        sync.Mutex
	done      int64
	doneBytes int64
	skipped   int64
	failed    int64
	lastSave  time.Time
}

func (s *StorageMigrationService) execute(ctx context.Context, id uint, r *migrationRun, retry bool) {
	var job model.StorageMigrationJob
	if err := s.db.WithContext(ctx).First(&job, id).Error; err != nil {
		return
	}
	x := &migrationExec{s: s, job: job, run: r, done: job.Done, doneBytes: job.DoneBytes, skipped: job.Skipped, failed: job.Failed}
	_ = json.Unmarshal([]byte(job.Options), &x.opts)
	x.opts.normalize(job.Kind)
	_ = json.Unmarshal([]byte(job.Cursor), &x.cur)
	if x.cur.DB == nil {
		x.cur.DB = map[string]uint{}
	}
	x.limit = newByteLimiter(int64(x.opts.MaxMBps) << 20)
	var err error
	switch {
	case s.mux.S3() == nil:
		err = ErrMigrationNoS3
	case retry:
		err = x.retryFailures(ctx)
	case job.Kind == model.MigrationKindDeleteLocal:
		if !x.cur.Estimated {
			x.estimateDelete(ctx)
		}
		err = x.deleteLocal(ctx)
	default:
		if !x.cur.Estimated {
			x.estimate(ctx)
		}
		if x.opts.has("local") && (x.cur.Phase == "" || x.cur.Phase == "local") {
			x.cur.Phase = "local"
			err = x.migrateLocal(ctx)
		}
		if err == nil && x.opts.has("db") && x.stop() == "" {
			x.cur.Phase = "db"
			err = x.migrateDB(ctx)
		}
	}
	x.finish(ctx, err)
}

func (x *migrationExec) stop() string { return x.run.stopRequested() }

var errMigrationStopped = errors.New("stopped")

// finish 写回最终状态。
func (x *migrationExec) finish(ctx context.Context, err error) {
	sig := x.stop()
	updates := x.progress()
	now := time.Now()
	switch {
	case sig == "pause":
		updates["state"] = model.MigrationStatePaused
	case sig == "cancel":
		updates["state"], updates["finished_at"] = model.MigrationStateCancelled, &now
	case err != nil && !errors.Is(err, errMigrationStopped):
		updates["state"], updates["error"], updates["finished_at"] = model.MigrationStateFailed, trimRunes(err.Error(), 2000), &now
	default:
		updates["state"], updates["finished_at"] = model.MigrationStateDone, &now
	}
	// 进程外改了状态（例如在另一处暂停 / 取消）时以那边为准。
	var cur model.StorageMigrationJob
	if x.s.db.WithContext(ctx).First(&cur, x.job.ID).Error == nil && cur.State != model.MigrationStateRunning && sig == "" {
		delete(updates, "state")
	}
	if e := x.s.db.WithContext(ctx).Model(&model.StorageMigrationJob{}).Where("id = ?", x.job.ID).Updates(updates).Error; e != nil {
		logger.L.Warn("storage-migration: finish", "job", x.job.ID, "err", e)
	}
}

func (x *migrationExec) progress() map[string]any {
	x.mu.Lock()
	defer x.mu.Unlock()
	raw, _ := json.Marshal(x.cur)
	return map[string]any{"done": x.done, "done_bytes": x.doneBytes, "skipped": x.skipped, "failed": x.failed,
		"cursor": string(raw), "updated_at": time.Now()}
}

// checkpoint 定期保存进度；也检查是否在别处被暂停 / 取消。
func (x *migrationExec) checkpoint(ctx context.Context, force bool) error {
	x.mu.Lock()
	due := force || time.Since(x.lastSave) > 2*time.Second
	if due {
		x.lastSave = time.Now()
	}
	x.mu.Unlock()
	if !due {
		if x.stop() != "" {
			return errMigrationStopped
		}
		return nil
	}
	if err := x.s.db.WithContext(ctx).Model(&model.StorageMigrationJob{}).Where("id = ?", x.job.ID).Updates(x.progress()).Error; err != nil {
		return err
	}
	var state string
	if err := x.s.db.WithContext(ctx).Model(&model.StorageMigrationJob{}).Where("id = ?", x.job.ID).Pluck("state", &state).Error; err == nil &&
		state != model.MigrationStateRunning {
		x.run.mu.Lock()
		if x.run.signal == "" {
			x.run.signal = map[string]string{model.MigrationStateCancelled: "cancel"}[state]
			if x.run.signal == "" {
				x.run.signal = "pause"
			}
		}
		x.run.mu.Unlock()
	}
	if x.stop() != "" {
		return errMigrationStopped
	}
	return nil
}

func (x *migrationExec) estimate(ctx context.Context) {
	var total, bytes int64
	if x.opts.has("local") {
		_ = x.s.walkLocal(ctx, "", func(info storage.ObjectInfo) error {
			if storage.InferScope(info.Key).Subsystem == storage.SubsystemTmp {
				return nil
			}
			if name, _, _, err := x.s.mux.Locate(ctx, info.Key); err == nil && name == storage.BackendLocal {
				total++
				bytes += info.Size
			}
			return nil
		})
	}
	if x.opts.has("db") {
		for _, src := range dbBlobSources {
			var n, b int64
			if err := x.s.db.WithContext(ctx).Raw(fmt.Sprintf("SELECT COUNT(*), COALESCE(SUM(octet_length(t.%s)), 0) FROM %s t WHERE %s",
				src.Inline, src.Name, src.pendingWhere())).Row().Scan(&n, &b); err == nil {
				total += n
				bytes += b
			}
		}
	}
	x.cur.Estimated = true
	x.job.Total, x.job.TotalBytes = total, bytes
	_ = x.s.db.WithContext(ctx).Model(&model.StorageMigrationJob{}).Where("id = ?", x.job.ID).
		Updates(map[string]any{"total": total, "total_bytes": bytes}).Error
	_ = x.checkpoint(ctx, true)
}

func (x *migrationExec) fail(ctx context.Context, source, ref string, err error) {
	x.mu.Lock()
	x.failed++
	x.mu.Unlock()
	row := model.StorageMigrationFailure{JobID: x.job.ID, Source: source, Ref: trimRunes(ref, 1024), Error: trimRunes(err.Error(), 2000)}
	_ = x.s.db.WithContext(ctx).Create(&row).Error
}

func (x *migrationExec) count(done bool, bytes int64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if done {
		x.done++
		x.doneBytes += bytes
	} else {
		x.skipped++
	}
}

// migrateLocal 逐个迁移本地文件（按 key 顺序，并行上传；续传时从游标处开始，已经登记到 S3 的跳过）。
func (x *migrationExec) migrateLocal(ctx context.Context) error {
	type item struct{ info storage.ObjectInfo }
	work := make(chan item)
	inflight := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < x.opts.Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range work {
				migrated, err := x.s.migrateLocalKey(ctx, it.info, x.limit)
				switch {
				case err != nil:
					x.fail(ctx, "local", it.info.Key, err)
				default:
					x.count(migrated, it.info.Size)
				}
				mu.Lock()
				delete(inflight, it.info.Key)
				mu.Unlock()
			}
		}()
	}
	// 游标 = 还在传的最小 key（没有在传的时就是最后派发的 key）：续传时从这里开始不会漏（已迁的会被跳过）。
	setCursor := func(last string) {
		mu.Lock()
		low := ""
		for k := range inflight {
			if low == "" || k < low {
				low = k
			}
		}
		mu.Unlock()
		x.mu.Lock()
		if low != "" {
			x.cur.Local = low
		} else {
			x.cur.Local = last
		}
		x.mu.Unlock()
	}
	start := x.cur.Local
	var last string
	err := x.s.walkLocal(ctx, "", func(info storage.ObjectInfo) error {
		if info.Key < start {
			return nil
		}
		if storage.InferScope(info.Key).Subsystem == storage.SubsystemTmp {
			return nil
		}
		if name, _, _, err := x.s.mux.Locate(ctx, info.Key); err == nil && name != storage.BackendLocal {
			return nil // 已经迁移（续传 / 重复执行）
		}
		mu.Lock()
		inflight[info.Key] = true
		mu.Unlock()
		work <- item{info}
		last = info.Key
		setCursor(last)
		return x.checkpoint(ctx, false)
	})
	close(work)
	wg.Wait()
	if err == nil || errors.Is(err, errMigrationStopped) {
		setCursor(last)
	}
	if err == nil {
		x.mu.Lock()
		x.cur.Phase = "db"
		x.mu.Unlock()
	}
	_ = x.checkpoint(ctx, true)
	return err
}

// migrateLocalKey 迁移一个本地文件；migrated=false 表示按策略不迁（或是没被引用的文件），计为跳过。
func (s *StorageMigrationService) migrateLocalKey(ctx context.Context, info storage.ObjectInfo, limit *byteLimiter) (bool, error) {
	local := s.mux.Backend(storage.BackendLocal)
	st := s.mux.S3()
	if st == nil {
		return false, ErrMigrationNoS3
	}
	sc := storage.InferScope(info.Key)
	ct, wantSHA := "", ""
	switch sc.Subsystem {
	case storage.SubsystemFiles:
		var f struct {
			SceneCode string
			OwnerID   uint
			SHA256    string
			Mime      string
		}
		res := s.db.WithContext(ctx).Raw("SELECT scene_code, owner_id, sha256, mime FROM files WHERE storage_key = ? LIMIT 1", info.Key).Scan(&f)
		if res.Error != nil {
			return false, res.Error
		}
		if res.RowsAffected == 0 {
			return false, nil // 没有文件引用它：不迁（留给本地清理）
		}
		sc.Scene, sc.OwnerID, wantSHA, ct = f.SceneCode, f.OwnerID, f.SHA256, f.Mime
	case storage.SubsystemAppBlob:
		// app-blobs/<商品>/<sha256>
		if parts := strings.Split(info.Key, "/"); len(parts) == 3 && ValidContentHash(parts[2]) {
			wantSHA = parts[2]
		}
	}
	pol := s.policy.Effective(ctx, sc)
	if pol.Backend != storage.BackendS3 {
		return false, nil
	}
	// 第一遍：算 SHA-256（本地读，便宜），顺便取文件头判断类型。
	rc, err := local.Open(ctx, info.Key)
	if err != nil {
		return false, err
	}
	h := sha256.New()
	head := make([]byte, 512)
	n, _ := io.ReadFull(rc, head)
	h.Write(head[:n])
	_, err = io.Copy(h, rc)
	rc.Close()
	if err != nil {
		return false, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if wantSHA != "" && sum != wantSHA {
		return false, fmt.Errorf("本地文件的 SHA-256 与记录不一致（文件可能已损坏）：%s", sum)
	}
	if ct == "" {
		ct = http.DetectContentType(head[:n])
	}
	// 第二遍：上传（S3 按 SHA-256 校验），然后登记。
	rc, err = local.Open(ctx, info.Key)
	if err != nil {
		return false, err
	}
	opts := append(pol.PutOptions(), storage.WithScope(sc), storage.WithChecksumSHA256(sum), storage.WithContentType(ct))
	err = st.Put(ctx, info.Key, limit.reader(ctx, rc), info.Size, opts...)
	rc.Close()
	if err != nil {
		return false, err
	}
	if err := s.mux.Register(ctx, storage.ObjectRecord{Key: info.Key, Backend: storage.BackendS3, Size: info.Size, SHA256: sum,
		ContentType: ct, StorageClass: pol.StorageClass, Subsystem: sc.Subsystem, Scene: sc.Scene, OwnerID: sc.OwnerID}); err != nil {
		_ = st.Delete(context.WithoutCancel(ctx), info.Key)
		return false, err
	}
	_ = s.db.WithContext(ctx).Model(&model.StorageObject{}).Where("key = ?", info.Key).Update("migrated_at", time.Now()).Error
	// 迁移过程中文件被删掉了（删除走的是本地）：撤销这次迁移，不让它「复活」。
	if _, err := local.Stat(ctx, info.Key); errors.Is(err, storage.ErrNotFound) {
		_ = s.db.WithContext(ctx).Where("key = ?", info.Key).Delete(&model.StorageObject{}).Error
		s.mux.Forget(info.Key)
		_ = st.Delete(context.WithoutCancel(ctx), info.Key)
		return false, nil
	}
	return true, nil
}

// migrateDB 逐表迁移数据库里的内容（每张表按主键分批）。
func (x *migrationExec) migrateDB(ctx context.Context) error {
	for _, src := range dbBlobSources {
		if !x.s.blobs.ToObjects(ctx, src.Subsystem) {
			continue
		}
		for {
			type row struct {
				ID    uint
				Owner uint
				Data  []byte
			}
			var rows []row
			err := x.s.db.WithContext(ctx).Raw(fmt.Sprintf(
				"SELECT t.id AS id, COALESCE(%s, 0) AS owner, %s AS data FROM %s t WHERE %s AND t.id > ? ORDER BY t.id LIMIT 50",
				src.Owner, src.bytesExpr(), src.Name, src.pendingWhere()), x.cur.DB[src.Name]).Scan(&rows).Error
			if isMissingRelation(err) {
				break
			}
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			for _, r := range rows {
				migrated, err := x.s.migrateDBRow(ctx, src, r.ID, r.Owner, r.Data, x.limit)
				if err != nil {
					x.fail(ctx, src.Name, fmt.Sprintf("%s:%d", src.Name, r.ID), err)
				} else {
					x.count(migrated, int64(len(r.Data)))
				}
				x.mu.Lock()
				x.cur.DB[src.Name] = r.ID
				x.mu.Unlock()
			}
			if err := x.checkpoint(ctx, false); err != nil {
				return err
			}
		}
	}
	_ = x.checkpoint(ctx, true)
	return nil
}

// migrateDBRow 把一行的内容写成对象，再「key 仍为空且内容未变」时写回 key、清空字节列。
func (s *StorageMigrationService) migrateDBRow(ctx context.Context, src dbBlobSource, id, owner uint, data []byte, limit *byteLimiter) (bool, error) {
	key, ct, err := src.objectOf(owner, data)
	if err != nil {
		return false, err
	}
	limit.wait(ctx, int64(len(data)))
	if err := s.blobs.Put(ctx, src.Subsystem, key, data, ct, owner); err != nil {
		return false, err
	}
	_ = s.db.WithContext(ctx).Model(&model.StorageObject{}).Where("key = ?", key).Update("migrated_at", time.Now()).Error
	var empty any = []byte{}
	if src.Text {
		empty = ""
	}
	sum := md5.Sum(data)
	res := s.db.WithContext(ctx).Exec(fmt.Sprintf("UPDATE %s SET %s = ?, %s = ?, %s = ? WHERE id = ? AND %s = '' AND md5(%s) = ?",
		src.Name, src.KeyCol, src.SizeCol, src.Inline, src.KeyCol, src.Inline),
		key, int64(len(data)), empty, id, hex.EncodeToString(sum[:]))
	if res.Error != nil {
		return false, res.Error
	}
	// 这一行在迁移期间被改过：对象留着（内容寻址，没人引用时由对账清理），这次算跳过。
	return res.RowsAffected == 1, nil
}

// retryFailures 重新处理失败项（成功的删掉失败记录）。
func (x *migrationExec) retryFailures(ctx context.Context) error {
	var after uint
	for {
		var rows []model.StorageMigrationFailure
		if err := x.s.db.WithContext(ctx).Where("job_id = ? AND id > ?", x.job.ID, after).Order("id").Limit(100).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, f := range rows {
			after = f.ID
			migrated, err := x.s.retryOne(ctx, x.job.Kind, f, x.limit)
			if err != nil {
				_ = x.s.db.WithContext(ctx).Model(&f).Updates(map[string]any{"error": trimRunes(err.Error(), 2000),
					"attempts": gorm.Expr("attempts + 1")}).Error
				continue
			}
			_ = x.s.db.WithContext(ctx).Delete(&f).Error
			x.mu.Lock()
			x.failed--
			x.mu.Unlock()
			x.count(migrated, 0)
			if err := x.checkpoint(ctx, false); err != nil {
				return err
			}
		}
	}
}

func (s *StorageMigrationService) retryOne(ctx context.Context, kind string, f model.StorageMigrationFailure, limit *byteLimiter) (bool, error) {
	if kind == model.MigrationKindDeleteLocal {
		var o model.StorageObject
		if err := s.db.WithContext(ctx).Where("key = ?", f.Ref).First(&o).Error; err != nil {
			return false, err
		}
		return s.deleteLocalCopy(ctx, o)
	}
	if f.Source == "local" {
		info, err := s.mux.Backend(storage.BackendLocal).Stat(ctx, f.Ref)
		if errors.Is(err, storage.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		info.Key = f.Ref
		return s.migrateLocalKey(ctx, info, limit)
	}
	for _, src := range dbBlobSources {
		if src.Name != f.Source {
			continue
		}
		idStr := strings.TrimPrefix(f.Ref, src.Name+":")
		id, err := strconv.ParseUint(idStr, 10, 64)
		if err != nil {
			return false, err
		}
		var r struct {
			Owner uint
			Data  []byte
		}
		res := s.db.WithContext(ctx).Raw(fmt.Sprintf("SELECT COALESCE(%s, 0) AS owner, %s AS data FROM %s t WHERE t.id = ? AND %s",
			src.Owner, src.bytesExpr(), src.Name, src.pendingWhere()), id).Scan(&r)
		if res.Error != nil {
			return false, res.Error
		}
		if res.RowsAffected == 0 {
			return false, nil // 已经迁走或删掉了
		}
		return s.migrateDBRow(ctx, src, uint(id), r.Owner, r.Data, limit)
	}
	return false, fmt.Errorf("未知的来源 %s", f.Source)
}

// ---------- 删除本地副本 ----------

func (x *migrationExec) estimateDelete(ctx context.Context) {
	var n, b int64
	_ = x.s.db.WithContext(ctx).Model(&model.StorageObject{}).Where("backend = ? AND migrated_at IS NOT NULL", storage.BackendS3).
		Select("COUNT(*), COALESCE(SUM(size), 0)").Row().Scan(&n, &b)
	x.cur.Estimated, x.cur.Phase = true, "delete"
	x.job.Total, x.job.TotalBytes = n, b
	_ = x.s.db.WithContext(ctx).Model(&model.StorageMigrationJob{}).Where("id = ?", x.job.ID).
		Updates(map[string]any{"total": n, "total_bytes": b}).Error
	_ = x.checkpoint(ctx, true)
}

func (x *migrationExec) deleteLocal(ctx context.Context) error {
	for {
		var rows []model.StorageObject
		if err := x.s.db.WithContext(ctx).Where("id > ? AND backend = ? AND migrated_at IS NOT NULL", x.cur.Object, storage.BackendS3).
			Order("id").Limit(200).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			_ = x.checkpoint(ctx, true)
			return nil
		}
		for _, o := range rows {
			deleted, err := x.s.deleteLocalCopy(ctx, o)
			if err != nil {
				x.fail(ctx, "delete_local", o.Key, err)
			} else {
				x.count(deleted, o.Size)
			}
			x.mu.Lock()
			x.cur.Object = o.ID
			x.mu.Unlock()
		}
		if err := x.checkpoint(ctx, false); err != nil {
			return err
		}
	}
}

// deleteLocalCopy 核对 S3 上的对象与本地副本大小一致后删掉本地副本。
func (s *StorageMigrationService) deleteLocalCopy(ctx context.Context, o model.StorageObject) (bool, error) {
	local := s.mux.Backend(storage.BackendLocal)
	li, err := local.Stat(ctx, o.Key)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	ri, err := s.mux.S3().Stat(ctx, o.Key)
	if err != nil {
		return false, fmt.Errorf("S3 上没有找到这个对象，保留本地副本：%w", err)
	}
	if ri.Size != li.Size {
		return false, fmt.Errorf("S3 上的大小（%d）与本地（%d）不一致，保留本地副本", ri.Size, li.Size)
	}
	if err := local.Delete(ctx, o.Key); err != nil {
		return false, err
	}
	return true, nil
}

// ---------- 其它 ----------

// byteLimiter 简单的限速（rate=0 不限）。
type byteLimiter struct {
	rate  int64
	mu    sync.Mutex
	start time.Time
	sent  int64
}

func newByteLimiter(rate int64) *byteLimiter { return &byteLimiter{rate: rate, start: time.Now()} }

func (l *byteLimiter) wait(ctx context.Context, n int64) {
	if l == nil || l.rate <= 0 || n <= 0 {
		return
	}
	l.mu.Lock()
	l.sent += n
	due := l.start.Add(time.Duration(float64(l.sent) / float64(l.rate) * float64(time.Second)))
	l.mu.Unlock()
	if d := time.Until(due); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
		}
	}
}

func (l *byteLimiter) reader(ctx context.Context, r io.Reader) io.Reader {
	if l == nil || l.rate <= 0 {
		return r
	}
	return &limitedReader{r: r, l: l, ctx: ctx}
}

type limitedReader struct {
	r   io.Reader
	l   *byteLimiter
	ctx context.Context
}

func (lr *limitedReader) Read(p []byte) (int, error) {
	n, err := lr.r.Read(p)
	lr.l.wait(lr.ctx, int64(n))
	return n, err
}
