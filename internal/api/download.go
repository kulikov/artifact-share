package api

import (
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/kulikov/artifact-share/internal/edge"
)

func (d *Deps) DownloadHandler() http.Handler {
	r := chi.NewRouter()
	r.Use(edge.Limit(d.IPLimiter, edge.IPKey))
	r.Get("/{id}/{version}", d.handleDownload)
	return r
}

func (d *Deps) handleDownload(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")

	version, err := strconv.Atoi(chi.URLParam(r, "version"))
	if err != nil || version < 1 {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	q := r.URL.Query()
	download, err := d.Svc.DownloadContent(r.Context(), chi.URLParam(r, "id"), version, q.Get("exp"), q.Get("sig"))
	if err != nil {
		if status, _ := errorPayload(err); status >= http.StatusInternalServerError {
			d.Log.Error("download failed", "error", err.Error())
		}
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="`+download.Filename+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, download.Content)
}
