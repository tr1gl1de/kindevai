package httpapi

import (
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/projects/domain"
)

// "Runners install a missing SDK": /api/projects/{id}/sdk-install. Only the Owner reads and changes it; it is on in
// every project until the Owner turns it off. Turning it on again restores that default and installs only what the
// runner's closed list names from its pinned sources, so, unlike "members may start agents", it asks for no step-up.

// SDKInstallView is the setting. decided is false, and setAt null, while the project runs on the default (on).
type SDKInstallView struct {
	Enabled bool       `json:"enabled"`
	Decided bool       `json:"decided"`
	SetBy   string     `json:"setBy"`
	SetAt   *time.Time `json:"setAt"`
}

// SDKInstallRequest is the body of PUT.
type SDKInstallRequest struct {
	Enabled *bool `json:"enabled"`
}

func sdkInstallView(m domain.SDKInstall) SDKInstallView {
	v := SDKInstallView{Enabled: m.Allowed(), Decided: m.Decided, SetBy: m.By}
	if m.Decided && !m.At.IsZero() {
		v.SetAt = &m.At
	}
	return v
}

func (h *Handler) sdkInstall(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	m, err := h.Service.SDKInstall(r.Context(), a, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sdkInstallView(m))
}

func (h *Handler) setSDKInstall(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in SDKInstallRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil { // an empty body never reads as "off"
		h.fail(w, &domain.ValidationError{Field: "enabled", Code: "required"})
		return
	}
	m, err := h.Service.SetSDKInstall(r.Context(), a, r.PathValue("id"), *in.Enabled)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sdkInstallView(m))
}
