//go:build ios

package node

import (
	"net/http"
	"strings"

	"tailscale.com/ipn/localapi"
)

// Tailscale can fetch HTTPS certificates on iPhone, but leaves out the internal page its own ListenFunnel asks for
// them ("//go:build !ios" in ipn/localapi/cert.go), so every request ended in "404 page not found". This puts it back.
// If Tailscale ever adds it themselves, Register panics at launch with "duplicate": then delete this file.
func init() {
	localapi.Register("cert/", func(h *localapi.Handler, w http.ResponseWriter, r *http.Request) {
		domain, ok := strings.CutPrefix(r.URL.Path, "/localapi/v0/cert/")
		if !ok || !h.PermitWrite {
			http.Error(w, "cert access denied", http.StatusForbidden)
			return
		}
		pair, err := h.LocalBackend().GetCertPEM(r.Context(), domain)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// The caller always asks for "type=pair": the key first, then the certificate.
		w.Header().Set("Content-Type", "text/plain")
		w.Write(pair.KeyPEM)
		w.Write(pair.CertPEM)
	})
}
