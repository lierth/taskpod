package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

type notificationPayload struct {
	Event       string `json:"event"` // "failure" | "success" | "matched" | "output_change" | "test"
	TaskID      string `json:"taskId"`
	TaskName    string `json:"taskName"`
	RunID       string `json:"runId"`
	Status      string `json:"status"`
	Summary     string `json:"summary"`
	Error       string `json:"error,omitempty"`
	ExitCode    int    `json:"exitCode"`
	DurationMs  int64  `json:"durationMs"`
	Fingerprint string `json:"fingerprint"`
	Time        string `json:"time"`
	URL         string `json:"url,omitempty"`
}

func hasNotifyEvent(events []string, target string) bool {
	for _, ev := range events {
		if ev == target {
			return true
		}
	}
	return false
}

func cooldownBlocked(task Task, now time.Time) bool {
	if task.NotifyCooldownSeconds <= 0 || task.LastNotifiedAt.IsZero() {
		return false
	}
	return now.Sub(task.LastNotifiedAt) < time.Duration(task.NotifyCooldownSeconds)*time.Second
}

// evaluateNotification decides whether a completed task run should trigger notifications.
func evaluateNotification(task Task, outcome parsedOutcome, errText string, now time.Time) (bool, string, string) {
	if errText != "" {
		if !hasNotifyEvent(task.NotifyEvents, NotifyEventFailure) {
			return false, "", ""
		}
		if cooldownBlocked(task, now) {
			return false, "", ""
		}
		return true, NotifyEventFailure, errText
	}

	switch outcome.Status {
	case "matched":
		if !hasNotifyEvent(task.NotifyEvents, NotifyEventMatched) {
			return false, "", ""
		}
		fp := strings.TrimSpace(outcome.Fingerprint)
		if fp == "" {
			fp = strings.TrimSpace(outcome.Summary)
		}
		switch task.NotifyPolicy {
		case "on_change":
			if !task.LastNotifiedAt.IsZero() && fp != "" && fp == task.LastNotifiedFingerprint {
				return false, "", fp
			}
			if cooldownBlocked(task, now) {
				return false, "", fp
			}
			return true, NotifyEventMatched, fp
		case "every_match":
			if cooldownBlocked(task, now) {
				return false, "", fp
			}
			return true, NotifyEventMatched, fp
		default: // "first_match"
			if !task.LastNotifiedAt.IsZero() {
				return false, "", fp
			}
			return true, NotifyEventMatched, fp
		}

	case "success":
		if hasNotifyEvent(task.NotifyEvents, NotifyEventSuccess) {
			if cooldownBlocked(task, now) {
				return false, "", outcome.OutputHash
			}
			return true, NotifyEventSuccess, outcome.OutputHash
		}
		if hasNotifyEvent(task.NotifyEvents, NotifyEventOutputChange) {
			if task.LastOutputHash != "" && outcome.OutputHash != "" && outcome.OutputHash != task.LastOutputHash {
				if cooldownBlocked(task, now) {
					return false, "", outcome.OutputHash
				}
				return true, NotifyEventOutputChange, outcome.OutputHash
			}
		}
	}

	return false, "", ""
}

func triggerLabel(trigger string) string {
	switch trigger {
	case NotifyEventFailure:
		return "执行失败"
	case NotifyEventSuccess:
		return "执行成功"
	case NotifyEventMatched:
		return "条件命中"
	case NotifyEventOutputChange:
		return "输出变化"
	case "test":
		return "测试通知"
	default:
		return trigger
	}
}

func extractURLFromData(dataJSON string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(dataJSON), &m); err != nil {
		return ""
	}
	if u, ok := m["url"].(string); ok {
		return strings.TrimSpace(u)
	}
	return ""
}

func renderTelegramMessage(tmpl string, payload notificationPayload) string {
	if strings.TrimSpace(tmpl) == "" {
		tmpl = defaultAppSettings().TelegramTemplate
	}
	urlLine := ""
	if payload.URL != "" {
		urlLine = "\n链接: " + payload.URL
	}
	summary := payload.Summary
	if summary == "" && payload.Error != "" {
		summary = payload.Error
	}
	r := strings.NewReplacer(
		"{{task}}", payload.TaskName,
		"{{event}}", payload.TaskName,
		"{{trigger}}", triggerLabel(payload.Event),
		"{{status}}", payload.Status,
		"{{summary}}", summary,
		"{{error}}", payload.Error,
		"{{time}}", payload.Time,
		"{{url}}", payload.URL,
		"{{urlLine}}", urlLine,
	)
	return strings.TrimSpace(r.Replace(tmpl))
}

func sendTelegram(
	ctx context.Context,
	client *http.Client,
	apiBaseURL string,
	settings AppSettings,
	payload notificationPayload,
) error {
	token := strings.TrimSpace(settings.TelegramBotToken)
	chatID := strings.TrimSpace(settings.TelegramChatID)
	if token == "" || chatID == "" {
		return errors.New("Telegram Bot Token 或 Chat ID 未配置")
	}
	base := strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", base, token)
	reqBody := map[string]any{
		"chat_id":                  chatID,
		"text":                     renderTelegramMessage(settings.TelegramTemplate, payload),
		"disable_web_page_preview": payload.URL == "",
	}
	raw, _ := json.Marshal(reqBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return errors.New(redactSecrets(settings, nil, err.Error()))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Telegram 返回 HTTP %d: %s", resp.StatusCode, redactSecrets(settings, nil, strings.TrimSpace(string(body))))
	}
	var parsed struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil && !parsed.OK {
		return fmt.Errorf("Telegram 错误: %s", redactSecrets(settings, nil, parsed.Description))
	}
	return nil
}

func sendBark(
	ctx context.Context,
	client *http.Client,
	settings AppSettings,
	payload notificationPayload,
) error {
	key := strings.TrimSpace(settings.BarkKey)
	if key == "" {
		return errors.New("Bark Device Key 未配置")
	}
	server := strings.TrimRight(strings.TrimSpace(settings.BarkServerURL), "/")
	if server == "" {
		server = "https://api.day.app"
	}
	title := fmt.Sprintf("[%s] %s", triggerLabel(payload.Event), payload.TaskName)
	bodyText := payload.Summary
	if bodyText == "" && payload.Error != "" {
		bodyText = payload.Error
	}
	if bodyText == "" {
		bodyText = "任务事件已触发"
	}
	reqBody := map[string]any{
		"device_key": key,
		"title":      title,
		"body":       bodyText,
	}
	if lvl := strings.TrimSpace(settings.BarkLevel); lvl != "" {
		reqBody["level"] = lvl
	}
	if grp := strings.TrimSpace(settings.BarkGroup); grp != "" {
		reqBody["group"] = grp
	}
	if payload.URL != "" {
		reqBody["url"] = payload.URL
	}
	raw, _ := json.Marshal(reqBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/push", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := client.Do(req)
	if err != nil {
		return errors.New(redactSecrets(settings, nil, err.Error()))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Bark 返回 HTTP %d: %s", resp.StatusCode, redactSecrets(settings, nil, strings.TrimSpace(string(body))))
	}
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil && parsed.Code != 0 && parsed.Code != 200 {
		return fmt.Errorf("Bark 错误(%d): %s", parsed.Code, redactSecrets(settings, nil, parsed.Message))
	}
	return nil
}

func parseWebhookHeaders(raw string) map[string]string {
	out := make(map[string]string)
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out
	}
	if strings.HasPrefix(trimmed, "{") {
		var m map[string]string
		if err := json.Unmarshal([]byte(trimmed), &m); err == nil {
			for k, v := range m {
				k = strings.TrimSpace(k)
				if k != "" {
					out[k] = v
				}
			}
			return out
		}
	}
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if idx := strings.IndexByte(line, ':'); idx > 0 {
			k := strings.TrimSpace(line[:idx])
			v := strings.TrimSpace(line[idx+1:])
			if k != "" {
				out[k] = v
			}
		}
	}
	return out
}

func sendWebhook(
	ctx context.Context,
	client *http.Client,
	settings AppSettings,
	payload notificationPayload,
) error {
	endpoint := strings.TrimSpace(settings.WebhookURL)
	if endpoint == "" {
		return errors.New("Webhook URL 未配置")
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "TaskPod-Webhook")
	if secret := strings.TrimSpace(settings.WebhookSecret); secret != "" {
		req.Header.Set("X-TaskPod-Secret", secret)
	}
	for k, v := range parseWebhookHeaders(settings.WebhookHeaders) {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New(redactSecrets(settings, nil, err.Error()))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Webhook 返回 HTTP %d: %s", resp.StatusCode, redactSecrets(settings, nil, strings.TrimSpace(string(body))))
	}
	return nil
}

func parseEmailRecipients(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	})
	seen := make(map[string]bool)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if addr, err := mail.ParseAddress(p); err == nil {
			p = addr.Address
		}
		lower := strings.ToLower(p)
		if !seen[lower] {
			seen[lower] = true
			out = append(out, p)
		}
	}
	return out
}

func formatEmailBody(payload notificationPayload) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("任务: %s\n", payload.TaskName))
	b.WriteString(fmt.Sprintf("触发事件: %s\n", triggerLabel(payload.Event)))
	b.WriteString(fmt.Sprintf("状态: %s\n", payload.Status))
	b.WriteString(fmt.Sprintf("时间: %s\n", payload.Time))
	if payload.DurationMs > 0 || payload.ExitCode != 0 {
		b.WriteString(fmt.Sprintf("退出码: %d  耗时: %dms\n", payload.ExitCode, payload.DurationMs))
	}
	if strings.TrimSpace(payload.Summary) != "" {
		b.WriteString("\n摘要:\n")
		b.WriteString(payload.Summary)
		b.WriteByte('\n')
	}
	if strings.TrimSpace(payload.Error) != "" && payload.Error != payload.Summary {
		b.WriteString("\n错误:\n")
		b.WriteString(payload.Error)
		b.WriteByte('\n')
	}
	if strings.TrimSpace(payload.URL) != "" {
		b.WriteString("\n链接: ")
		b.WriteString(payload.URL)
		b.WriteByte('\n')
	}
	return b.String()
}

func sendEmail(
	ctx context.Context,
	settings AppSettings,
	payload notificationPayload,
) error {
	host := strings.TrimSpace(settings.EmailSMTPHost)
	if host == "" {
		return errors.New("SMTP 服务器地址未配置")
	}
	recipients := parseEmailRecipients(settings.EmailTo)
	if len(recipients) == 0 {
		return errors.New("收件人邮箱未配置")
	}

	tlsMode := strings.ToLower(strings.TrimSpace(settings.EmailTLSMode))
	if tlsMode == "" {
		tlsMode = "tls"
	}
	port := settings.EmailSMTPPort
	if port <= 0 {
		switch tlsMode {
		case "starttls":
			port = 587
		case "none":
			port = 25
		default:
			port = 465
		}
	}

	fromRaw := strings.TrimSpace(settings.EmailFrom)
	if fromRaw == "" {
		fromRaw = strings.TrimSpace(settings.EmailUsername)
	}
	if fromRaw == "" {
		return errors.New("发件人邮箱或 SMTP 用户名未配置")
	}
	fromAddr := fromRaw
	if parsed, err := mail.ParseAddress(fromRaw); err == nil {
		fromAddr = parsed.Address
	}

	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	var (
		conn net.Conn
		err  error
	)
	if tlsMode == "tls" {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("连接 SMTP 服务器失败: %s", redactSecrets(settings, nil, err.Error()))
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("初始化 SMTP 会话失败: %s", redactSecrets(settings, nil, err.Error()))
	}
	defer client.Close()

	if tlsMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("SMTP 服务器不支持 STARTTLS")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("SMTP STARTTLS 握手失败: %s", redactSecrets(settings, nil, err.Error()))
		}
	}

	user := strings.TrimSpace(settings.EmailUsername)
	pass := settings.EmailPassword
	if user != "" {
		if ok, _ := client.Extension("AUTH"); ok {
			auth := smtp.PlainAuth("", user, pass, host)
			if err := client.Auth(auth); err != nil {
				return fmt.Errorf("SMTP 认证失败: %s", redactSecrets(settings, nil, err.Error()))
			}
		}
	}

	if err := client.Mail(fromAddr); err != nil {
		return fmt.Errorf("SMTP 发件人被拒绝: %s", redactSecrets(settings, nil, err.Error()))
	}
	for _, rcpt := range recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("SMTP 收件人 %s 被拒绝: %s", rcpt, redactSecrets(settings, nil, err.Error()))
		}
	}

	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP 发送正文失败: %s", redactSecrets(settings, nil, err.Error()))
	}

	subject := fmt.Sprintf("[TaskPod · %s] %s", triggerLabel(payload.Event), payload.TaskName)
	var msg strings.Builder
	msg.WriteString("From: " + fromRaw + "\r\n")
	msg.WriteString("To: " + strings.Join(recipients, ", ") + "\r\n")
	msg.WriteString("Subject: " + mime.BEncoding.Encode("utf-8", subject) + "\r\n")
	msg.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(strings.ReplaceAll(formatEmailBody(payload), "\n", "\r\n"))

	if _, err := io.WriteString(wc, msg.String()); err != nil {
		_ = wc.Close()
		return fmt.Errorf("写入邮件内容失败: %s", redactSecrets(settings, nil, err.Error()))
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("提交邮件失败: %s", redactSecrets(settings, nil, err.Error()))
	}
	_ = client.Quit()
	return nil
}

func sendDelivery(
	ctx context.Context,
	settings AppSettings,
	telegramAPIBase string,
	channel string,
	payload notificationPayload,
) error {
	if channel == "email" {
		return sendEmail(ctx, settings, payload)
	}
	client, err := buildHTTPClient(settings, 15*time.Second)
	if err != nil {
		return err
	}
	switch channel {
	case "telegram":
		return sendTelegram(ctx, client, telegramAPIBase, settings, payload)
	case "bark":
		return sendBark(ctx, client, settings, payload)
	case "webhook":
		return sendWebhook(ctx, client, settings, payload)
	default:
		return fmt.Errorf("不支持的通知渠道: %s", channel)
	}
}
