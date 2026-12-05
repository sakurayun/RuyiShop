package service

import (
	"errors"
	"strings"
	"testing"
)

// NV-42：通知 link_url 只接受站内相对路径，其余在写库前拒绝。
func TestValidateNotificationLink(t *testing.T) {
	accept := []string{
		"",
		"/orders/PS20260101ABC",
		"/owner/mall/listing-review?review=12",
		"/owner/mall/products/7#detail",
		"/me/orders",
	}
	for _, link := range accept {
		if err := ValidateNotificationLink(link); err != nil {
			t.Errorf("site-relative link %q rejected: %v", link, err)
		}
	}
	reject := []string{
		"javascript:alert(1)",
		"JavaScript:void(0)",
		"data:text/html,hi",
		"vbscript:x",
		"https://evil.example/",
		"http://evil.example/",
		"//evil.example/path",
		"/\\evil.example",
		"\\\\evil.example",
		"/\t/evil.example",
		"/\n/evil.example",
		" /orders/x",
		"orders/x",
		"mailto:a@b.c",
		"/" + strings.Repeat("a", 600),
	}
	for _, link := range reject {
		if err := ValidateNotificationLink(link); !errors.Is(err, ErrNotificationLinkInvalid) {
			t.Errorf("link %q: want ErrNotificationLinkInvalid, got %v", link, err)
		}
	}
}

// Send 必须在解析收件人、写任何行之前拒绝非法链接（这里 db 为 nil，走到查库就会 panic）。
func TestNotificationSendRejectsUnsafeLinkBeforeWrite(t *testing.T) {
	svc := &NotificationService{}
	for _, link := range []string{"javascript:alert(document.domain)", "//evil.example", "https://evil.example"} {
		n, err := svc.Send(NotificationSendInput{
			Target:  RecipientTarget{All: true},
			Title:   "t",
			Content: "c",
			LinkURL: link,
		})
		if !errors.Is(err, ErrNotificationLinkInvalid) || n != 0 {
			t.Fatalf("link %q: want (0, ErrNotificationLinkInvalid), got (%d, %v)", link, n, err)
		}
	}
}
