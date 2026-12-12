package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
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

// fakeOpenWeather serves canned geocoding and weather responses and records the queries it saw.
func fakeOpenWeather(t *testing.T, geoBody string, geoStatus int, weatherBody string, weatherStatus int, seen *[]url.Values) *WeatherClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = append(*seen, r.URL.Query())
		}
		switch r.URL.Path {
		case "/geo/1.0/direct":
			w.WriteHeader(geoStatus)
			_, _ = w.Write([]byte(geoBody))
		case "/data/2.5/weather":
			w.WriteHeader(weatherStatus)
			_, _ = w.Write([]byte(weatherBody))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	c := NewWeatherClient("test-key")
	c.BaseURL = srv.URL
	return c
}

const austin = `[{"name":"Austin","state":"Texas","country":"US","lat":30.2711,"lon":-97.7437}]`
const sunny = `{"weather":[{"description":"clear sky"}],"main":{"temp":71.26}}`

func TestGetWeatherInfo(t *testing.T) {
	var seen []url.Values
	c := fakeOpenWeather(t, austin, 200, sunny, 200, &seen)

	info, err := c.GetWeatherInfo("Austin, TX")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"address": "Austin, Texas, US", "coordinates": "(30.2711, -97.7437)",
		"description": "clear sky", "temperature": "71.3°",
	}
	for k, v := range want {
		if info[k] != v {
			t.Errorf("%s = %q, want %q", k, info[k], v)
		}
	}
	if got := seen[0].Get("q"); got != "Austin,TX,US" {
		t.Errorf("geocoder got q=%q, want Austin,TX,US", got)
	}
	if seen[0].Get("appid") != "test-key" || seen[1].Get("appid") != "test-key" {
		t.Error("API key not sent to both endpoints")
	}
	if seen[1].Get("units") != "imperial" {
		t.Error("weather request should use imperial units")
	}
}

func TestLocationNotFound(t *testing.T) {
	c := fakeOpenWeather(t, `[]`, 200, sunny, 200, nil)
	if _, err := c.GetWeatherInfo("asdfqwer"); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("err = %v, want ErrLocationNotFound", err)
	}
	if _, err := c.GetWeatherInfo("   "); !errors.Is(err, ErrLocationNotFound) {
		t.Fatalf("blank input: err = %v, want ErrLocationNotFound", err)
	}
}

func TestRejectedKeyIsUpstreamError(t *testing.T) {
	c := fakeOpenWeather(t, `{"cod":401,"message":"Invalid API key."}`, 401, sunny, 200, nil)
	_, err := c.GetWeatherInfo("Tokyo")
	var up *UpstreamError
	if !errors.As(err, &up) || up.Status != 401 || !strings.Contains(up.Message, "Invalid API key") {
		t.Fatalf("err = %v, want UpstreamError 401", err)
	}
}

func TestMalformedWeatherDoesNotPanic(t *testing.T) {
	// The old code indexed result["weather"][0] blindly and crashed on responses like this.
	c := fakeOpenWeather(t, austin, 200, `{"cod":200}`, 200, nil)
	var up *UpstreamError
	if _, err := c.GetWeatherInfo("Austin, TX"); !errors.As(err, &up) {
		t.Fatalf("err = %v, want UpstreamError", err)
	}
}

func TestHandlerStatusCodes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name       string
		geoBody    string
		geoStatus  int
		wantStatus int
		wantText   string
	}{
		{"found", austin, 200, 200, "Austin, Texas, US"},
		{"not found", `[]`, 200, 404, "couldn&#39;t find"},
		{"bad key", `{"message":"Invalid API key."}`, 401, 502, "isn&#39;t responding"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRouter(fakeOpenWeather(t, tc.geoBody, tc.geoStatus, sunny, 200, nil))
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("location=Austin%2C+TX"))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if !strings.Contains(rec.Body.String(), tc.wantText) {
				t.Errorf("body missing %q", tc.wantText)
			}
			if strings.Contains(rec.Body.String(), "Invalid API key") {
				t.Error("upstream error details leaked to the page")
			}
		})
	}
}
