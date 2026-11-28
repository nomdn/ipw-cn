package main

// 邮件发送入口。目前只有向导在写配置，业务侧暂时没有触发场景；
// 这里先留一个全局函数，后续告警/通知直接调 SendMail 即可。
// 配置来源由 settings.go 统一处理：数据库 settings 表 > SMTP_* 环境变量 > 代码默认。

import (
	"crypto/tls"
	"fmt"
	"net/smtp"
	"strings"
)

// SendMail 发送一封纯文本邮件。
// to 留空时发给 SMTP_CONFIG.To（向导里配置的默认收件人）。
// 邮件未启用或配置不完整时返回明确错误，调用方自行决定要不要记录日志。
func SendMail(to, subject, body string) error {
	cfg := SMTP_CONFIG
	if !cfg.Enabled {
		return fmt.Errorf("smtp is disabled")
	}
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return fmt.Errorf("smtp host is empty")
	}
	port := cfg.Port
	if port <= 0 {
		port = 587
	}
	to = strings.TrimSpace(to)
	if to == "" {
		to = strings.TrimSpace(cfg.To)
	}
	if to == "" {
		return fmt.Errorf("smtp recipient is empty")
	}

	from := strings.TrimSpace(cfg.From)
	if from == "" {
		from = strings.TrimSpace(cfg.User)
	}
	if from == "" {
		return fmt.Errorf("smtp sender is empty")
	}

	var msg strings.Builder
	fmt.Fprintf(&msg, "From: %s\r\n", from)
	fmt.Fprintf(&msg, "To: %s\r\n", to)
	fmt.Fprintf(&msg, "Subject: %s\r\n", subject)
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(body)

	addr := fmt.Sprintf("%s:%d", host, port)
	var client *smtp.Client

	switch strings.ToLower(strings.TrimSpace(cfg.TLS)) {
	case "ssl":
		conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: host})
		if err != nil {
			return fmt.Errorf("smtp tls dial: %w", err)
		}
		client, err = smtp.NewClient(conn, host)
		if err != nil {
			conn.Close()
			return fmt.Errorf("smtp client: %w", err)
		}
	case "starttls":
		c, err := smtp.Dial(addr)
		if err != nil {
			return fmt.Errorf("smtp dial: %w", err)
		}
		client = c
		if err := c.StartTLS(&tls.Config{ServerName: host}); err != nil {
			c.Close()
			return fmt.Errorf("smtp starttls: %w", err)
		}
	default:
		c, err := smtp.Dial(addr)
		if err != nil {
			return fmt.Errorf("smtp dial: %w", err)
		}
		client = c
	}
	defer client.Close()

	if cfg.User != "" {
		auth := smtp.PlainAuth("", cfg.User, cfg.Password, host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	for _, rcpt := range strings.Split(to, ",") {
		rcpt = strings.TrimSpace(rcpt)
		if rcpt == "" {
			continue
		}
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("smtp rcpt: %w", err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := w.Write([]byte(msg.String())); err != nil {
		w.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close data: %w", err)
	}
	_ = client.Quit()
	return nil
}
