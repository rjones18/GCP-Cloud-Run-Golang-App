package main

import (
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

//go:embed web/templates/*.html
var templateFS embed.FS

//go:embed web/static
var staticFS embed.FS

// Strict CSP: everything (scripts, styles, icons) is served from this origin.
var csp = strings.Join([]string{
	"default-src 'self'",
	"img-src 'self' data:",
	"script-src 'self'",
	"style-src 'self'",
	"connect-src 'self'",
	"frame-ancestors 'none'",
	"base-uri 'none'",
	"form-action 'self'",
}, "; ")

type Server struct {
	weather  *WeatherClient
	version  string
	page     *template.Template
	visitors *RateLimiter
	log      *slog.Logger
}

func NewServer(weather *WeatherClient, version string, logger *slog.Logger) *Server {
	return &Server{
		weather:  weather,
		version:  version,
		page:     template.Must(template.ParseFS(templateFS, "web/templates/*.html")),
		visitors: NewRateLimiter(60, time.Minute), // per visitor, API calls only
		log:      logger,
	}
}

func (s *Server) Routes() http.Handler {
	static, _ := fs.Sub(staticFS, "web/static")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("POST /{$}", s.handleLegacyForm)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.Handle("GET /static/", http.StripPrefix("/static/", cacheStatic(http.FileServerFS(static))))
	mux.Handle("GET /api/search", s.rateLimited(http.HandlerFunc(s.handleSearch)))
	mux.Handle("GET /api/weather", s.rateLimited(http.HandlerFunc(s.handleWeather)))
	mux.Handle("GET /api/current", s.rateLimited(http.HandlerFunc(s.handleCurrent)))
	return s.logRequests(securityHeaders(mux))
}

// ---------------------------------------------------------------- middleware --

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "geolocation=(self), camera=(), microphone=()")
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		next.ServeHTTP(w, r)
	})
}

// cacheStatic lets browsers keep CSS/JS for a day; URLs carry ?v=<version> so deploys bust it.
func cacheStatic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// logRequests writes one structured line per request; Cloud Logging parses the JSON fields.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" {
			return
		}
		s.log.Info("request",
			"method", r.Method, "path", r.URL.Path, "status", rec.status,
			"latency_ms", time.Since(start).Milliseconds())
	})
}

// clientIP is the visitor's address for per-visitor rate limiting.
//
// The site is served through Firebase Hosting's CDN, so the *last* X-Forwarded-For entry is
// Firebase's proxy (shared by every visitor) and the first is the real client. A client could
// fake that first entry to dodge its own limit, which is acceptable: the per-minute OpenWeather
// budget and the response cache still protect the API key no matter what this returns.
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		return strings.TrimSpace(first)
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	return host
}

func (s *Server) rateLimited(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.visitors.Allow(clientIP(r)) {
			w.Header().Set("Retry-After", "60")
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many requests. Please wait a minute and try again."})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ------------------------------------------------------------------ handlers --

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if err := s.page.ExecuteTemplate(w, "index.html", map[string]string{"Version": s.version}); err != nil {
		s.log.Error("render index", "error", err)
	}
}

// handleLegacyForm keeps old bookmarks and no-JS form posts working: POST location -> /?q=location.
func (s *Server) handleLegacyForm(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.FormValue("location"))
	target := "/"
	if q != "" {
		target = "/?q=" + url.QueryEscape(q)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 || len(q) > 80 {
		writeJSON(w, http.StatusOK, map[string]any{"results": []Place{}})
		return
	}
	places, err := s.weather.Search(r.Context(), q, 5)
	if errors.Is(err, ErrLocationNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"results": []Place{}})
		return
	}
	if err != nil {
		s.upstreamFailure(w, "search", q, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	writeJSON(w, http.StatusOK, map[string]any{"results": places})
}

// handleWeather serves the full report for ?q=<place> or ?lat=..&lon=..
func (s *Server) handleWeather(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var place Place

	if lat, lon, ok, bad := parseCoords(query); bad {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "lat and lon must be valid coordinates."})
		return
	} else if ok {
		place = s.weather.Reverse(r.Context(), lat, lon)
	} else {
		q := strings.TrimSpace(query.Get("q"))
		if q == "" || len(q) > 80 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Search for a city, like \"Austin, TX\"."})
			return
		}
		places, err := s.weather.Search(r.Context(), q, 1)
		if errors.Is(err, ErrLocationNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{
				"error": "We couldn't find \"" + q + "\". Try a city and state like \"Austin, TX\" or a city and country like \"Paris, France\".",
			})
			return
		}
		if err != nil {
			s.upstreamFailure(w, "weather", q, err)
			return
		}
		place = places[0]
	}

	report, err := s.weather.Report(r.Context(), place)
	if err != nil {
		s.upstreamFailure(w, "weather", place.Label, err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleCurrent(w http.ResponseWriter, r *http.Request) {
	lat, lon, ok, bad := parseCoords(r.URL.Query())
	if !ok || bad {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "lat and lon are required."})
		return
	}
	cur, err := s.weather.QuickCurrent(r.Context(), lat, lon)
	if err != nil {
		s.upstreamFailure(w, "current", coord(lat)+","+coord(lon), err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, cur)
}

// upstreamFailure logs the real reason (it may mention the API key) and shows users a safe message.
func (s *Server) upstreamFailure(w http.ResponseWriter, op, subject string, err error) {
	if errors.Is(err, ErrBusy) {
		s.log.Warn("openweather budget exhausted", "op", op, "subject", subject)
		w.Header().Set("Retry-After", "30")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Lots of people are checking the weather right now. Please try again in a few seconds."})
		return
	}
	s.log.Error("weather lookup failed", "op", op, "subject", subject, "error", err.Error())
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": "The weather service isn't responding right now. Please try again in a moment."})
}

// parseCoords returns ok when both lat and lon are present, and bad when either is invalid.
func parseCoords(q url.Values) (lat, lon float64, ok, bad bool) {
	ls, ns := q.Get("lat"), q.Get("lon")
	if ls == "" && ns == "" {
		return 0, 0, false, false
	}
	lat, err1 := strconv.ParseFloat(ls, 64)
	lon, err2 := strconv.ParseFloat(ns, 64)
	if err1 != nil || err2 != nil || math.IsNaN(lat) || math.IsNaN(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return 0, 0, false, true
	}
	return lat, lon, true, false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
