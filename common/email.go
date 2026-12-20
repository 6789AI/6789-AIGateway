package common

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
)

const (
	EmailSenderProviderSMTP   = "smtp"
	EmailSenderProviderBTMail = "bt_mail"
	btMailResponseLimit       = 1 << 20
)

var btMailHTTPClient = &http.Client{
	Timeout: 30 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type btMailResponse struct {
	Status bool   `json:"status"`
	Msg    string `json:"msg"`
}

func IsEmailSenderProvider(provider string) bool {
	return provider == EmailSenderProviderSMTP || provider == EmailSenderProviderBTMail
}

func ValidateBTMailAPIURL(rawURL string) error {
	parsed, err := url.ParseRequestURI(strings.TrimSpace(rawURL))
	if err != nil ||
		parsed.Host == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil ||
		parsed.RawQuery != "" ||
		parsed.Fragment != "" {
		return NewMessage("Provide a valid URL starting with http:// or https://")
	}
	return nil
}

type btMailSettings struct {
	apiURL, from, fromName, password string
}

// Caller holds OptionMapRWMutex for the entire mail configuration snapshot.
func btMailSettingsLocked() btMailSettings {
	return btMailSettings{apiURL: BTMailAPIURL, from: BTMailFrom, fromName: BTMailFromName, password: BTMailPassword}
}

func ValidateBTMailConfiguration() error {
	OptionMapRWMutex.RLock()
	settings := btMailSettingsLocked()
	OptionMapRWMutex.RUnlock()
	return settings.validate()
}

func (s btMailSettings) validate() error {
	if s.apiURL == "" || s.from == "" || s.password == "" {
		return NewMessage("Configure the API URL, sender address and password before enabling BT Mail")
	}
	return ValidateBTMailAPIURL(s.apiURL)
}

// A delivery must use the same server, TLS policy and credentials throughout,
// even if the administrator edits the mail settings during the handshake.
type smtpSettings struct {
	server             string
	port               int
	from               string
	username           string
	password           string
	implicitTLS        bool
	startTLS           bool
	insecureSkipVerify bool
	forceLogin         bool
}

func smtpSettingsSnapshot() smtpSettings {
	OptionMapRWMutex.RLock()
	defer OptionMapRWMutex.RUnlock()
	return smtpSettings{
		server:             SMTPServer,
		port:               SMTPPort,
		from:               SMTPFrom,
		username:           SMTPAccount,
		password:           SMTPToken,
		implicitTLS:        SMTPSSLEnabled || (SMTPPort == 465 && !SMTPStartTLSEnabled),
		startTLS:           SMTPStartTLSEnabled,
		insecureSkipVerify: SMTPInsecureSkipVerify,
		forceLogin:         SMTPForceAuthLogin,
	}
}

func generateMessageID(from string) (string, error) {
	_, domain, ok := strings.Cut(from, "@")
	if !ok {
		return "", fmt.Errorf("invalid SMTP account")
	}
	return fmt.Sprintf("<%d.%s@%s>", time.Now().UnixNano(), GetRandomString(12), domain), nil
}

func (s smtpSettings) newClient(addr string) (*smtp.Client, error) {
	// Bound the whole exchange, including the greeting, TLS handshake and DATA.
	deadline := time.Now().Add(20 * time.Second)
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(deadline); err != nil {
		_ = conn.Close()
		return nil, err
	}
	config := &tls.Config{
		ServerName:         s.server,
		InsecureSkipVerify: s.insecureSkipVerify, // #nosec G402 -- admin-controlled SMTP compatibility option.
	}
	if s.implicitTLS {
		conn = tls.Client(conn, config)
	}
	client, err := smtp.NewClient(conn, s.server)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if s.startTLS && !s.implicitTLS {
		if supported, _ := client.Extension("STARTTLS"); !supported {
			_ = client.Close()
			return nil, fmt.Errorf("SMTP server does not support STARTTLS")
		}
		if err := client.StartTLS(config); err != nil {
			_ = client.Close()
			return nil, err
		}
	}
	return client, nil
}

func SendEmail(subject string, receiver string, content string) error {
	OptionMapRWMutex.RLock()
	provider := OptionMap["EmailProvider"]
	legacyProvider := EmailSenderProvider
	btMail := btMailSettingsLocked()
	fromName := SMTPFromName
	resendKey := OptionMap["ResendApiKey"]
	resendFrom := OptionMap["ResendFrom"]
	systemName := SystemName
	OptionMapRWMutex.RUnlock()
	// One selector controls delivery. Never fall back to a second provider:
	// a failed response does not prove that the first provider did not send.
	switch provider {
	case "resend":
		return sendResendEmail(resendKey, resendFrom, systemName, subject, receiver, content)
	case "", "smtp":
		if legacyProvider == EmailSenderProviderBTMail {
			if err := btMail.send(subject, receiver, content); err != nil {
				return fmt.Errorf("发件失败：%s", btMail.publicFailureReason(err))
			}
			return nil
		}
		if legacyProvider != "" && legacyProvider != EmailSenderProviderSMTP {
			return NewMessage("Email sending method must be SMTP or Resend")
		}
	default:
		return NewMessage("Email sending method must be SMTP or Resend")
	}
	return sendSMTPEmail(systemName, fromName, subject, receiver, content)
}

func (s btMailSettings) publicFailureReason(err error) string {
	cause := err
	for {
		unwrapped := errors.Unwrap(cause)
		if unwrapped == nil {
			break
		}
		cause = unwrapped
	}

	reason := strings.TrimSpace(cause.Error())
	for _, prefix := range []string{
		"宝塔邮局发送失败: ",
		"宝塔邮局 API 返回 ",
		"宝塔邮局发送失败",
	} {
		if strings.HasPrefix(reason, prefix) {
			reason = strings.TrimSpace(strings.TrimPrefix(reason, prefix))
			break
		}
	}

	for _, secret := range []string{s.password, s.from} {
		if secret == "" {
			continue
		}
		reason = strings.ReplaceAll(reason, url.QueryEscape(secret), "***")
		reason = strings.ReplaceAll(reason, secret, "***")
	}
	endpoints := []string{strings.TrimSpace(s.apiURL)}
	if parsed, parseErr := url.Parse(strings.TrimSpace(s.apiURL)); parseErr == nil {
		endpoints = append(endpoints, parsed.Host, parsed.Hostname())
	}
	smtp := smtpSettingsSnapshot()
	if smtp.server != "" {
		endpoints = append(endpoints, fmt.Sprintf("%s:%d", smtp.server, smtp.port), strings.TrimSpace(smtp.server))
	}
	for _, endpoint := range endpoints {
		if endpoint != "" {
			reason = strings.ReplaceAll(reason, endpoint, "邮件服务器")
		}
	}

	reason = strings.Join(strings.Fields(reason), " ")
	if reason == "" {
		return "邮件服务未返回失败原因"
	}
	return reason
}

func decorateBTMailContent(senderName string, content string) string {
	senderName = strings.TrimSpace(senderName)
	if senderName == "" {
		return content
	}

	var identity strings.Builder
	identity.WriteString(`<table role="presentation" cellpadding="0" cellspacing="0" style="margin:0 0 20px;border-collapse:collapse"><tr>`)
	identity.WriteString(`<td style="padding:0;vertical-align:middle;font-family:Arial,sans-serif;font-size:16px;font-weight:600;line-height:1.4">`)
	identity.WriteString(html.EscapeString(senderName))
	identity.WriteString(`</td>`)
	identity.WriteString(`</tr></table>`)
	identityHTML := identity.String()
	bodyStart := strings.Index(strings.ToLower(content), "<body")
	if bodyStart >= 0 {
		bodyTagEnd := strings.Index(content[bodyStart:], ">")
		if bodyTagEnd >= 0 {
			insertAt := bodyStart + bodyTagEnd + 1
			return content[:insertAt] + identityHTML + content[insertAt:]
		}
	}
	return identityHTML + content
}

func sendSMTPEmail(systemName, fromName, subject, receiver, content string) error {
	if strings.ContainsAny(receiver, "\r\n") {
		return errors.New("invalid recipient")
	}
	settings := smtpSettingsSnapshot()
	if settings.from == "" { // for compatibility
		settings.from = settings.username
	}
	id, err := generateMessageID(settings.from)
	if err != nil {
		return err
	}
	if settings.server == "" && settings.username == "" {
		return NewMessage("SMTP server is not configured")
	}
	encodedSubject := fmt.Sprintf("=?UTF-8?B?%s?=", base64.StdEncoding.EncodeToString([]byte(subject)))
	senderName := strings.TrimSpace(fromName)
	if senderName == "" {
		senderName = systemName
	}
	fromHeader := (&mail.Address{Name: senderName, Address: settings.from}).String()
	mail := []byte(fmt.Sprintf("To: %s\r\n"+
		"From: %s\r\n"+
		"Subject: %s\r\n"+
		"Date: %s\r\n"+
		"Message-ID: %s\r\n"+ // 添加 Message-ID 头
		"Content-Type: text/html; charset=UTF-8\r\n\r\n%s\r\n",
		receiver, fromHeader, encodedSubject, time.Now().Format(time.RFC1123Z), id, content))
	addr := fmt.Sprintf("%s:%d", settings.server, settings.port)
	client, err := settings.newClient(addr)
	if err != nil {
		return err
	}
	defer client.Close()
	if settings.username != "" && settings.password != "" {
		if err = client.Auth(&smtpAutoAuth{smtpSettings: settings}); err != nil {
			return err
		}
	}
	if err = client.Mail(settings.from); err != nil {
		return err
	}
	for receiver := range strings.SplitSeq(receiver, ";") {
		if err = client.Rcpt(receiver); err != nil {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	_, err = w.Write(mail)
	if err != nil {
		return err
	}
	err = w.Close()
	if err != nil {
		return err
	}
	err = client.Quit()
	if err != nil {
		SysError(LogText("failed to send email to %s: %v", receiver, err))
	}
	return err
}

func (s btMailSettings) send(subject string, receiver string, content string) error {
	if err := s.validate(); err != nil {
		return err
	}

	recipients := strings.FieldsFunc(receiver, func(r rune) bool {
		return r == ';' || r == ','
	})
	if len(recipients) == 0 {
		return fmt.Errorf("收件邮箱不能为空")
	}
	for i := range recipients {
		recipients[i] = strings.TrimSpace(recipients[i])
	}
	content = decorateBTMailContent(s.fromName, content)

	form := url.Values{
		"mail_from": {s.from},
		"password":  {s.password},
		"mail_to":   {strings.Join(recipients, ",")},
		"subject":   {subject},
		"content":   {content},
		"subtype":   {"html"},
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimSpace(s.apiURL), strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := btMailHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("宝塔邮局 API 请求失败: %w", err)
	}
	defer resp.Body.Close()

	var result btMailResponse
	decodeErr := DecodeJson(io.LimitReader(resp.Body, btMailResponseLimit), &result)
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		if result.Msg != "" {
			return fmt.Errorf("宝塔邮局发送失败: %s", result.Msg)
		}
		return fmt.Errorf("宝塔邮局 API 返回 HTTP %d", resp.StatusCode)
	}
	if decodeErr != nil {
		return fmt.Errorf("解析宝塔邮局 API 响应失败: %w", decodeErr)
	}
	if !result.Status {
		if result.Msg == "" {
			return fmt.Errorf("宝塔邮局发送失败")
		}
		return fmt.Errorf("宝塔邮局发送失败: %s", result.Msg)
	}
	return nil
}
