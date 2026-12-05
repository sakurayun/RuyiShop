package service

import (
	"context"
	"errors"

	"github.com/pointshop/backend/internal/pkg/storage"
)

// 客户端分片直传的收尾（通用文件、应用补丁文件共用）：
// 分片传到暂存 key（tmp/…）→ 以 S3 实际收到的分片为准合并 → 复制到最终 key（S3 复制时按 SHA-256 重算，
// 得到整文件校验值，不经过本机）→ 删掉暂存对象。

// stagedUpload 一个暂存的分片上传。
type stagedUpload struct {
	Staging  string // 暂存 key
	UploadID string // S3 分片上传 ID
	Final    string // 最终 key
	Size     int64
	Count    int
	PartLen  func(n int) int64 // 第 n 片（从 1 开始）应有的大小
}

// verifyParts 检查分片是否齐全、大小是否正确；不全返回 ErrUploadParts。
func (u stagedUpload) verifyParts(parts []storage.Part) error {
	var total int64
	for i, p := range parts {
		if int(p.Number) != i+1 || p.Size != u.PartLen(int(p.Number)) {
			return ErrUploadParts
		}
		total += p.Size
	}
	if len(parts) != u.Count || total != u.Size {
		return ErrUploadParts
	}
	return nil
}

// receivedParts 已经收到的分片序号（从 1 开始）。
func receivedParts(ctx context.Context, s3 *storage.S3Storage, staging, uploadID string) ([]int, error) {
	parts, err := s3.ListParts(ctx, staging, uploadID)
	if err != nil {
		return nil, err
	}
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		out = append(out, int(p.Number))
	}
	return out, nil
}

// completeStaged 合并（服务中断后重试时，已合并过就跳过）、复制到最终 key、校验，返回整文件 SHA-256。
// want 非空且不一致时删掉最终对象并返回 ErrUploadSHA256；分片不全返回 ErrUploadParts（会话可以续传）。
// 成功或校验失败后暂存对象都会删除。
func completeStaged(ctx context.Context, s3 *storage.S3Storage, u stagedUpload, want string, opts []storage.PutOption) (string, error) {
	bg := context.WithoutCancel(ctx)
	if info, err := s3.Stat(ctx, u.Staging); errors.Is(err, storage.ErrNotFound) {
		parts, err := s3.ListParts(ctx, u.Staging, u.UploadID)
		if err != nil {
			return "", err
		}
		if err := u.verifyParts(parts); err != nil {
			return "", err
		}
		if _, err := s3.CompleteMultipart(ctx, u.Staging, u.UploadID, parts); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	} else if info.Size != u.Size {
		_ = s3.Delete(bg, u.Staging)
		return "", ErrUploadSize
	}
	info, err := s3.Copy(ctx, u.Staging, u.Final, opts...)
	if err != nil {
		return "", err
	}
	_ = s3.Delete(bg, u.Staging)
	sum := info.ChecksumSHA256
	if sum == "" {
		// 没有整文件校验值（兼容存储，或 >5 GiB 只能分片复制）：回读一遍算出来。
		if sum, err = hashObject(ctx, s3, u.Final); err != nil {
			_ = s3.Delete(bg, u.Final)
			return "", err
		}
	}
	if want != "" && sum != want {
		_ = s3.Delete(bg, u.Final)
		return "", ErrUploadSHA256
	}
	return sum, nil
}
