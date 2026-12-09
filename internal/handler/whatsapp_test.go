package handler

import "testing"

func TestBuildWALink_EncodesMessage(t *testing.T) {
	t.Parallel()
	link := buildWALink("081234567890", "Halo & terima kasih")
	want := "https://api.whatsapp.com/send?phone=6281234567890&text=Halo+%26+terima+kasih"
	if link != want {
		t.Errorf("buildWALink() = %q, want %q", link, want)
	}
}

// wa.me's redirect rewrites 4-byte emoji to U+FFFD, so the link must go
// straight to api.whatsapp.com with the emoji's UTF-8 bytes intact.
func TestBuildWALink_KeepsEmoji(t *testing.T) {
	t.Parallel()
	link := buildWALink("081234567890", "terima kasih 🙏")
	want := "https://api.whatsapp.com/send?phone=6281234567890&text=terima+kasih+%F0%9F%99%8F"
	if link != want {
		t.Errorf("buildWALink() = %q, want %q", link, want)
	}
}
