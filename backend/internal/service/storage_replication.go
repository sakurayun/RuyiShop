package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/secretbox"
	"github.com/pointshop/backend/internal/pkg/storage"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const cosSettingKey = "storage.cos-replication"
const replicaLock int64 = 817230194

var errReplicaSourceMissing = errors.New("源对象已不存在")

// COSReplicationSettings 副本配置独立于主存储，开启后不会改变上传位置。
type COSReplicationSettings struct {
	// Epoch 由服务端生成；切换目标后不能复用该桶上一次的追平结论。
	Epoch           string `json:"epoch,omitempty"`
	Enabled         bool   `json:"enabled"`
	Region          string `json:"region"`
	Bucket          string `json:"bucket"`
	Endpoint        string `json:"endpoint"`
	Prefix          string `json:"prefix"`
	PathStyle       bool   `json:"path_style"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	GrayPercent     int    `json:"gray_percent"`
	GrayUsers       []uint `json:"gray_users"`
}

type COSReplicationStatus struct {
	Enabled      bool                   `json:"enabled"`
	CaughtUp     bool                   `json:"caught_up"`
	ScanComplete bool                   `json:"scan_complete"`
	Pending      int64                  `json:"pending"`
	Failed       int64                  `json:"failed"`
	Synced       int64                  `json:"synced"`
	SyncedBytes  int64                  `json:"synced_bytes"`
	Transferring int64                  `json:"transferring"`
	Verifying    int64                  `json:"verifying"`
	Deleted      int64                  `json:"deleted"`
	Error        string                 `json:"error,omitempty"`
	Failures     []model.StorageReplica `json:"failures"`
}

type StorageReplicationService struct {
	db        *gorm.DB
	settings  *SettingService
	mux       *storage.Mux
	key       []byte
	mu        sync.RWMutex
	current   COSReplicationSettings
	target    string
	dest      *storage.S3Storage
	lastError string
}

func NewStorageReplication(db *gorm.DB, settings *SettingService, mux *storage.Mux, key []byte) *StorageReplicationService {
	s := &StorageReplicationService{db: db, settings: settings, mux: mux, key: append([]byte(nil), key...)}
	if r, ok := mux.Registry().(*StorageRegistry); ok {
		r.replication = s
	}
	mux.SetReadSelector(s)
	return s
}
func (s *StorageReplicationService) SetSecretKey(k []byte) { s.key = append([]byte(nil), k...) }

// readConfig 不走通用设置的 60 秒缓存，使多实例尽快遵守暂停与灰度回退。
func (s *StorageReplicationService) readConfig(ctx context.Context) (COSReplicationSettings, error) {
	return s.readConfigDB(s.db.WithContext(ctx))
}

func (s *StorageReplicationService) readConfigDB(db *gorm.DB) (COSReplicationSettings, error) {
	var rows []model.SystemSetting
	if err := db.Where("key = ?", cosSettingKey).Limit(1).Find(&rows).Error; err != nil {
		return COSReplicationSettings{}, err
	}
	var c COSReplicationSettings
	if len(rows) == 0 {
		return c, nil
	}
	if err := json.Unmarshal([]byte(rows[0].Value), &c); err != nil {
		return c, err
	}
	v, err := secretbox.Open(s.key, c.SecretAccessKey, cosSettingKey)
	c.SecretAccessKey = v
	return c, err
}
func (s *StorageReplicationService) View(ctx context.Context) (COSReplicationSettings, error) {
	c, e := s.readConfig(ctx)
	if c.SecretAccessKey != "" {
		c.SecretAccessKey = SecretUnchanged
	}
	return c, e
}
func (s *StorageReplicationService) snapshot() (COSReplicationSettings, string, *storage.S3Storage) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current, s.target, s.dest
}

func buildCOS(ctx context.Context, c COSReplicationSettings) (*storage.S3Storage, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
	if endpoint == "" {
		endpoint = "https://cos." + c.Region + ".myqcloud.com"
	}
	if c.Bucket == "" || c.Region == "" || c.AccessKeyID == "" || c.SecretAccessKey == "" {
		return nil, errors.New("请填写 COS 区域、存储桶、SecretId 和 SecretKey")
	}
	return storage.NewS3(ctx, storage.S3Config{Region: c.Region, Bucket: c.Bucket, Endpoint: endpoint, Prefix: c.Prefix, PathStyle: c.PathStyle, AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey, Compatible: true}, nil)
}
func (s *StorageReplicationService) identity(dest *storage.S3Storage) string {
	src := s.mux.S3()
	if src == nil || dest == nil {
		return ""
	}
	sum := sha256.Sum256([]byte(src.Fingerprint() + ":" + dest.Fingerprint()))
	return hex.EncodeToString(sum[:])
}

func replicaTarget(location, epoch string) string {
	if location == "" {
		return ""
	}
	h := sha256.Sum256([]byte(location + ":" + epoch))
	return hex.EncodeToString(h[:])
}
func (s *StorageReplicationService) Load(ctx context.Context) error {
	c, err := s.readConfig(ctx)
	var dest *storage.S3Storage
	if err == nil && c.Bucket != "" {
		dest, err = buildCOS(ctx, c)
	}
	target := replicaTarget(s.identity(dest), c.Epoch)
	if err == nil && c.Enabled && target == "" {
		err = errors.New("S3 主存储尚未启用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current, s.dest, s.target = c, dest, target
	s.lastError = ""
	if err != nil {
		s.dest = nil
		s.lastError = err.Error()
	}
	return err
}

func (s *StorageReplicationService) Save(ctx context.Context, in COSReplicationSettings, operator uint) (COSReplicationSettings, error) {
	old, err := s.readConfig(ctx)
	if err != nil {
		return in, err
	}
	if in.SecretAccessKey == SecretUnchanged {
		in.SecretAccessKey = old.SecretAccessKey
	}
	if in.SecretAccessKey == SecretClear {
		in.SecretAccessKey = ""
	}
	in.Epoch = old.Epoch
	oldDest, _ := buildCOS(ctx, old)
	newDest, _ := buildCOS(ctx, in)
	if s.identity(oldDest) != s.identity(newDest) || in.Epoch == "" {
		in.Epoch = rand.Text()
		if in.GrayPercent > 0 || len(in.GrayUsers) > 0 {
			return in, errors.New("切换复制目标时必须先清空灰度，重新扫描追平后再开启")
		}
	}
	if in.GrayPercent < 0 || in.GrayPercent > 100 {
		return in, errors.New("灰度比例必须为 0～100")
	}
	if !in.Enabled && (in.GrayPercent > 0 || len(in.GrayUsers) > 0) {
		return in, errors.New("暂停复制前请先把灰度比例和用户清单清空")
	}
	if in.Enabled {
		dest, e := buildCOS(ctx, in)
		if e != nil {
			return in, e
		}
		target := replicaTarget(s.identity(dest), in.Epoch)
		if target == "" {
			return in, errors.New("请先启用 S3 主存储")
		}
		// 同桶同路径会产生自复制，禁止使用主桶作为副本。
		if s.mux.S3().Fingerprint() == dest.Fingerprint() {
			return in, errors.New("COS 目标不能与 S3 主存储相同")
		}
		if in.GrayPercent > old.GrayPercent || addsGrayUsers(in.GrayUsers, old.GrayUsers) || ((in.GrayPercent > 0 || len(in.GrayUsers) > 0) && target != s.identityFromConfig(ctx, old)) {
			status, e := s.statusFor(ctx, target)
			if e != nil {
				return in, e
			}
			if !status.CaughtUp {
				return in, errors.New("历史扫描及副本校验尚未追平，不能扩大灰度")
			}
		}
	}
	sealed := in
	sealed.SecretAccessKey, err = secretbox.Seal(s.key, in.SecretAccessKey, cosSettingKey)
	if err != nil {
		return in, err
	}
	if err = s.settings.Set(ctx, cosSettingKey, sealed, operator, "S3 主写 / COS 后台副本"); err != nil {
		return in, err
	}
	if err = s.Load(ctx); err != nil {
		return in, err
	}
	return s.View(ctx)
}
func addsGrayUsers(a, b []uint) bool {
	old := map[uint]bool{}
	for _, v := range b {
		old[v] = true
	}
	for _, v := range a {
		if !old[v] {
			return true
		}
	}
	return false
}
func (s *StorageReplicationService) identityFromConfig(ctx context.Context, c COSReplicationSettings) string {
	d, e := buildCOS(ctx, c)
	if e != nil {
		return ""
	}
	return replicaTarget(s.identity(d), c.Epoch)
}

// enqueue 与对象登记共用事务，即使 worker 暂停，已经配置的副本也不漏增量。
func (s *StorageReplicationService) enqueue(tx *gorm.DB, key string) error {
	// 与配置更新串行化；另一个实例长时间复制时，也必须登记到最新目标。
	c, err := s.readConfigDB(tx.Clauses(clause.Locking{Strength: "SHARE"}))
	if err != nil {
		return err
	}
	if c.Bucket == "" {
		return nil
	}
	target := s.identityFromConfig(tx.Statement.Context, c)
	if target == "" {
		return nil
	}
	return tx.Exec(`INSERT INTO storage_replicas (target,key,generation,state,source_version,sha256,size,attempts,priority,error,next_attempt,created_at,updated_at)
 VALUES (?,?,1,'pending','','',0,0,100,'',NOW(),NOW(),NOW()) ON CONFLICT (target,key) DO UPDATE SET
 generation=storage_replicas.generation+1,state='pending',priority=100,attempts=0,error='',next_attempt=NOW(),updated_at=NOW()`, target, key).Error
}

func (s *StorageReplicationService) statusFor(ctx context.Context, target string) (COSReplicationStatus, error) {
	out := COSReplicationStatus{Failures: []model.StorageReplica{}}
	if target == "" {
		return out, nil
	}
	var scans []model.StorageReplicaScan
	if e := s.db.WithContext(ctx).Where("target = ?", target).Find(&scans).Error; e != nil {
		return out, e
	}
	if len(scans) > 0 {
		out.ScanComplete = scans[0].Complete
		out.Error = scans[0].LastError
	}
	var rows []struct {
		State string
		Count int64
		Bytes int64
	}
	if e := s.db.WithContext(ctx).Model(&model.StorageReplica{}).Select("state, COUNT(*) AS count, COALESCE(SUM(size),0) AS bytes").Where("target = ?", target).Group("state").Scan(&rows).Error; e != nil {
		return out, e
	}
	for _, r := range rows {
		switch r.State {
		case "synced":
			out.Synced = r.Count
			out.SyncedBytes = r.Bytes
		case "failed":
			out.Failed = r.Count
		case "pending":
			out.Pending = r.Count
		case "transferring":
			out.Transferring = r.Count
		case "verifying":
			out.Verifying = r.Count
		case "deleted":
			out.Deleted = r.Count
		}
	}
	if e := s.db.WithContext(ctx).Where("target = ? AND state = 'failed'", target).Order("updated_at DESC").Limit(20).Find(&out.Failures).Error; e != nil {
		return out, e
	}
	out.CaughtUp = out.ScanComplete && out.Pending == 0 && out.Failed == 0 && out.Transferring == 0 && out.Verifying == 0 && out.Error == ""
	return out, nil
}
func (s *StorageReplicationService) Status(ctx context.Context) (COSReplicationStatus, error) {
	if e := s.Load(ctx); e != nil {
		return COSReplicationStatus{Error: e.Error()}, nil
	}
	c, target, _ := s.snapshot()
	out, e := s.statusFor(ctx, target)
	out.Enabled = c.Enabled
	return out, e
}

func (s *StorageReplicationService) Cohort(ctx context.Context) bool {
	id := storage.ReaderID(ctx)
	if id == 0 {
		return false
	}
	loaded, target, dest := s.snapshot()
	c, err := s.readConfig(ctx)
	if err != nil || !c.Enabled || dest == nil || replicaTarget(s.identity(dest), c.Epoch) != target || c.Epoch != loaded.Epoch || c.Bucket != loaded.Bucket || c.Region != loaded.Region || c.Endpoint != loaded.Endpoint || c.Prefix != loaded.Prefix || c.PathStyle != loaded.PathStyle {
		return false
	}
	for _, v := range c.GrayUsers {
		if id == v {
			return true
		}
	}
	h := fnv.New32a()
	fmt.Fprintf(h, "cos-read-v1:%d", id)
	return int(h.Sum32()%100) < c.GrayPercent
}
func (s *StorageReplicationService) SelectRead(ctx context.Context, key string) storage.Storage {
	if !s.Cohort(ctx) {
		return nil
	}
	_, target, dest := s.snapshot()
	src := s.mux.S3()
	if src == nil || dest == nil || target == "" {
		return nil
	}
	// 直接查任务状态，不能使用 Mux 的十分钟位置缓存来判断副本是否最新。
	var rows []model.StorageReplica
	if e := s.db.WithContext(ctx).Where("target = ? AND key = ? AND state = 'synced'", target, key).Limit(1).Find(&rows).Error; e != nil || len(rows) == 0 {
		return nil
	}
	info, e := src.Stat(ctx, key)
	if e != nil || objectVersion(info) != rows[0].SourceVersion {
		return nil
	}
	replica, e := dest.Stat(ctx, key)
	if e != nil || replica.Size != rows[0].Size {
		return nil
	}
	return dest
}

func objectVersion(o storage.ObjectInfo) string {
	b, _ := json.Marshal([]any{o.ETag, o.Size, o.ModTime.UTC()})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Run 固定槽位循环；数据库锁让多个服务实例共享同一个并发上限。
func (s *StorageReplicationService) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for slot := 0; slot < maxTransferConcurrency; slot++ {
		wg.Add(1)
		go func(slot int) { defer wg.Done(); s.runSlot(ctx, slot) }(slot)
	}
	wg.Wait()
}
func (s *StorageReplicationService) runSlot(ctx context.Context, slot int) {
	for ctx.Err() == nil {
		err := s.stepSlot(ctx, slot)
		if err != nil {
			s.mu.Lock()
			s.lastError = err.Error()
			s.mu.Unlock()
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// Step 保留默认首槽位，便于单步维护和验证。
func (s *StorageReplicationService) Step(ctx context.Context) error {
	return s.stepSlot(ctx, 0)
}

// stepSlot 持有槽位锁与任务锁；连接丢失会取消传输，遗留任务可被重新领取。
func (s *StorageReplicationService) stepSlot(ctx context.Context, slot int) error {
	runtime, err := s.transferRuntime(ctx)
	if err != nil {
		return err
	}
	if slot < 0 || slot >= runtime.Concurrency {
		return nil
	}
	if err := s.Load(ctx); err != nil {
		return err
	}
	c, target, dest := s.snapshot()
	if !c.Enabled || dest == nil {
		return nil
	}
	src := s.mux.S3()
	if src == nil {
		return errors.New("S3 主存储不可用")
	}
	return s.db.WithContext(ctx).Transaction(func(lock *gorm.DB) error {
		var held bool
		if e := lock.Raw("SELECT pg_try_advisory_xact_lock(?)", replicaLock+int64(slot)).Scan(&held).Error; e != nil {
			return e
		}
		if !held {
			return nil
		}
		// 获得槽位后重新读参数，避免等待期间下调仍使用旧值。
		runtime, e := s.transferRuntime(ctx)
		if e != nil {
			return e
		}
		if slot >= runtime.Concurrency {
			return nil
		}
		// 下调时先排空高槽位，低槽位也不补充新任务，避免持续超出新上限。
		var draining bool
		if e := lock.Raw(`SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype='advisory' AND granted
		 AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
		 AND classid=0 AND objsubid=1 AND objid::bigint >= ? AND objid::bigint < ?)`, replicaLock+int64(runtime.Concurrency), replicaLock+maxTransferConcurrency).Scan(&draining).Error; e != nil {
			return e
		}
		if draining {
			return nil
		}
		var jobs []model.StorageReplica
		var scan model.StorageReplicaScan
		if e := s.db.WithContext(ctx).Where("target = ?", target).Limit(1).Find(&scan).Error; e != nil {
			return e
		}
		order := "priority DESC, updated_at ASC, id ASC"
		// 每五次至少给历史队列一次机会，持续新增也不会饿死历史补齐。
		if scan.Turns%5 == 4 {
			order = "priority ASC, updated_at ASC, id ASC"
		}
		// 入队使用数据库时间，领取和重试也使用同一时钟，避免多机时钟偏差延迟任务。
		if e := s.db.WithContext(ctx).Where("target = ? AND state IN ('pending','failed','transferring','verifying') AND next_attempt <= NOW()", target).Order(order).Limit(maxTransferConcurrency + 1).Find(&jobs).Error; e != nil {
			return e
		}
		// 每步扫描一页，让持续上传期间历史扫描也能前进。
		if e := s.scanTransferPage(ctx, src, target); e != nil {
			return e
		}
		if len(jobs) == 0 {
			return nil
		}
		var job model.StorageReplica
		for _, candidate := range jobs {
			// 负数任务 ID 与正数槽位锁使用互不重叠的命名空间。
			if e := lock.Raw("SELECT pg_try_advisory_xact_lock(?)", -int64(candidate.ID)).Scan(&held).Error; e != nil {
				return e
			}
			if !held {
				continue
			}
			// 候选查询后可能已被别的槽位处理完毕，取得锁后重新核对。
			var fresh []model.StorageReplica
			if e := s.db.WithContext(ctx).Where("id = ? AND state IN ('pending','failed','transferring','verifying') AND next_attempt <= NOW()", candidate.ID).Find(&fresh).Error; e != nil {
				return e
			}
			if len(fresh) > 0 {
				job = fresh[0]
				break
			}
		}
		if job.ID == 0 {
			return nil
		}
		workCtx, cancel := context.WithTimeout(ctx, 6*time.Hour)
		defer cancel()
		progress := &replicaProgress{db: s.db, job: job}
		progress.size.Store(job.Size)
		if e := s.db.WithContext(ctx).Model(&model.StorageReplica{}).Where("id = ? AND generation = ?", job.ID, job.Generation).Updates(map[string]any{"state": "transferring", "transferred_bytes": 0, "verified_bytes": 0, "started_at": time.Now(), "heartbeat_at": time.Now(), "error": ""}).Error; e != nil {
			return e
		}
		// 长文件传输期间保持锁连接活跃；锁连接丢失就取消本次传输，不确认副本。
		heartbeat := make(chan error, 1)
		go func() {
			ticker := time.NewTicker(3 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-workCtx.Done():
					heartbeat <- nil
					return
				case <-ticker.C:
					if e := lock.WithContext(workCtx).Exec("SELECT 1").Error; e != nil {
						cancel()
						heartbeat <- e
						return
					}
					if e := progress.flush(workCtx); e != nil {
						cancel()
						heartbeat <- e
						return
					}
				}
			}
		}()
		info, sum, err := copyVerifiedProgress(workCtx, src, dest, job.Key, progress)
		cancel()
		if e := <-heartbeat; e != nil {
			return e
		}
		now := time.Now()
		update := map[string]any{"updated_at": now, "heartbeat_at": now, "transferred_bytes": progress.transferred.Load(), "verified_bytes": progress.verified.Load()}
		if errors.Is(err, errReplicaSourceMissing) {
			update["state"] = "deleted"
			update["error"] = ""
		} else if err != nil {
			delay := time.Duration(1<<min(job.Attempts, 10)) * time.Second
			update["state"] = "failed"
			update["error"] = err.Error()
			update["attempts"] = job.Attempts + 1
			update["next_attempt"] = gorm.Expr("NOW() + (? * INTERVAL '1 second')", int64(delay/time.Second))
		} else {
			update["state"] = "synced"
			update["error"] = ""
			update["attempts"] = 0
			update["verified_at"] = now
			update["size"] = info.Size
			update["sha256"] = sum
			update["source_version"] = objectVersion(info)
		}
		if e := lock.Model(&model.StorageReplica{}).Where("id = ? AND generation = ?", job.ID, job.Generation).Updates(update).Error; e != nil {
			return e
		}
		return lock.Model(&model.StorageReplicaScan{}).Where("target = ?", target).Update("turns", gorm.Expr("turns + 1")).Error
	})
}

func (s *StorageReplicationService) scanPage(ctx context.Context, src *storage.S3Storage, target string) error {
	scan := model.StorageReplicaScan{Target: target}
	if e := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&scan).Error; e != nil {
		return e
	}
	if e := s.db.WithContext(ctx).Where("target = ?", target).First(&scan).Error; e != nil {
		return e
	}
	if scan.Complete && scan.CompletedAt != nil && time.Since(*scan.CompletedAt) < time.Hour {
		return nil
	}
	rows, next, err := src.ListPage(ctx, scan.Cursor)
	if err != nil {
		_ = s.db.WithContext(ctx).Model(&scan).Update("last_error", err.Error()).Error
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, o := range rows {
			// 对同名内容变更重新入队；失败项保留重试退避，避免扫描重置状态。
			if e := tx.Exec(`INSERT INTO storage_replicas (target,key,generation,state,source_version,sha256,size,attempts,error,next_attempt,created_at,updated_at)
    VALUES (?,?,1,'pending',?,'',?,0,'',NOW(),NOW(),NOW()) ON CONFLICT (target,key) DO UPDATE SET
    generation=storage_replicas.generation+1,state='pending',next_attempt=NOW(),updated_at=NOW()
    WHERE storage_replicas.state IN ('synced','deleted') AND storage_replicas.source_version <> excluded.source_version`, target, o.Key, objectVersion(o), o.Size).Error; e != nil {
				return e
			}
		}
		updates := map[string]any{"cursor": next, "complete": next == "", "last_error": ""}
		if next == "" {
			updates["completed_at"] = time.Now()
		}
		return tx.Model(&scan).Updates(updates).Error
	})
}

// copyVerified 流式复制并回读 SHA-256；不假设 COS 的 ETag 或 AWS checksum 扩展可互通。
func copyVerified(ctx context.Context, src, dst storage.Storage, key string) (storage.ObjectInfo, string, error) {
	return copyVerifiedProgress(ctx, src, dst, key, nil)
}
func copyVerifiedProgress(ctx context.Context, src, dst storage.Storage, key string, progress *replicaProgress) (storage.ObjectInfo, string, error) {
	before, err := src.Stat(ctx, key)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return before, "", errReplicaSourceMissing
		}
		return before, "", err
	}
	rc, err := src.Open(ctx, key)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return before, "", errReplicaSourceMissing
		}
		return before, "", err
	}
	h := sha256.New()
	var input io.Reader = rc
	if progress != nil {
		progress.size.Store(before.Size)
		if e := progress.flush(ctx); e != nil {
			rc.Close()
			return before, "", e
		}
		input = replicaProgressReader{Reader: rc, count: &progress.transferred}
	}
	err = dst.Put(ctx, key, io.TeeReader(input, h), before.Size, func(o *storage.PutOptions) {
		o.ContentType = before.ContentType
		o.CacheControl = before.CacheControl
		o.ContentDisposition = before.ContentDisposition
		o.ContentEncoding = before.ContentEncoding
		o.Metadata = before.Metadata
	})
	closeErr := rc.Close()
	if err != nil {
		return before, "", fmt.Errorf("复制目标写入失败: %w", err)
	}
	if closeErr != nil {
		return before, "", closeErr
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if before.ChecksumSHA256 != "" && before.ChecksumSHA256 != sum {
		return before, "", storage.ErrChecksumMismatch
	}
	if progress != nil {
		progress.phase.Store(1)
		if e := progress.flush(ctx); e != nil {
			return before, "", e
		}
	}
	verify, err := dst.Open(ctx, key)
	if err != nil {
		return before, "", fmt.Errorf("副本回读失败: %w", err)
	}
	vh := sha256.New()
	var verification io.Reader = verify
	if progress != nil {
		verification = replicaProgressReader{Reader: verify, count: &progress.verified}
	}
	n, err := io.Copy(vh, verification)
	ce := verify.Close()
	if err != nil {
		return before, "", err
	}
	if ce != nil {
		return before, "", ce
	}
	if n != before.Size || hex.EncodeToString(vh.Sum(nil)) != sum {
		return before, "", storage.ErrChecksumMismatch
	}
	after, err := src.Stat(ctx, key)
	if err != nil {
		return before, "", err
	}
	if objectVersion(before) != objectVersion(after) {
		return before, "", errors.New("复制期间源对象变化，等待重试")
	}
	return after, sum, nil
}

// Retry 立即重试失败项；已完成副本不重复传输。
func (s *StorageReplicationService) Retry(ctx context.Context) error {
	_, target, _ := s.snapshot()
	return s.db.WithContext(ctx).Model(&model.StorageReplica{}).Where("target = ? AND state = 'failed'", target).Update("next_attempt", gorm.Expr("NOW()")).Error
}
