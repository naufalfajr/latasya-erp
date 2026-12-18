package whatsapp

import (
	"net/http/httptest"
	"testing"
)

func TestLink(t *testing.T) {
	t.Parallel()
	if got, want := Link("081234567890", "Halo & terima kasih"), "https://api.whatsapp.com/send?phone=6281234567890&text=Halo+%26+terima+kasih"; got != want {
		t.Errorf("Link() = %q, want %q", got, want)
	}
	if got, want := Link("081234567890", "terima kasih 🙏"), "https://api.whatsapp.com/send?phone=6281234567890&text=terima+kasih+%F0%9F%99%8F"; got != want {
		t.Errorf("Link() emoji = %q, want %q", got, want)
	}
}

func TestInvoiceReminder(t *testing.T) {
	t.Parallel()
	got := InvoiceReminder("Budi", "2026-06-01", 100000, "https://latasya.example.com/p/abc123")
	want := "Assalamualaikum Wr. Wb. Kami dari Antar Jemput Latasya ingin mengingatkan pembayaran antar jemput Ananda Budi bulan Juni sebesar Rp 100.000. Terima kasih.\n\nRincian invoice dapat dilihat di link berikut:\nhttps://latasya.example.com/p/abc123\n\n"
	if got != want {
		t.Errorf("InvoiceReminder() =\n%q\nwant:\n%q", got, want)
	}
}

func TestNormalizePublicURL(t *testing.T) {
	t.Parallel()
	valid := map[string]string{
		"":                             "",
		"   ":                          "",
		"/":                            "",
		"https://latasya.naufalf.net/": "https://latasya.naufalf.net",
		"http://localhost:8080/":       "http://localhost:8080",
	}
	for in, want := range valid {
		got, err := NormalizePublicURL(in)
		if err != nil || got != want {
			t.Errorf("NormalizePublicURL(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	for _, bad := range []string{"latasya.naufalf.net", "https://", "ftp://example.com", "https:///path"} {
		if got, err := NormalizePublicURL(bad); err == nil {
			t.Errorf("NormalizePublicURL(%q) = (%q, nil), want error", bad, got)
		}
	}
}

func TestPublicOrigin(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest("GET", "http://127.0.0.1:8080/test", nil)
	req.Host = "erp.latasya.test"

	if got := PublicOrigin(" https://latasya.naufalf.net/ ", false, req); got != "https://latasya.naufalf.net" {
		t.Errorf("configured PublicOrigin() = %q", got)
	}
	if got := PublicOrigin("", true, req); got != "http://erp.latasya.test" {
		t.Errorf("dev fallback PublicOrigin() = %q", got)
	}
	if got := PublicOrigin("", false, req); got != "https://erp.latasya.test" {
		t.Errorf("prod fallback PublicOrigin() = %q", got)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	t.Parallel()
	cases := []struct {
		host string
		want bool
	}{
		{"127.0.0.1:8080", true},
		{"127.0.0.1", true},
		{"localhost:8080", true},
		{"LOCALHOST", true},
		{"[::1]:8080", true},
		{"::1", true},
		{"latasya.naufalf.net", false},
		{"latasya.naufalf.net:443", false},
		{"10.0.0.5:8080", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsLoopbackHost(tc.host); got != tc.want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}
