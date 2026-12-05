package storage

import (
	"context"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"strings"
)

// ListPage 使用持久化 continuation token，不把整个桶装入内存。
func (s *S3Storage) ListPage(ctx context.Context, cursor string) ([]ObjectInfo, string, error) {
	in := &s3.ListObjectsV2Input{Bucket: aws.String(s.cfg.Bucket), Prefix: aws.String(s.prefix), MaxKeys: aws.Int32(100)}
	if cursor != "" {
		in.ContinuationToken = aws.String(cursor)
	}
	out, err := s.client.ListObjectsV2(ctx, in)
	if err != nil {
		return nil, "", mapErr(err)
	}
	rows := make([]ObjectInfo, 0, len(out.Contents))
	for _, o := range out.Contents {
		info := ObjectInfo{Key: s.logicalKey(aws.ToString(o.Key)), Size: aws.ToInt64(o.Size), ETag: strings.Trim(aws.ToString(o.ETag), `"`)}
		if o.LastModified != nil {
			info.ModTime = *o.LastModified
		}
		rows = append(rows, info)
	}
	return rows, aws.ToString(out.NextContinuationToken), nil
}
