package mailcode

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"testing"
	"time"
)

func TestSMTPDeliveryReplies(t *testing.T) {
	for _, reject := range []string{"", "AUTH", "MAIL", "RCPT", "DATA", "BODY"} {
		t.Run("reject_"+reject, func(t *testing.T) {
			server, conn := net.Pipe()
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			messages := make(chan string, 1)
			go func() {
				defer server.Close()
				r := bufio.NewReader(server)
				fmt.Fprint(server, "220 localhost ESMTP\r\n")
				var body strings.Builder
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					command := strings.Fields(line)[0]
					if command == reject {
						fmt.Fprint(server, "550 simulated provider rejection\r\n")
						continue
					}
					switch command {
					case "*":
						fmt.Fprint(server, "501 authentication cancelled\r\n")
					case "EHLO":
						fmt.Fprint(server, "250-localhost\r\n250 AUTH PLAIN\r\n")
					case "AUTH":
						fmt.Fprint(server, "235 authenticated\r\n")
					case "MAIL", "RCPT":
						fmt.Fprint(server, "250 OK\r\n")
					case "DATA":
						fmt.Fprint(server, "354 send data\r\n")
						for {
							line, err = r.ReadString('\n')
							if err != nil {
								return
							}
							if line == ".\r\n" {
								break
							}
							body.WriteString(line)
						}
						messages <- body.String()
						if reject == "BODY" {
							fmt.Fprint(server, "554 content rejected\r\n")
						} else {
							fmt.Fprint(server, "250 queued\r\n")
						}
					case "QUIT":
						return // 已接收邮件后断线，不应误报失败。
					}
				}
			}()
			client, err := smtp.NewClient(conn, "localhost")
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			cfg := Config{Host: "localhost", Username: "sender", Password: "secret", From: "sender@example.com"}
			err = cfg.deliver(client, "recipient@example.com", "SMTP test", "测试邮件正文\r\n")
			if reject == "" {
				if err != nil {
					t.Fatal(err)
				}
				if body := <-messages; !strings.Contains(body, "Subject: SMTP test") || !strings.Contains(body, "测试邮件正文") {
					t.Fatal("邮件内容不完整")
				}
			} else {
				stage := map[string]string{"AUTH": "SMTP 认证", "MAIL": "设置发信邮箱", "RCPT": "设置收件邮箱", "DATA": "提交邮件内容", "BODY": "提交邮件内容"}[reject]
				if err == nil || !strings.Contains(err.Error(), stage) {
					t.Fatalf("失败阶段：%v", err)
				}
			}
		})
	}
}

func TestSMTPTestCancellationAndValidation(t *testing.T) {
	c := Config{Enabled: true, Host: "smtp.example.com", Port: 465, Username: "sender", Password: "private-password", From: "sender@example.com"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := c.SendTest(ctx, "recipient@example.com")
	if err == nil || !strings.Contains(err.Error(), "连接 SMTP") || strings.Contains(err.Error(), c.Password) {
		t.Fatalf("连接失败提示不正确：%v", err)
	}
	if err := c.SendTest(ctx, "invalid"); err != ErrAddress {
		t.Fatalf("收件地址未校验：%v", err)
	}
}
