package httpapi

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// TelegramWebLoginSource tells whether Telegram Login on the website is available ("" when not).
type TelegramWebLoginSource interface {
	WebLoginURL(ctx context.Context) (string, error)
}

// PasskeyAvailability tells whether the page that sent a request may use passkeys (*PasskeysHandler).
type PasskeyAvailability interface {
	Available(r *http.Request) bool
}

// MethodsHandler serves GET /api/auth/methods (public): the sign-in methods the login page offers.
type MethodsHandler struct {
	Telegram TelegramWebLoginSource
	Passkeys PasskeyAvailability // nil: no passkey sign-in
	Logger   *slog.Logger
}

// TelegramMethodView is the Telegram Login button: where it navigates.
type TelegramMethodView struct {
	AuthURL string `json:"authUrl"`
}

// AuthMethodsView lists the enabled sign-in methods; a disabled method is false or null.
type AuthMethodsView struct {
	Password bool                `json:"password"`
	Telegram *TelegramMethodView `json:"telegram"`
	Passkey  bool                `json:"passkey"` // KIN-150: passkey sign-in works on this page
}

// Register mounts the route.
func (h *MethodsHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/methods", h.methods)
}

func (h *MethodsHandler) methods(w http.ResponseWriter, r *http.Request) {
	out := AuthMethodsView{Password: true, Passkey: h.Passkeys != nil && h.Passkeys.Available(r)}
	if h.Telegram != nil {
		u, err := h.Telegram.WebLoginURL(r.Context())
		if err != nil { // the login page still offers the other methods
			if h.Logger != nil {
				h.Logger.Warn("checking Telegram sign-in availability", "err", err)
			}
		} else if u != "" {
			out.Telegram = &TelegramMethodView{AuthURL: u}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, out)
}
