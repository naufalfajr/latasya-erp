// Package whatsapp builds WhatsApp deep links, payment reminder messages,
// and public portal origins shared by web and API adapters.
package whatsapp

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/naufal/latasya-erp/internal/model"
	"github.com/naufal/latasya-erp/internal/tmpl"
)

// Link builds a WhatsApp deep link that opens a chat with the given
// (loosely formatted) Indonesian phone number and a pre-filled message.
// Not wa.me: its redirect mangles 4-byte emoji (🙏 arrives as ).
func Link(phone, message string) string {
	return "https://api.whatsapp.com/send?phone=" + model.NormalizePhoneID(phone) + "&text=" + url.QueryEscape(message)
}

// InvoiceReminder builds the standard Indonesian WhatsApp payment reminder
// message for a sent/unpaid invoice with its parent portal link.
func InvoiceReminder(contactName, invoiceDate string, amountDue int, portalURL string) string {
	// Month comes from the invoice date, not today: a late reminder for
	// November's invoice must still say November.
	month := ""
	if d, err := time.Parse("2006-01-02", invoiceDate); err == nil {
		month = model.MonthNameID(int(d.Month()))
	}
	return fmt.Sprintf(
		"Assalamualaikum Wr. Wb. Kami dari Antar Jemput Latasya ingin mengingatkan pembayaran antar jemput Ananda %s bulan %s sebesar %s. Terima kasih.\n\n"+
			"Rincian invoice dapat dilihat di link berikut:\n%s\n\n",
		contactName, month, tmpl.FormatIDR(amountDue), portalURL)
}

// NormalizePublicURL trims and validates a configured public base URL.
// Empty or slash-only strings return ("", nil) to mean "not configured".
func NormalizePublicURL(raw string) (string, error) {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid public URL %q: must be an http(s) URL with host", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// PublicOrigin returns the configured public base URL if valid and non-empty,
// or falls back to the scheme+host the request arrived on.
func PublicOrigin(configured string, devMode bool, r *http.Request) string {
	if origin, err := NormalizePublicURL(configured); err == nil && origin != "" {
		return origin
	}
	scheme := "https"
	if devMode {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

// IsLoopbackHost reports whether host (with optional port) refers to loopback.
func IsLoopbackHost(host string) bool {
	h := strings.TrimSpace(host)
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		h = parsedHost
	}
	h = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(h), "]"), "[")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
