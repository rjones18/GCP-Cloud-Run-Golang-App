package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func strconvFormatInt(v int64) string       { return strconv.FormatInt(v, 10) }
func strconvFormatFloat(v float64) string   { return strconv.FormatFloat(v, 'f', -1, 64) }
func jsonUnmarshal(s string, out any) error { return json.Unmarshal([]byte(s), out) }

func newTestServer(t *testing.T, bodies map[string]string) (*fakeOW, http.Handler, *Server) {
	t.Helper()
	f, c := newFakeOW(t, bodies)
	s := NewServer(c, "test123", slog.New(slog.NewTextHandler(io.Discard, nil)))
	return f, s.Routes(), s
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestIndexPage(t *testing.T) {
	_, h, _ := newTestServer(t, allEndpoints())
	rec := get(h, "/")
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"ClimateCanvas", `/static/js/app.js?v=test123`, `id="search-input"`} {
		if !strings.Contains(body, want) {
			t.Errorf("index missing %q", want)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	_, h, _ := newTestServer(t, allEndpoints())
	for _, path := range []string{"/", "/api/search?q=austin", "/static/js/app.js"} {
		rec := get(h, path)
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s CSP = %q", path, csp)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s missing nosniff", path)
		}
		if !strings.Contains(rec.Header().Get("Permissions-Policy"), "geolocation=(self)") {
			t.Errorf("%s should allow geolocation for this origin only", path)
		}
	}
}

func TestStaticFilesAreEmbedded(t *testing.T) {
	_, h, _ := newTestServer(t, allEndpoints())
	for _, path := range []string{"/static/js/app.js", "/static/js/format.js", "/static/js/theme.js", "/static/css/app.css"} {
		rec := get(h, path)
		if rec.Code != 200 || rec.Body.Len() == 0 {
			t.Errorf("%s: status %d, %d bytes", path, rec.Code, rec.Body.Len())
		}
	}
	if get(h, "/static/../main.go").Code == 200 {
		t.Error("path traversal should not serve source files")
	}
}

func TestHealthz(t *testing.T) {
	_, h, _ := newTestServer(t, allEndpoints())
	if rec := get(h, "/healthz"); rec.Code != 200 || rec.Body.String() != "ok" {
		t.Errorf("healthz = %d %q", rec.Code, rec.Body.String())
	}
}

func TestWeatherByQueryAndCoords(t *testing.T) {
	_, h, _ := newTestServer(t, allEndpoints())
	for _, path := range []string{"/api/weather?q=Austin,+TX", "/api/weather?lat=30.27&lon=-97.74"} {
		rec := get(h, path)
		if rec.Code != 200 {
			t.Fatalf("%s: status %d: %s", path, rec.Code, rec.Body.String())
		}
		var r Report
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if r.Place.Label == "" || len(r.Hourly) != 8 || len(r.Daily) == 0 || r.Air == nil {
			t.Errorf("%s: incomplete report %+v", path, r.Place)
		}
	}
}

func TestWeatherErrors(t *testing.T) {
	f, h, _ := newTestServer(t, allEndpoints())
	cases := []struct {
		path   string
		status int
		text   string
	}{
		{"/api/weather", 400, "Search for a city"},
		{"/api/weather?lat=91&lon=0", 400, "valid coordinates"},
		{"/api/weather?lat=abc&lon=1", 400, "valid coordinates"},
		{"/api/weather?q=" + strings.Repeat("x", 81), 400, "Search for a city"},
	}
	for _, tc := range cases {
		rec := get(h, tc.path)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.text) {
			t.Errorf("%s = %d %s", tc.path, rec.Code, rec.Body.String())
		}
	}

	f.bodies["/geo/1.0/direct"] = `[]`
	if rec := get(h, "/api/weather?q=asdfqwer"); rec.Code != 404 || !strings.Contains(rec.Body.String(), "couldn't find") {
		t.Errorf("not found = %d %s", rec.Code, rec.Body.String())
	}

	f.bodies["/geo/1.0/direct"] = `{"cod":401,"message":"Invalid API key."}`
	f.status["/geo/1.0/direct"] = 401
	rec := get(h, "/api/weather?q=Tokyo")
	if rec.Code != 502 || strings.Contains(rec.Body.String(), "Invalid API key") {
		t.Errorf("upstream failure = %d %s (details must not leak)", rec.Code, rec.Body.String())
	}
}

func TestSearchEndpoint(t *testing.T) {
	_, h, _ := newTestServer(t, allEndpoints())
	var out struct {
		Results []Place `json:"results"`
	}
	rec := get(h, "/api/search?q=austin")
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || len(out.Results) != 1 || out.Results[0].Label != "Austin, Texas, US" {
		t.Errorf("search = %d %s", rec.Code, rec.Body.String())
	}
	rec = get(h, "/api/search?q=a") // too short: no upstream call
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Results) != 0 {
		t.Error("one-letter queries should return no results")
	}
}

func TestCurrentEndpoint(t *testing.T) {
	_, h, _ := newTestServer(t, allEndpoints())
	rec := get(h, "/api/current?lat=30.27&lon=-97.74")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"temp":21.5`) {
		t.Errorf("current = %d %s", rec.Code, rec.Body.String())
	}
	if get(h, "/api/current").Code != 400 {
		t.Error("missing coords should be 400")
	}
}

func TestLegacyFormRedirects(t *testing.T) {
	_, h, _ := newTestServer(t, allEndpoints())
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("location=Austin%2C+TX"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/?q=Austin%2C+TX" {
		t.Errorf("redirect = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestVisitorRateLimit(t *testing.T) {
	_, h, s := newTestServer(t, allEndpoints())
	s.visitors = NewRateLimiter(2, time.Minute)
	send := func(xff string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/search?q=austin", nil)
		req.Header.Set("X-Forwarded-For", xff)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	// Behind Firebase Hosting: "<visitor>, <firebase proxy>". Visitors must not share a limit.
	send("1.1.1.1, 35.0.0.1")
	send("1.1.1.1, 35.0.0.1")
	if code := send("1.1.1.1, 35.0.0.1"); code != 429 {
		t.Errorf("third request = %d, want 429", code)
	}
	if code := send("2.2.2.2, 35.0.0.1"); code != 200 {
		t.Errorf("another visitor behind the same proxy = %d, want 200", code)
	}
}

func TestCacheExpiry(t *testing.T) {
	c := NewTTLCache[string](2)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	c.Set("a", "1", time.Minute)
	if v, ok := c.Get("a"); !ok || v != "1" {
		t.Fatal("fresh entry missing")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := c.Get("a"); ok {
		t.Error("expired entry returned")
	}
	c.Set("b", "2", time.Minute)
	c.Set("c", "3", time.Minute)
	c.Set("d", "4", time.Minute)
	if c.Len() > 2 {
		t.Errorf("cache grew past its cap: %d", c.Len())
	}
}

func TestRateLimiterWindowResets(t *testing.T) {
	r := NewRateLimiter(1, time.Minute)
	now := time.Unix(0, 0)
	r.now = func() time.Time { return now }
	if !r.Allow("k") || r.Allow("k") {
		t.Fatal("limit of 1 not enforced")
	}
	now = now.Add(61 * time.Second)
	if !r.Allow("k") {
		t.Error("window should reset after a minute")
	}
}
