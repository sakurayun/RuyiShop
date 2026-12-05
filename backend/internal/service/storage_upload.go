package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// 通用文件的客户端直传：
//  1. POST /file-uploads 开始：按场景校验后返回单次 PUT 的签名地址（带 SHA-256，S3 校验整份内容；
//     兼容存储不一定校验，完成时服务端回读核对——测试连接确认过当前存储会校验时才改为采用存储报的值，见 finishUpload），
//     或者分片上传会话（对象先写到 tmp/up/<会话>，每片带 SHA-256 由 S3 校验）；本地存储 / 不允许直传时返回 proxy，
//     客户端改走原来的 POST /files。
//  2. 分片：POST /file-uploads/:id/parts 批量签分片地址；连不上 S3 的客户端可以 PUT /file-uploads/:id/parts/:n 由服务端代传。
//  3. POST /file-uploads/:id/complete：以 S3 的 ListParts 为准合并，复制到正式 key（S3 复制时算出整文件 SHA-256），
//     读文件头判断类型、图片尺寸，走与上传相同的去重落库。分片上传的完成在后台进行，客户端轮询 GET /file-uploads/:id。

var (
	ErrUploadSession  = errors.New("上传会话不存在或已结束")
	ErrUploadExpired  = errors.New("上传会话已过期，请重新上传")
	ErrUploadSize     = errors.New("文件大小与声明的不一致")
	ErrUploadParts    = errors.New("还有分片没有上传完成")
	ErrUploadSHA256   = errors.New("文件校验失败（SHA-256 不一致）")
	ErrUploadPartSize = errors.New("分片大小不对")
)

// maxUploadParts S3 每个分片上传最多 10000 片。
const maxUploadParts = 10000

// DirectUploadInput 开始直传。
type DirectUploadInput struct {
	Scene     string `json:"scene"`
	Filename  string `json:"filename"`
	Size      int64  `json:"size"`
	Mime      string `json:"mime"`
	SHA256    string `json:"sha256"` // 整文件 SHA-256（十六进制）；单次上传必须给
	OwnerType string `json:"owner_type"`
	// RequestedMerchantID 请求头 X-Merchant-Id（handler 填，不从请求体读）；店铺交付场景按它绑定归属店铺（S6）。
	RequestedMerchantID uint `json:"-"`
}

// DirectUploadView 直传会话。
type DirectUploadView struct {
	UploadID  string            `json:"upload_id,omitempty"`
	Mode      string            `json:"mode"` // proxy / single / multipart
	State     string            `json:"state,omitempty"`
	URL       string            `json:"url,omitempty"`
	Method    string            `json:"method,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	PartSize  int64             `json:"part_size,omitempty"`
	PartCount int               `json:"part_count,omitempty"`
	Received  []int             `json:"received,omitempty"`
	ExpiresIn int               `json:"expires_in,omitempty"`
	Error     string            `json:"error,omitempty"`
	File      *model.File       `json:"file,omitempty"`
}

// UploadPartURL 一片的上传地址。
type UploadPartURL struct {
	N         int               `json:"n"`
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresIn int               `json:"expires_in"`
}

// UploadPartRequest 要签的一片：n 从 1 开始，sha256 为这一片的十六进制 SHA-256（S3 校验）。
type UploadPartRequest struct {
	N      int    `json:"n"`
	SHA256 string `json:"sha256"`
}

// s3Backend 直传只走 S3。
func (s *FileService) s3Backend() *storage.S3Storage {
	if s.mux == nil {
		return nil
	}
	return s.mux.S3()
}

func validSHA256Hex(v string) bool {
	if len(v) != 64 {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}

// planParts 分片大小：至少场景的分片大小，且片数不超过 10000（按 MiB 取整）。
func planParts(size, partSize int64) (int64, int) {
	if partSize < 5<<20 {
		partSize = 5 << 20
	}
	if need := (size + maxUploadParts - 1) / maxUploadParts; need > partSize {
		partSize = (need + (1 << 20) - 1) / (1 << 20) * (1 << 20)
	}
	count := int((size + partSize - 1) / partSize)
	if count < 1 {
		count = 1
	}
	return partSize, count
}

func partLen(u *model.StorageUpload, n int) int64 {
	if n < u.PartCount {
		return u.PartSize
	}
	return u.Size - u.PartSize*int64(u.PartCount-1)
}

func ttlSeconds(d time.Duration) int { return int(d / time.Second) }

// InitDirectUpload 开始直传。
func (s *FileService) InitDirectUpload(ctx context.Context, uid uint, in DirectUploadInput) (*DirectUploadView, error) {
	scene, err := s.scene.GetByCode(in.Scene)
	if err != nil {
		return nil, err
	}
	if err := s.CheckUpload(scene, uid); err != nil {
		return nil, err
	}
	merchantID, err := s.resolveUploadMerchant(scene, uid, in.RequestedMerchantID)
	if err != nil {
		return nil, err
	}
	if in.Size <= 0 {
		return nil, ErrUploadSize
	}
	if in.Size > scene.MaxBytes {
		return nil, ErrFileTooLarge
	}
	name := filepath.Base(strings.TrimSpace(in.Filename))
	ext := strings.ToLower(filepath.Ext(name))
	if !extAllowed(scene, ext) {
		return nil, ErrExtNotAllowed
	}
	mime := strings.TrimSpace(strings.SplitN(in.Mime, ";", 2)[0])
	if mime != "" && !mimeAllowed(scene, mime) {
		return nil, ErrMimeNotAllowed
	}
	if mime == "" {
		mime = "application/octet-stream"
	}
	pol := s.policyOf(ctx, scene)
	s3 := s.s3Backend()
	if !pol.DirectUpload || pol.Backend != storage.BackendS3 || s3 == nil {
		return &DirectUploadView{Mode: "proxy"}, nil // 客户端改走 POST /files，在那里计上传额度
	}
	if err := s.takeUploadQuota(ctx, scene, uid); err != nil {
		return nil, err
	}
	sum := strings.ToLower(strings.TrimSpace(in.SHA256))
	if sum != "" && !validSHA256Hex(sum) {
		return nil, ErrUploadSHA256
	}
	key, err := s.newFileKey(ctx, scene, ext)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	u := model.StorageUpload{ID: uuid.NewString(), Purpose: model.UploadPurposeFile, UserID: uid, SceneCode: scene.Code,
		Subsystem: storage.SubsystemFiles, ObjectKey: key, Size: in.Size, SHA256Declared: sum, Mime: mime, Filename: name,
		OwnerType: in.OwnerType, MerchantID: merchantID, State: model.UploadStateUploading, ExpiresAt: now.Add(7 * 24 * time.Hour)}
	// 对象的 Content-Type 由服务端按扩展名决定（见 directUploadObjectMIME），客户端声明的 mime 只用于场景白名单预检。
	putOpts := append(pol.PutOptions(), storage.WithContentType(directUploadObjectMIME(ext)), storage.WithScope(fileScope(scene, uid)))
	view := &DirectUploadView{UploadID: u.ID, State: u.State, ExpiresIn: ttlSeconds(pol.UploadURLTTL)}
	if sum != "" && in.Size <= pol.SinglePutMax {
		u.Mode = model.UploadModeSingle
		u.ExpiresAt = now.Add(pol.UploadURLTTL + time.Hour)
		req, err := s3.PresignPut(ctx, key, in.Size, pol.UploadURLTTL, append(putOpts, storage.WithChecksumSHA256(sum))...)
		if err != nil {
			return nil, err
		}
		view.Mode, view.URL, view.Method, view.Headers = "single", req.URL, req.Method, req.Headers
	} else {
		u.Mode = model.UploadModeMultipart
		u.StagingKey = "tmp/up/" + u.ID
		u.PartSize, u.PartCount = planParts(in.Size, pol.PartSize)
		id, err := s3.CreateMultipart(ctx, u.StagingKey, putOpts...)
		if err != nil {
			return nil, err
		}
		u.S3UploadID = id
		view.Mode, view.PartSize, view.PartCount, view.Received = "multipart", u.PartSize, u.PartCount, []int{}
	}
	if err := s.db.WithContext(ctx).Create(&u).Error; err != nil {
		if u.Mode == model.UploadModeMultipart {
			_ = s3.AbortMultipart(context.WithoutCancel(ctx), u.StagingKey, u.S3UploadID)
		}
		return nil, err
	}
	return view, nil
}

// uploadOf 取会话（只能操作自己的）。
func (s *FileService) uploadOf(ctx context.Context, uid uint, id string) (*model.StorageUpload, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrUploadSession
	}
	var u model.StorageUpload
	err := s.db.WithContext(ctx).Where("id = ? AND user_id = ? AND purpose = ?", id, uid, model.UploadPurposeFile).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrUploadSession
	}
	return &u, err
}

func (s *FileService) uploadPolicy(ctx context.Context, u *model.StorageUpload) (StoragePolicy, *model.FileScene, error) {
	scene, err := s.scene.GetByCode(u.SceneCode)
	if err != nil {
		return StoragePolicy{}, nil, err
	}
	return s.policyOf(ctx, scene), scene, nil
}

// SignUploadParts 给分片签上传地址（一次最多 100 片）。
func (s *FileService) SignUploadParts(ctx context.Context, uid uint, id string, parts []UploadPartRequest) ([]UploadPartURL, error) {
	u, err := s.uploadOf(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	if u.Mode != model.UploadModeMultipart || u.State != model.UploadStateUploading {
		return nil, ErrUploadSession
	}
	if time.Now().After(u.ExpiresAt) {
		return nil, ErrUploadExpired
	}
	if len(parts) == 0 || len(parts) > 100 {
		return nil, errors.New("一次签 1–100 个分片")
	}
	s3 := s.s3Backend()
	if s3 == nil {
		return nil, ErrUploadSession
	}
	pol, _, err := s.uploadPolicy(ctx, u)
	if err != nil {
		return nil, err
	}
	out := make([]UploadPartURL, 0, len(parts))
	var total int64
	for _, p := range parts {
		if p.N < 1 || p.N > u.PartCount {
			return nil, fmt.Errorf("分片编号 %d 超出范围", p.N)
		}
		sum := strings.ToLower(strings.TrimSpace(p.SHA256))
		if !validSHA256Hex(sum) {
			return nil, ErrUploadSHA256
		}
		size := partLen(u, p.N)
		req, err := s3.PresignPart(ctx, u.StagingKey, u.S3UploadID, int32(p.N), size, sum, pol.UploadURLTTL)
		if err != nil {
			return nil, err
		}
		total += size
		out = append(out, UploadPartURL{N: p.N, URL: req.URL, Method: req.Method, Headers: req.Headers, ExpiresIn: ttlSeconds(pol.UploadURLTTL)})
	}
	return out, nil
}

// UploadPartProxy 服务端代传一片（客户端直连 S3 失败时的兜底）。body 最多读 size 字节并校验 SHA-256。
func (s *FileService) UploadPartProxy(ctx context.Context, uid uint, id string, n int, body io.Reader, sum string) error {
	u, err := s.uploadOf(ctx, uid, id)
	if err != nil {
		return err
	}
	if u.Mode != model.UploadModeMultipart || u.State != model.UploadStateUploading {
		return ErrUploadSession
	}
	if n < 1 || n > u.PartCount {
		return fmt.Errorf("分片编号 %d 超出范围", n)
	}
	sum = strings.ToLower(strings.TrimSpace(sum))
	if !validSHA256Hex(sum) {
		return ErrUploadSHA256
	}
	s3 := s.s3Backend()
	if s3 == nil {
		return ErrUploadSession
	}
	want := partLen(u, n)
	data, err := io.ReadAll(io.LimitReader(body, want+1))
	if err != nil {
		return err
	}
	if int64(len(data)) != want {
		return ErrUploadPartSize
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != sum {
		return ErrUploadSHA256
	}
	_, err = s3.UploadPart(ctx, u.StagingKey, u.S3UploadID, int32(n), bytes.NewReader(data), want, sum)
	return err
}

// GetDirectUpload 会话状态（分片会话带上已收到的分片，断点续传用）。
func (s *FileService) GetDirectUpload(ctx context.Context, uid uint, id string) (*DirectUploadView, error) {
	u, err := s.uploadOf(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	return s.uploadView(ctx, u)
}

func (s *FileService) uploadView(ctx context.Context, u *model.StorageUpload) (*DirectUploadView, error) {
	v := &DirectUploadView{UploadID: u.ID, Mode: u.Mode, State: u.State, PartSize: u.PartSize, PartCount: u.PartCount, Error: u.Error}
	switch {
	case u.State == model.UploadStateDone && u.ResultFileID != 0:
		f, err := s.Get(u.ResultFileID)
		if err != nil {
			return nil, err
		}
		f.URL = fileURLOf(f.PublicID)
		v.File = f
	case u.State == model.UploadStateUploading && u.Mode == model.UploadModeMultipart:
		if s3 := s.s3Backend(); s3 != nil {
			parts, err := s3.ListParts(ctx, u.StagingKey, u.S3UploadID)
			if err != nil {
				return nil, err
			}
			v.Received = make([]int, 0, len(parts))
			for _, p := range parts {
				v.Received = append(v.Received, int(p.Number))
			}
		}
	}
	return v, nil
}

// completeAsyncAbove 分片上传超过这个大小时在后台完成（复制大对象要一会儿），客户端轮询。
const completeAsyncAbove = 256 << 20

// CompleteDirectUpload 完成直传。
func (s *FileService) CompleteDirectUpload(ctx context.Context, uid uint, id string) (*DirectUploadView, error) {
	u, err := s.uploadOf(ctx, uid, id)
	if err != nil {
		return nil, err
	}
	switch u.State {
	case model.UploadStateDone, model.UploadStateCompleting:
		return s.uploadView(ctx, u)
	case model.UploadStateUploading:
	default:
		return nil, ErrUploadSession
	}
	res := s.db.WithContext(ctx).Model(&model.StorageUpload{}).Where("id = ? AND state = ?", u.ID, model.UploadStateUploading).
		Updates(map[string]any{"state": model.UploadStateCompleting, "updated_at": time.Now()})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return s.GetDirectUpload(ctx, uid, id)
	}
	u.State = model.UploadStateCompleting
	if u.Mode == model.UploadModeMultipart && u.Size > completeAsyncAbove {
		go func() {
			bg, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			if _, err := s.finishUpload(bg, u); err != nil {
				logger.L.Warn("finish direct upload", "id", u.ID, "err", err)
			}
		}()
		return &DirectUploadView{UploadID: u.ID, Mode: u.Mode, State: u.State}, nil
	}
	f, err := s.finishUpload(ctx, u)
	if err != nil {
		return nil, err
	}
	return &DirectUploadView{UploadID: u.ID, Mode: u.Mode, State: model.UploadStateDone, File: f}, nil
}

// finishUpload 合并 / 校验 / 落库；失败时会话记为 failed 并清理对象。
func (s *FileService) finishUpload(ctx context.Context, u *model.StorageUpload) (f *model.File, err error) {
	defer func() {
		state, msg := model.UploadStateDone, ""
		updates := map[string]any{"updated_at": time.Now()}
		switch {
		case errors.Is(err, ErrUploadParts):
			// 分片还没传完：会话保持上传中，客户端补传后再完成。
			state = model.UploadStateUploading
		case err != nil:
			state, msg = model.UploadStateFailed, err.Error()
			if len(msg) > 500 {
				msg = msg[:500]
			}
		default:
			now := time.Now()
			updates["completed_at"] = &now
			updates["result_file_id"] = f.ID
			updates["sha256_actual"] = f.SHA256
		}
		updates["state"], updates["error"] = state, msg
		_ = s.db.WithContext(context.WithoutCancel(ctx)).Model(&model.StorageUpload{}).Where("id = ?", u.ID).Updates(updates).Error
	}()
	s3 := s.s3Backend()
	if s3 == nil {
		return nil, errors.New("S3 未启用")
	}
	cleanup := func(keys ...string) {
		bg := context.WithoutCancel(ctx)
		for _, k := range keys {
			_ = s3.Delete(bg, k)
		}
	}
	scene, err := s.scene.GetByCode(u.SceneCode)
	if err != nil {
		return nil, err
	}
	pol := s.policyOf(ctx, scene)
	sum := u.SHA256Declared
	switch u.Mode {
	case model.UploadModeSingle:
		info, err := s3.Stat(ctx, u.ObjectKey)
		if errors.Is(err, storage.ErrNotFound) {
			return nil, ErrUploadParts
		}
		if err != nil {
			return nil, err
		}
		if info.Size != u.Size {
			cleanup(u.ObjectKey)
			return nil, ErrUploadSize
		}
		// 声明的 SHA-256 会成为跨用户去重的内容身份（NV-22），必须是这份字节真实的值。
		// 兼容存储不一定校验签名里的 x-amz-checksum-sha256，有的还会把客户端带来的值原样存下、在 HEAD 里返回
		// （gofakes3 就是这样），只看 HEAD 与「存储确认过」无法区分。所以只有当前 S3 设置经测试连接确认
		// 「存储会拒绝与校验值不符的预签名 PUT」（storage_checksum_trust.go，按设置指纹），且 HEAD 报了与声明一致的值时，
		// 才信任它；其余情况（没确认、HEAD 没报或报的不一致）一律回读计算（与 completeStaged 没有整对象校验值时相同），
		// 不一致就拒绝并删除对象。
		trusted := sum != "" && info.ChecksumSHA256 == sum && storeEnforcesChecksum(ctx, s.db, s3)
		if !trusted {
			got, err := hashObject(ctx, s3, u.ObjectKey)
			if err != nil {
				cleanup(u.ObjectKey)
				return nil, err
			}
			if got != sum {
				cleanup(u.ObjectKey)
				return nil, ErrUploadSHA256
			}
		}
	case model.UploadModeMultipart:
		st := stagedUpload{Staging: u.StagingKey, UploadID: u.S3UploadID, Final: u.ObjectKey, Size: u.Size, Count: u.PartCount,
			PartLen: func(n int) int64 { return partLen(u, n) }}
		objMime := directUploadObjectMIME(filepath.Ext(u.Filename))
		if sum, err = completeStaged(ctx, s3, st, sum, append(pol.PutOptions(), storage.WithContentType(objMime))); err != nil {
			return nil, err
		}
	}
	// 内容类型以文件头为准（与服务端上传同一规则）。
	head, err := s3.OpenRange(ctx, u.ObjectKey, 0, 512)
	if err != nil {
		return nil, err
	}
	sniff, _ := io.ReadAll(head)
	head.Close()
	mime := strings.SplitN(sniffUploadMIME(u.Filename, sniff), ";", 2)[0]
	if !mimeAllowed(scene, mime) {
		cleanup(u.ObjectKey)
		return nil, ErrMimeNotAllowed
	}
	// S6：会话最长保留 7 天，完成时再确认上传者仍是归属店铺的写成员（中途被移出 / 降级的不能再往这家店落文件）。
	if mid := merchantColumn(scene.Code, u.MerchantID); mid != nil {
		ok, err := CanAccessMerchant(s.db.WithContext(ctx), u.UserID, *mid, MerchantActionWrite)
		if err != nil {
			return nil, err
		}
		if !ok {
			cleanup(u.ObjectKey)
			return nil, ErrUploadMerchantForbidden
		}
	}
	if err := s.mux.Register(ctx, storage.ObjectRecord{Key: u.ObjectKey, Backend: storage.BackendS3, Size: u.Size, SHA256: sum,
		ContentType: mime, StorageClass: pol.StorageClass, Subsystem: storage.SubsystemFiles, Scene: scene.Code, OwnerID: u.UserID}); err != nil {
		cleanup(u.ObjectKey)
		return nil, err
	}
	// sum 此时已由存储或本机确认（单次 PUT 见上；分片由 completeStaged 复制时重算或回读）。
	return s.commit(ctx, &model.File{SceneCode: scene.Code, Filename: u.Filename, Mime: mime, Size: u.Size, SHA256: sum,
		SHA256Verified: true, OwnerID: u.UserID, OwnerType: u.OwnerType, MerchantID: merchantColumn(scene.Code, u.MerchantID)}, u.ObjectKey)
}

// hashObject 回读对象算 SHA-256（存储不返回整文件校验值时）。
func hashObject(ctx context.Context, st storage.Storage, key string) (string, error) {
	rc, err := st.Open(ctx, key)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	h := sha256.New()
	if _, err := io.Copy(h, rc); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// AbortDirectUpload 取消直传：放弃分片上传、删掉已经传上去的对象。
func (s *FileService) AbortDirectUpload(ctx context.Context, uid uint, id string) error {
	u, err := s.uploadOf(ctx, uid, id)
	if err != nil {
		return err
	}
	if u.State != model.UploadStateUploading {
		return nil
	}
	s.cleanupUpload(ctx, u)
	return s.db.WithContext(ctx).Model(&model.StorageUpload{}).Where("id = ? AND state = ?", u.ID, model.UploadStateUploading).
		Updates(map[string]any{"state": model.UploadStateAborted, "updated_at": time.Now()}).Error
}

func (s *FileService) cleanupUpload(ctx context.Context, u *model.StorageUpload) {
	s3 := s.s3Backend()
	if s3 == nil {
		return
	}
	bg := context.WithoutCancel(ctx)
	if u.Mode == model.UploadModeMultipart {
		_ = s3.AbortMultipart(bg, u.StagingKey, u.S3UploadID)
		_ = s3.Delete(bg, u.StagingKey)
	}
	// 对象没人登记才删：完成过程中进程退出时，对象可能已经登记给了文件（留给存储对账处理）。
	var n int64
	if err := s.db.WithContext(bg).Model(&model.StorageObject{}).Where("key = ?", u.ObjectKey).Count(&n).Error; err == nil && n == 0 {
		_ = s3.Delete(bg, u.ObjectKey)
	}
}

// StartUploadSweeper 定时清理过期的直传会话（启动时一次，之后按间隔）。
func (s *FileService) StartUploadSweeper(ctx context.Context, interval time.Duration) {
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			if n, err := s.SweepDirectUploads(ctx); err != nil {
				logger.L.Warn("file-upload: sweep", "err", err)
			} else if n > 0 {
				logger.L.Info("file-upload: expired sessions cleaned", "count", n)
			}
			// 头像场景里超过 7 天、没有被任何用户头像引用的文件（NV-60，见 file_avatar.go）。
			if n, err := s.SweepOrphanAvatars(ctx, time.Now()); err != nil {
				logger.L.Warn("file-upload: sweep orphan avatars", "err", err)
			} else if n > 0 {
				logger.L.Info("file-upload: orphan avatars removed", "count", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// SweepDirectUploads 清理过期的直传会话（上传中但过了有效期的），以及卡在 completing 超过一小时的。
func (s *FileService) SweepDirectUploads(ctx context.Context) (int, error) {
	var rows []model.StorageUpload
	now := time.Now()
	if err := s.db.WithContext(ctx).Where("purpose = ? AND ((state = ? AND expires_at < ?) OR (state = ? AND updated_at < ?))",
		model.UploadPurposeFile, model.UploadStateUploading, now, model.UploadStateCompleting, now.Add(-time.Hour)).
		Limit(500).Find(&rows).Error; err != nil {
		return 0, err
	}
	for i := range rows {
		s.cleanupUpload(ctx, &rows[i])
		_ = s.db.WithContext(ctx).Model(&model.StorageUpload{}).Where("id = ?", rows[i].ID).
			Updates(map[string]any{"state": model.UploadStateExpired, "updated_at": now}).Error
	}
	return len(rows), nil
}
