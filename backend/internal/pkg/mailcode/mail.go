// Package mailcode 使用标准库发送邮箱注册验证码。
package mailcode

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
	From     string `mapstructure:"from"`
	Enabled  bool   `mapstructure:"enabled"`
}

var ErrAddress = errors.New("请输入有效的邮箱地址（最多 128 个字符）")

func Normalize(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	a, err := mail.ParseAddress(value)
	if err != nil || a.Address != value || len(value) > 128 || strings.ContainsAny(value, "\r\n") || !strings.Contains(strings.SplitN(value, "@", 2)[1], ".") {
		return "", ErrAddress
	}
	return value, nil
}

func Code() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func (c Config) Configured() bool {
	_, err := Normalize(c.From)
	return c.Enabled && c.Host != "" && c.Username != "" && c.Password != "" && err == nil && (c.Port == 465 || c.Port == 25 || c.Port == 80)
}

// Send 全程使用 TLS；465 为隐式 TLS，25/80 要求服务端支持 STARTTLS。
func (c Config) Send(ctx context.Context, to, code string) error {
	return c.send(ctx, to, "VtubeShop registration code", "您的 VtubeShop 邮箱注册验证码为："+code+"\r\n验证码 10 分钟内有效。如非本人操作，请忽略本邮件。\r\n")
}

func (c Config) SendTest(ctx context.Context, to string) error {
	return c.send(ctx, to, "VtubeShop SMTP test", "这是一封 SMTP 配置测试邮件。收到此邮件表示当前邮件配置可以正常投递。此邮件不包含注册验证码。\r\n")
}

func (c Config) send(ctx context.Context, to, subject, body string) (result error) {
	stage := "检查配置"
	defer func() {
		if errors.Is(result, ErrAddress) {
			return
		}
		if result != nil {
			message := result.Error()
			if c.Password != "" {
				message = strings.ReplaceAll(message, c.Password, "[已隐藏]")
			}
			result = fmt.Errorf("%s失败：%s", stage, message)
		}
	}()
	if !c.Configured() {
		return errors.New("邮箱注册暂未开放")
	}
	recipient, err := Normalize(to)
	if err != nil {
		return err
	}
	address := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	stage = "连接 SMTP 服务器（请检查主机、端口及 TLS 证书）"
	d := &net.Dialer{Timeout: 10 * time.Second}
	tlsConfig := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	if c.Port == 465 {
		conn, err = (&tls.Dialer{NetDialer: d, Config: tlsConfig}).DialContext(ctx, "tcp", address)
	} else {
		conn, err = d.DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline := time.Now().Add(20 * time.Second)
	if until, ok := ctx.Deadline(); ok && until.Before(deadline) {
		deadline = until
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	client, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		return err
	}
	defer client.Close()
	if c.Port != 465 {
		stage = "STARTTLS 握手"
		if err := client.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	stage = "发送邮件"
	return c.deliver(client, recipient, subject, body)
}

// deliver 复用注册邮件和测试邮件的 SMTP 会话流程。
func (c Config) deliver(client *smtp.Client, recipient, subject, body string) (result error) {
	stage := "SMTP 认证（请检查账号和授权码）"
	defer func() {
		if result != nil {
			result = fmt.Errorf("%s失败：%w", stage, result)
		}
	}()
	if err := client.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
		return err
	}
	stage = "设置发信邮箱"
	if err := client.Mail(c.From); err != nil {
		return err
	}
	stage = "设置收件邮箱"
	if err := client.Rcpt(recipient); err != nil {
		return err
	}
	stage = "提交邮件内容"
	writer, err := client.Data()
	if err != nil {
		return err
	}
	message := "From: " + c.From + "\r\nTo: " + recipient + "\r\nSubject: " + subject + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" + body
	if _, err := writer.Write([]byte(message)); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	// DATA 成功即视为投递成功，QUIT 断线不应让用户重复发送。
	_ = client.Quit()
	return nil
}
