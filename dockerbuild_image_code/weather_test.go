package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeLocation(t *testing.T) {
	cases := map[string]string{
		"Austin, TX":        "Austin,TX,US",
		"austin, tx":        "austin,TX,US",
		"Austin TX":         "Austin,TX,US",
		"  St. Louis ,  mo": "St. Louis,MO,US",
		"New York NY":       "New York,NY,US",
		"Washington, DC":    "Washington,DC,US",
		"Chicago, Illinois": "Chicago, Illinois",
		"Paris, France":     "Paris, France",
		"Tokyo":             "Tokyo",
		"Portland,ME,US":    "Portland,ME,US",
		"Paris, FR":         "Paris, FR", // not a US state code: left for the geocoder
		"":                  "",
		"   ":               "",
	}
	for in, want := range cases {
		if got := normalizeLocation(in); got != want {
			t.Errorf("normalizeLocation(%q) = %q, want %q", in, got, want)
		}
	}
}

// fakeOW is an OpenWeather stand-in: canned bodies per path, with call counting.
type fakeOW struct {
	mu     sync.Mutex
	bodies map[string]string
	status map[string]int
	calls  map[string]int
	seen   []url.Values
}

func newFakeOW(t *testing.T, bodies map[string]string) (*fakeOW, *WeatherClient) {
	t.Helper()
	f := &fakeOW{bodies: bodies, status: map[string]int{}, calls: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls[r.URL.Path]++
		f.seen = append(f.seen, r.URL.Query())
		body, ok := f.bodies[r.URL.Path]
		status := f.status[r.URL.Path]
		f.mu.Unlock()
		if !ok {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		if status == 0 {
			status = 200
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c := NewWeatherClient("test-key")
	c.BaseURL = srv.URL
	return f, c
}

const (
	austinGeo  = `[{"name":"Austin","state":"Texas","country":"US","lat":30.2711,"lon":-97.7437}]`
	currentOK  = `{"dt":1797091200,"timezone":-21600,"visibility":10000,"weather":[{"main":"Clear","description":"clear sky","icon":"01d"}],"main":{"temp":21.5,"feels_like":20.9,"humidity":40,"pressure":1016},"wind":{"speed":4.1,"deg":200,"gust":7.2},"clouds":{"all":5},"sys":{"sunrise":1797073200,"sunset":1797110400}}`
	airOK      = `{"list":[{"main":{"aqi":2},"components":{"pm2_5":8.1,"pm10":12.3,"o3":61.2}}]}`
	reverseGeo = `[{"name":"Hyde Park","state":"Texas","country":"US","lat":30.3,"lon":-97.73}]`
)

// forecastJSON builds a 3-hourly forecast starting at start (UTC seconds).
func forecastJSON(start int64, temps []float64, pops []float64) string {
	var items []string
	for i, temp := range temps {
		dt := start + int64(i)*3*3600
		items = append(items, `{"dt":`+itoa(dt)+`,"main":{"temp":`+ftoa(temp)+`,"temp_min":`+ftoa(temp-1)+`,"temp_max":`+ftoa(temp+1)+`},"pop":`+ftoa(pops[i])+`,"weather":[{"main":"Clouds","description":"few clouds","icon":"02d"}]}`)
	}
	return `{"list":[` + strings.Join(items, ",") + `],"city":{"timezone":-21600}}`
}

func itoa(v int64) string   { return strconvFormatInt(v) }
func ftoa(v float64) string { return strconvFormatFloat(v) }

func allEndpoints() map[string]string {
	temps := make([]float64, 40)
	pops := make([]float64, 40)
	for i := range temps {
		temps[i] = 10 + float64(i%8)
		pops[i] = float64(i%5) / 10
	}
	return map[string]string{
		"/geo/1.0/direct":         austinGeo,
		"/geo/1.0/reverse":        reverseGeo,
		"/data/2.5/weather":       currentOK,
		"/data/2.5/forecast":      forecastJSON(1797091200, temps, pops),
		"/data/2.5/air_pollution": airOK,
	}
}

func TestSearchNormalizesAndLabels(t *testing.T) {
	f, c := newFakeOW(t, allEndpoints())
	places, err := c.Search(context.Background(), "Austin, TX", 5)
	if err != nil {
		t.Fatal(err)
	}
	if places[0].Label != "Austin, Texas, US" {
		t.Errorf("label = %q", places[0].Label)
	}
	if q := f.seen[0].Get("q"); q != "Austin,TX,US" {
		t.Errorf("geocoder q = %q, want Austin,TX,US", q)
	}
	if f.seen[0].Get("appid") != "test-key" {
		t.Error("API key not sent")
	}
}

func TestSearchDeduplicates(t *testing.T) {
	_, c := newFakeOW(t, map[string]string{"/geo/1.0/direct": `[` + austinGeo[1:len(austinGeo)-1] + `,` + austinGeo[1:len(austinGeo)-1] + `]`})
	places, err := c.Search(context.Background(), "Austin", 5)
	if err != nil || len(places) != 1 {
		t.Fatalf("places = %v, err = %v; want one deduplicated result", places, err)
	}
}

func TestSearchNotFound(t *testing.T) {
	_, c := newFakeOW(t, map[string]string{"/geo/1.0/direct": `[]`})
	if _, err := c.Search(context.Background(), "asdfqwer", 1); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, err := c.Search(context.Background(), "   ", 1); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("blank: err = %v", err)
	}
}

func TestReportCombinesEverything(t *testing.T) {
	_, c := newFakeOW(t, allEndpoints())
	place := Place{Name: "Austin", Lat: 30.2711, Lon: -97.7437, Label: "Austin, Texas, US"}
	r, err := c.Report(context.Background(), place)
	if err != nil {
		t.Fatal(err)
	}
	if r.Current.Temp != 21.5 || r.Current.Condition.Icon != "01d" || r.Current.WindGust != 7.2 {
		t.Errorf("current = %+v", r.Current)
	}
	if r.TimezoneOffset != -21600 {
		t.Errorf("timezone = %d", r.TimezoneOffset)
	}
	if len(r.Hourly) != 8 {
		t.Errorf("hourly = %d entries, want 8 (24h)", len(r.Hourly))
	}
	if len(r.Daily) != 5 {
		t.Errorf("daily = %d days, want 5", len(r.Daily))
	}
	if r.Air == nil || r.Air.AQI != 2 || r.Air.Components["pm2_5"] != 8.1 {
		t.Errorf("air = %+v", r.Air)
	}
}

func TestReportWithoutAirQuality(t *testing.T) {
	f, c := newFakeOW(t, allEndpoints())
	f.status["/data/2.5/air_pollution"] = 500
	r, err := c.Report(context.Background(), Place{Lat: 1, Lon: 2})
	if err != nil {
		t.Fatalf("air quality failure should not fail the report: %v", err)
	}
	if r.Air != nil {
		t.Error("air should be nil when unavailable")
	}
}

func TestRejectedKeyIsUpstreamError(t *testing.T) {
	f, c := newFakeOW(t, allEndpoints())
	f.bodies["/data/2.5/weather"] = `{"cod":401,"message":"Invalid API key."}`
	f.status["/data/2.5/weather"] = 401
	_, err := c.Report(context.Background(), Place{Lat: 1, Lon: 2})
	var up *UpstreamError
	if !errors.As(err, &up) || up.Status != 401 || !strings.Contains(up.Message, "Invalid API key") {
		t.Fatalf("err = %v, want UpstreamError 401", err)
	}
}

func TestMalformedWeatherDoesNotPanic(t *testing.T) {
	f, c := newFakeOW(t, allEndpoints())
	f.bodies["/data/2.5/weather"] = `{"cod":200}`
	var up *UpstreamError
	if _, err := c.Report(context.Background(), Place{Lat: 1, Lon: 2}); !errors.As(err, &up) {
		t.Fatalf("err = %v, want UpstreamError", err)
	}
}

func TestResponsesAreCached(t *testing.T) {
	f, c := newFakeOW(t, allEndpoints())
	place := Place{Lat: 30.2711, Lon: -97.7437}
	for i := 0; i < 3; i++ {
		if _, err := c.Report(context.Background(), place); err != nil {
			t.Fatal(err)
		}
	}
	// Nearby coordinates round to the same 2-decimal cache key.
	if _, err := c.Report(context.Background(), Place{Lat: 30.2709, Lon: -97.7441}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/data/2.5/weather", "/data/2.5/forecast", "/data/2.5/air_pollution"} {
		if f.calls[path] != 1 {
			t.Errorf("%s called %d times, want 1 (cached)", path, f.calls[path])
		}
	}
}

func TestBudgetCapsUpstreamCalls(t *testing.T) {
	_, c := newFakeOW(t, allEndpoints())
	c.budget = NewRateLimiter(2, time.Minute)
	_, err := c.Report(context.Background(), Place{Lat: 1, Lon: 2}) // needs 3 calls
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy once the per-minute budget is spent", err)
	}
}

func TestReverseFallsBackToCoordinates(t *testing.T) {
	f, c := newFakeOW(t, allEndpoints())
	p := c.Reverse(context.Background(), 30.3, -97.73)
	if p.Label != "Hyde Park, Texas, US" || p.Lat != 30.3 {
		t.Errorf("place = %+v", p)
	}
	f.bodies["/geo/1.0/reverse"] = `[]`
	if p := c.Reverse(context.Background(), 10.5, 20.25); p.Label != "10.50, 20.25" {
		t.Errorf("fallback label = %q", p.Label)
	}
}

func TestDailySummary(t *testing.T) {
	// Chicago (UTC-6). Start at local midnight 2026-12-12 = 06:00 UTC; 16 entries = 2 days.
	start := time.Date(2026, 12, 12, 6, 0, 0, 0, time.UTC).Unix()
	temps := []float64{1, 2, 3, 8, 6, 4, 3, 2, 0, 1, 5, 9, 7, 3, 2, 1}
	pops := []float64{0, 0, 0.2, 0.6, 0.1, 0, 0, 0, 0, 0, 0, 0.3, 0, 0, 0, 0}
	var fc owForecast
	if err := jsonUnmarshal(forecastJSON(start, temps, pops), &fc); err != nil {
		t.Fatal(err)
	}
	cur := Current{Time: start + 3600, Temp: -4}
	days := dailySummary(fc, cur, -21600)
	if len(days) != 2 {
		t.Fatalf("days = %d, want 2", len(days))
	}
	d1 := days[0]
	if d1.Date != "2026-12-12" || d1.Min != -4 || d1.Max != 9 || d1.Pop != 0.6 {
		t.Errorf("day 1 = %+v (min should include current temp -4, max = 8+1)", d1)
	}
	if days[1].Date != "2026-12-13" || days[1].Max != 10 {
		t.Errorf("day 2 = %+v", days[1])
	}
}
