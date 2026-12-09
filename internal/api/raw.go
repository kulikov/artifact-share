package api

import (
	_ "embed"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/kulikov/artifact-share/internal/edge"
)

var rawContentSecurityPolicy = strings.Join([]string{
	"sandbox allow-scripts allow-downloads allow-popups allow-popups-to-escape-sandbox allow-forms allow-modals",
	"default-src 'none'",
	"script-src 'unsafe-inline' 'unsafe-eval'",
	"style-src 'unsafe-inline' https://fonts.googleapis.com",
	"font-src data: https://fonts.gstatic.com",
	"img-src data: blob:",
	"media-src data: blob:",
	"connect-src 'none'",
	"form-action 'none'",
	"frame-ancestors 'self'",
}, "; ")

//go:embed annotator.js
var annotator string

const toneProbe = `<script>(() => {
  if (parent === window) return;
  const ctx = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
  const rgba = (color) => {
    ctx.clearRect(0, 0, 1, 1);
    ctx.fillStyle = '#0000';
    ctx.fillStyle = color;
    ctx.fillRect(0, 0, 1, 1);
    return ctx.getImageData(0, 0, 1, 1).data;
  };
  const luminanceAt = (x) => {
    for (let el = document.elementFromPoint(x, 16); el; el = el.parentElement) {
      const [r, g, b, a] = rgba(getComputedStyle(el).backgroundColor);
      if (a > 25) return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    }
    return 255;
  };

  let last = '';
  let queued = false;
  const probe = () => {
    queued = false;
    const luminance = [0.2, 0.5, 0.8].reduce((sum, f) => sum + luminanceAt(innerWidth * f), 0) / 3;
    const tone = luminance < 128 ? 'dark' : 'light';
    if (tone !== last) {
      last = tone;
      parent.postMessage({ artifactShareTone: tone }, '*');
    }
  };
  const schedule = () => {
    if (!queued) {
      queued = true;
      requestAnimationFrame(probe);
    }
  };

  addEventListener('load', schedule);
  addEventListener('resize', schedule);
  addEventListener('scroll', schedule, { capture: true, passive: true });
  schedule();
})();</script>`

func (d *Deps) RawHandler() http.Handler {
	r := chi.NewRouter()
	r.Use(edge.Limit(d.IPLimiter, edge.IPKey))
	r.Get("/{id}/{version}", d.handleRaw)
	return r
}

func (d *Deps) handleRaw(w http.ResponseWriter, r *http.Request) {
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "iframe" {
		rawNotFound(w)
		return
	}

	version, err := strconv.Atoi(chi.URLParam(r, "version"))
	if err != nil || version < 1 {
		rawNotFound(w)
		return
	}

	p := CookiePrincipal(r, d.Sessions, d.Svc)
	content, annotate, err := d.Svc.RawContent(r.Context(), p, chi.URLParam(r, "id"), version)
	if err != nil {
		if status, _ := errorPayload(err); status >= http.StatusInternalServerError {
			d.Log.Error("raw content failed", "error", err.Error())
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		rawNotFound(w)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", rawContentSecurityPolicy)
	h.Set("Cache-Control", "private, no-store, no-transform")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, content)
	_, _ = io.WriteString(w, toneProbe)
	if annotate {
		_, _ = io.WriteString(w, "<script>"+annotator+"</script>")
	}
}

func rawNotFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "not found", http.StatusNotFound)
}
