package handler

import (
	"net/http"

	"github.com/naufal/latasya-erp/internal/whatsapp"
)

// publicOrigin returns the configured public URL or falls back to the
// scheme+host this request arrived on, for building absolute links (e.g. a
// portal link dropped into a WhatsApp message) out of otherwise
// request-relative paths.
func (h *Handler) publicOrigin(r *http.Request) string {
	return whatsapp.PublicOrigin(h.PublicURL, h.DevMode, r)
}
