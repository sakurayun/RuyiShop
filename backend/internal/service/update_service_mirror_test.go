package service

import (
	"strings"
	"testing"
)

// NV-11：开启下载加速时只有安装包走镜像，SHA256SUMS 始终从 GitHub 原站取；私有仓库（有 Token）两者都不改写。
func TestApplyDownloadURLsKeepsChecksumOnGitHub(t *testing.T) {
	const assetURL = "https://github.com/acme/pointshop/releases/download/v9.9.9/pointshop_linux_amd64.tar.gz"
	const sumsURL = "https://github.com/acme/pointshop/releases/download/v9.9.9/SHA256SUMS"
	rel := &ReleaseInfo{AssetURL: assetURL, SumsURL: sumsURL}
	withDefaults := func(us UpdateSettings) UpdateSettings {
		us.applyDefaults()
		return us
	}
	cases := []struct {
		name      string
		us        UpdateSettings
		wantAsset string
	}{
		{"mirror off", UpdateSettings{}, assetURL},
		{"https mirror", UpdateSettings{GithubMirrorEnabled: true, GithubMirror: "https://mirror.example"},
			"https://mirror.example/" + assetURL},
		{"http mirror", UpdateSettings{GithubMirrorEnabled: true, GithubMirror: "http://127.0.0.1:9"},
			"http://127.0.0.1:9/" + assetURL},
		{"default mirror", withDefaults(UpdateSettings{GithubMirrorEnabled: true}), DefaultGithubMirror + "/" + assetURL},
		{"private repo", UpdateSettings{GithubMirrorEnabled: true, GithubMirror: "https://mirror.example", GithubToken: "t"},
			assetURL},
	}
	for _, c := range cases {
		asset, sums := applyDownloadURLs(c.us, rel)
		if asset != c.wantAsset {
			t.Errorf("%s: asset = %q, want %q", c.name, asset, c.wantAsset)
		}
		if sums != sumsURL || !strings.HasPrefix(sums, "https://github.com/") {
			t.Errorf("%s: SHA256SUMS must stay on the GitHub origin, got %q", c.name, sums)
		}
	}
	if rel.AssetURL != assetURL || rel.SumsURL != sumsURL {
		t.Fatal("cached release must not be rewritten")
	}
}
