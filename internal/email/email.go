package email

import (
	"fmt"
	"net/smtp"
	"strings"

	"github.com/google/uuid"

	"github.com/ChanreachTry/mending-backend/internal/config"
)

// mailDomain anchors both per-message Message-IDs and thread keys — it
// doesn't need to be a real deliverable domain, just stable and unique to us.
const mailDomain = "mail.mending.pro"

type Mailer struct {
	cfg *config.EmailConfig
}

func New(cfg *config.EmailConfig) *Mailer {
	return &Mailer{cfg: cfg}
}

// Send delivers a one-off email with no thread grouping.
func (m *Mailer) Send(to []string, subject, htmlBody string) error {
	return m.send(to, subject, htmlBody, "")
}

// SendThreaded delivers an email tagged with In-Reply-To/References headers
// so mail clients (Gmail, Apple Mail, Outlook) group it with every other
// email sharing the same threadKey into one conversation — e.g. every email
// about the same booking should pass the same threadKey (such as
// "booking-<booking id>"), regardless of which service sends it.
func (m *Mailer) SendThreaded(to []string, subject, htmlBody, threadKey string) error {
	return m.send(to, subject, htmlBody, threadKey)
}

func (m *Mailer) send(to []string, subject, htmlBody, threadKey string) error {
	addr := fmt.Sprintf("%s:%d", m.cfg.Host, m.cfg.Port)
	auth := smtp.PlainAuth("", m.cfg.Login, m.cfg.Password, m.cfg.Host)

	from := fmt.Sprintf("%s <%s>", m.cfg.FromName, m.cfg.FromEmail)
	msg := buildMessage(from, to, subject, htmlBody, threadKey)

	if err := smtp.SendMail(addr, auth, m.cfg.FromEmail, to, []byte(msg)); err != nil {
		return fmt.Errorf("smtp send: %w", err)
	}
	return nil
}

func buildMessage(from string, to []string, subject, htmlBody, threadKey string) string {
	var b strings.Builder
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + strings.Join(to, ", ") + "\r\n")
	b.WriteString("Subject: " + subject + "\r\n")
	b.WriteString(fmt.Sprintf("Message-ID: <%s@%s>\r\n", uuid.NewString(), mailDomain))
	if threadKey != "" {
		rootID := fmt.Sprintf("<%s@%s>", threadKey, mailDomain)
		b.WriteString("In-Reply-To: " + rootID + "\r\n")
		b.WriteString("References: " + rootID + "\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(htmlBody)
	return b.String()
}
