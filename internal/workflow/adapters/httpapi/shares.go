package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"html/template"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Artifact share links (KIN-133). The API (signed in) creates, lists and revokes the links of one artifact; the link
// itself, /s/{token}, needs no session and never sets one. GET shows a small landing page with a download button —
// link previews (Telegram, Slack, mail scanners) fetch links with GET and must not burn a one-time link — and POST
// streams the file as an attachment. Every dead link gets the same neutral 410 page.

// ShareView is one external link of an artifact (its token is never shown again after creation).
type ShareView struct {
	ID         string     `json:"id"`
	ArtifactID string     `json:"artifactId"`
	OneTime    bool       `json:"oneTime"`
	CreatedBy  string     `json:"createdBy"` // login
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	Uses       int        `json:"uses"`
	UsedAt     *time.Time `json:"usedAt,omitempty"`
	CanRevoke  bool       `json:"canRevoke"`
}

// ShareListView is GET …/artifacts/{art}/shares: the live links, newest first. CanShare says whether the caller
// may create one; Unavailable says why not (shares_disabled | public_url_required | forbidden).
type ShareListView struct {
	Shares      []ShareView `json:"shares"`
	CanShare    bool        `json:"canShare"`
	Unavailable string      `json:"unavailable,omitempty"`
}

// CreateShareRequest is POST …/artifacts/{art}/shares; an empty body takes the defaults.
type CreateShareRequest struct {
	TTL     int64 `json:"ttl"`     // seconds; 0 = 24 h; 300..604800
	OneTime *bool `json:"oneTime"` // default true
}

// CreatedShareView is the answer to POST: the link (shown once) and its share.
type CreatedShareView struct {
	URL   string    `json:"url"`
	Share ShareView `json:"share"`
}

func shareView(s domain.ArtifactShare, canRevoke bool) ShareView {
	v := ShareView{ID: s.ID, ArtifactID: s.ArtifactID, OneTime: s.OneTime, CreatedBy: s.CreatedByLogin,
		CreatedAt: s.CreatedAt, ExpiresAt: s.ExpiresAt, Uses: s.Uses, CanRevoke: canRevoke}
	if !s.UsedAt.IsZero() {
		u := s.UsedAt
		v.UsedAt = &u
	}
	return v
}

func (h *Handler) registerShares(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tasks/{id}/artifacts/{art}/shares", h.listShares)
	mux.HandleFunc("POST /api/tasks/{id}/artifacts/{art}/shares", h.createShare)
	mux.HandleFunc("DELETE /api/tasks/{id}/artifacts/{art}/shares/{share}", h.revokeShare)
	mux.HandleFunc("GET "+app.SharePath+"{token}", h.shareLanding)
	mux.HandleFunc("POST "+app.SharePath+"{token}", h.shareDownload)
}

func (h *Handler) shareFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrSharesDisabled):
		httpx.WriteError(w, http.StatusForbidden, "shares_disabled", "external share links are turned off")
	case errors.Is(err, app.ErrPublicURLRequired):
		httpx.WriteError(w, http.StatusConflict, "public_url_required",
			"share links need the Control Plane's public HTTPS address (--public-url)")
	case errors.Is(err, app.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden",
			"only the Owner or a project admin or member shares; only the link's creator or the Owner revokes it")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "artifact or share link not found")
	default:
		h.artifactFail(w, err)
	}
}

func (h *Handler) listShares(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, art := r.PathValue("id"), r.PathValue("art")
	why, err := h.Service.ShareAvailability(r.Context(), p, id)
	if err != nil {
		h.shareFail(w, err)
		return
	}
	list, err := h.Service.ArtifactShares(r.Context(), p, id, art)
	if err != nil {
		h.shareFail(w, err)
		return
	}
	out := ShareListView{Shares: make([]ShareView, 0, len(list)), CanShare: why == "", Unavailable: why}
	for _, s := range list {
		out.Shares = append(out.Shares, shareView(s, app.MayRevokeShare(p, s)))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) createShare(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var in CreateShareRequest
	if r.ContentLength != 0 && !httpx.DecodeJSON(w, r, &in) {
		return
	}
	oneTime := in.OneTime == nil || *in.OneTime
	s, url, err := h.Service.CreateShare(r.Context(), p, r.PathValue("id"), r.PathValue("art"), in.TTL, oneTime)
	if err != nil {
		var ve *domain.ValidationError
		if errors.As(err, &ve) {
			h.fail(w, err)
			return
		}
		h.shareFail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store") // the answer carries the token
	httpx.WriteJSON(w, http.StatusCreated, CreatedShareView{URL: url, Share: shareView(s, true)})
}

func (h *Handler) revokeShare(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if err := h.Service.RevokeShare(r.Context(), p, r.PathValue("id"), r.PathValue("art"), r.PathValue("share")); err != nil {
		h.shareFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// shareStyle is the pages' only style; the CSP allows it by hash, nothing else loads.
const shareStyle = `body{font:16px/1.5 system-ui,sans-serif;margin:0;display:flex;min-height:100vh;align-items:center;` +
	`justify-content:center;background:#f6f7f9;color:#1b1f24}main{max-width:28rem;padding:2rem;text-align:center}` +
	`h1{font-size:1.25rem}p{color:#454c55}.f{word-break:break-all;font-weight:600;color:#1b1f24}` +
	`button{font:inherit;padding:.6rem 1.4rem;border:0;border-radius:.4rem;background:#1f5fbf;color:#fff;cursor:pointer}` +
	`@media(prefers-color-scheme:dark){body{background:#15181c;color:#e6e8eb}p{color:#aab1ba}.f{color:#e6e8eb}}`

var sharePageCSP = func() string {
	sum := sha256.Sum256([]byte(shareStyle))
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; " +
		"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
}()

type sharePageText struct {
	Lang, Title, Lead, Button, Hint string
}

var sharePageTexts = map[string]map[string]sharePageText{
	"en": {
		"ready": {Lang: "en", Title: "Download file", Lead: "A file has been shared with you.", Button: "Download",
			Hint: "One-time links work only once: keep the downloaded file."},
		"gone": {Lang: "en", Title: "This link is no longer available",
			Lead: "It may have expired, been used already or been revoked. Ask the sender for a new link."},
		"busy": {Lang: "en", Title: "Too many requests", Lead: "Please try again in a minute."},
	},
	"ru": {
		"ready": {Lang: "ru", Title: "Скачать файл", Lead: "С вами поделились файлом.", Button: "Скачать",
			Hint: "Одноразовая ссылка срабатывает только один раз — сохраните скачанный файл."},
		"gone": {Lang: "ru", Title: "Ссылка больше недоступна",
			Lead: "Возможно, её срок истёк, она уже использована или отозвана. Попросите отправителя прислать новую."},
		"busy": {Lang: "ru", Title: "Слишком много запросов", Lead: "Попробуйте ещё раз через минуту."},
	},
}

var sharePage = template.Must(template.New("share").Parse(`<!DOCTYPE html>
<html lang="{{.T.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow"><title>{{.T.Title}}</title><style>{{.Style}}</style></head>
<body><main><h1>{{.T.Title}}</h1><p>{{.T.Lead}}</p>
{{- if .File}}<p class="f">{{.File}} · {{.Size}}</p>
<form method="post"><button type="submit">{{.T.Button}}</button></form><p>{{.T.Hint}}</p>{{end}}
</main></body></html>
`))

// pageLang picks Russian for a client that prefers it, English otherwise.
func pageLang(r *http.Request) string {
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag, _, _ := strings.Cut(strings.TrimSpace(part), ";")
		tag = strings.ToLower(tag)
		switch {
		case tag == "ru" || strings.HasPrefix(tag, "ru-"):
			return "ru"
		case tag == "en" || strings.HasPrefix(tag, "en-"):
			return "en"
		}
	}
	return "en"
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	v, suffix := float64(n)/unit, "KiB"
	for _, s := range []string{"MiB", "GiB"} {
		if v < unit {
			break
		}
		v, suffix = v/unit, s
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " " + suffix
}

// sharePageHeaders: no caching, no referrer (the URL is the secret), no indexing, no framing.
func sharePageHeaders(w http.ResponseWriter) {
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("X-Robots-Tag", "noindex, nofollow")
	hd.Set("X-Frame-Options", "DENY")
}

func (h *Handler) writeSharePage(w http.ResponseWriter, r *http.Request, status int, kind string, f *app.SharedFile) {
	sharePageHeaders(w)
	w.Header().Set("Content-Security-Policy", sharePageCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "60")
	}
	w.WriteHeader(status)
	data := struct {
		T          sharePageText
		Style      template.CSS
		File, Size string
	}{T: sharePageTexts[pageLang(r)][kind], Style: template.CSS(shareStyle)} //nolint:gosec // G203: a constant
	if f != nil {
		data.File, data.Size = f.Name, humanSize(f.Size)
	}
	_ = sharePage.Execute(w, data)
}

// shareAllowed applies the per-address limit of /s/ (every request counts, valid or not).
func (h *Handler) shareAllowed(w http.ResponseWriter, r *http.Request) bool {
	if h.ShareLimiter == nil || h.ShareLimiter.Allow(httpx.ClientIP(r)) {
		return true
	}
	h.writeSharePage(w, r, http.StatusTooManyRequests, "busy", nil)
	return false
}

func (h *Handler) shareGoneOr(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, app.ErrShareGone) {
		h.logger().Error("share link", "err", err) // never the token: it is not in err
	}
	h.writeSharePage(w, r, http.StatusGone, "gone", nil)
}

func (h *Handler) shareLanding(w http.ResponseWriter, r *http.Request) {
	if !h.shareAllowed(w, r) {
		return
	}
	f, err := h.Service.PeekShare(r.Context(), r.PathValue("token"))
	if err != nil {
		h.shareGoneOr(w, r, err)
		return
	}
	h.writeSharePage(w, r, http.StatusOK, "ready", &f)
}

func (h *Handler) shareDownload(w http.ResponseWriter, r *http.Request) {
	if !h.shareAllowed(w, r) {
		return
	}
	a, f, err := h.Service.UseShare(r.Context(), r.PathValue("token"),
		app.ShareClient{IP: httpx.ClientIP(r), UserAgent: r.UserAgent()})
	if err != nil {
		h.shareGoneOr(w, r, err)
		return
	}
	defer func() { _ = f.Close() }()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(httpx.DownloadTimeout))
	sharePageHeaders(w)
	hd := w.Header()
	hd.Set("Content-Type", "application/octet-stream") // never rendered, whatever the bytes
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}); cd != "" {
		hd.Set("Content-Disposition", cd)
	} else {
		hd.Set("Content-Disposition", "attachment")
	}
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hd.Set("Content-Length", strconv.FormatInt(a.Size, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, f); err != nil {
		h.logger().Warn("share link download interrupted", "artifact", a.ID, "err", err)
	}
}
