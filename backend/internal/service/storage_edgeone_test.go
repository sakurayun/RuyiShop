package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/config"
)

func TestStorageEdgeOneOverridesLegacyCDN(t *testing.T) {
	s := &StorageSettingsService{file: config.Storage{S3: config.StorageS3{Region: "ap-hongkong", Bucket: "bucket-123", Endpoint: "https://cos.ap-hongkong.myqcloud.com"}, EdgeOne: config.StorageEdgeOne{Domain: "assets.example.com", SecretKey: "edgeSecret123456", TTLSeconds: 86400}}}
	st, err := s.effective(StorageSettings{CloudFront: StorageCloudFrontSettings{Enabled: true, Domain: "old.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if st.CloudFront.Enabled {
		t.Fatal("腾讯存储仍启用了 AWS CDN")
	}
	b, err := BuildS3Backend(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	if b.CDN() == nil || b.CDN().Provider() != "edgeone" {
		t.Fatal("未启用 EdgeOne")
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), "edgeSecret") {
		t.Fatal("JSON 泄漏密钥")
	}
}
