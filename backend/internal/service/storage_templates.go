package service

import (
	"encoding/json"
	"strings"
)

// StorageTemplate 后台「存储与 CDN」页里可复制的 AWS 配置。
type StorageTemplate struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Where string `json:"where"` // 在 AWS 控制台哪里粘贴
	Body  string `json:"body"`
	Notes string `json:"notes,omitempty"`
}

func prettyJSON(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

// StorageTemplates 按当前设置生成。
func StorageTemplates(st StorageSettings) []StorageTemplate {
	bucket := orStr(st.S3.Bucket, "<bucket>")
	prefix := strings.Trim(st.S3.Prefix, "/")
	objects := "arn:aws:s3:::" + bucket + "/*"
	if prefix != "" {
		objects = "arn:aws:s3:::" + bucket + "/" + prefix + "/*"
	}
	origins := st.CORSOrigins
	if len(origins) == 0 {
		origins = []string{"https://<你的网站域名>"}
	}
	dist := orStr(st.CloudFront.DistributionID, "<distribution-id>")

	iam := map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{
			{"Sid": "Objects", "Effect": "Allow", "Action": []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject",
				"s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"}, "Resource": objects},
			{"Sid": "Bucket", "Effect": "Allow", "Action": []string{"s3:ListBucket", "s3:GetBucketLocation", "s3:GetBucketCors",
				"s3:ListBucketMultipartUploads"}, "Resource": "arn:aws:s3:::" + bucket},
			{"Sid": "Invalidate", "Effect": "Allow", "Action": []string{"cloudfront:CreateInvalidation", "cloudfront:GetDistribution"},
				"Resource": "arn:aws:cloudfront::<account-id>:distribution/" + dist},
		},
	}
	cors := []map[string]any{{
		"AllowedOrigins": origins,
		"AllowedMethods": []string{"GET", "HEAD", "PUT"},
		"AllowedHeaders": []string{"*"},
		"ExposeHeaders":  []string{"ETag", "Content-Length", "Content-Range", "Content-Disposition"},
		"MaxAgeSeconds":  3600,
	}}
	oac := map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{{
			"Sid": "AllowCloudFrontOAC", "Effect": "Allow",
			"Principal": map[string]string{"Service": "cloudfront.amazonaws.com"},
			"Action":    "s3:GetObject", "Resource": objects,
			"Condition": map[string]any{"StringEquals": map[string]string{
				"AWS:SourceArn": "arn:aws:cloudfront::<account-id>:distribution/" + dist}},
		}},
	}
	tmpPrefix := "tmp/"
	if prefix != "" {
		tmpPrefix = prefix + "/tmp/"
	}
	lifecycle := map[string]any{"Rules": []map[string]any{
		{"ID": "abort-stale-multipart", "Status": "Enabled", "Filter": map[string]string{"Prefix": ""},
			"AbortIncompleteMultipartUpload": map[string]int{"DaysAfterInitiation": 8}},
		{"ID": "expire-tmp", "Status": "Enabled", "Filter": map[string]string{"Prefix": tmpPrefix},
			"Expiration": map[string]int{"Days": 2}},
	}}

	return []StorageTemplate{
		{Key: "iam", Title: "IAM 权限策略", Where: "IAM → 用户（或服务器角色）→ 添加内联策略 → JSON", Body: prettyJSON(iam),
			Notes: "只给这个桶的读写、分片上传、读取指标与刷新 CDN 缓存的权限。<account-id> 换成你的 AWS 账号 ID。"},
		{Key: "cors", Title: "桶 CORS", Where: "S3 → 桶 → 权限 → 跨源资源共享 (CORS)", Body: prettyJSON(cors),
			Notes: "网页端直传需要允许 PUT，并暴露 ETag（分片上传用）。"},
		{Key: "oac", Title: "桶策略（CloudFront OAC）", Where: "S3 → 桶 → 权限 → 存储桶策略", Body: prettyJSON(oac),
			Notes: "桶保持「阻止所有公开访问」，只允许这个 CloudFront 分发通过 OAC 读取。"},
		{Key: "lifecycle", Title: "生命周期规则", Where: "S3 → 桶 → 管理 → 生命周期规则（或 aws s3api put-bucket-lifecycle-configuration）",
			Body: prettyJSON(lifecycle), Notes: "8 天后清掉没完成的分片上传；tmp/ 下的临时文件 2 天后删除。正式文件的过期由系统自己清理，不要用生命周期删。"},
		{Key: "cloudfront", Title: "CloudFront 分发设置", Where: "CloudFront → 分发", Body: strings.Join([]string{
			"1. 源：这个 S3 桶，访问方式选「源访问控制设置（OAC）」，Origin Path 留空（或与上面的「CloudFront 路径前缀」一致）。",
			"2. 默认行为：查看器协议 Redirect HTTP to HTTPS；允许 GET, HEAD, OPTIONS；限制查看器访问 = 是，受信任密钥组选包含签名公钥的密钥组。",
			"3. 缓存策略：新建，查询字符串选「包括指定的」：response-content-disposition、response-content-type；标头不加；TTL 默认即可。",
			"4. 源请求策略：查询字符串「全部」（让 S3 收到 response-* 参数）。",
			"5. 响应标头策略：CORS，允许来源填网站域名，允许方法 GET/HEAD，暴露标头 Content-Length, Content-Range, Content-Disposition, ETag。",
			"6. 错误页面：403、404 的错误缓存最短 TTL 设为 0（撤销的分享、过期链接立即生效）。",
			"7. 备用域名：建议绑定自己的域名（如 cdn.example.com）并配 ACM 证书，国内访问比 *.cloudfront.net 稳定。",
			"8. 公钥：本地生成 RSA 2048 密钥对（openssl genrsa -out private.pem 2048; openssl rsa -pubout -in private.pem -out public.pem），",
			"   公钥上传到 CloudFront → 公钥，再建密钥组；公钥 ID 与 private.pem 内容填到上面。",
			"9. 可选：开启附加指标（缓存命中率、源站延迟），监控页会显示。",
		}, "\n")},
	}
}
