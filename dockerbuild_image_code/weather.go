package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrLocationNotFound means the geocoder had no match for the search.
var ErrLocationNotFound = errors.New("location not found")

// ErrBusy means we've used this minute's OpenWeather budget (free tier: 60 calls/minute).
var ErrBusy = errors.New("weather service busy")

// UpstreamError means OpenWeather failed or rejected the request (bad key, quota, outage).
type UpstreamError struct {
	Service string
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("%s returned HTTP %d: %s", e.Service, e.Status, e.Message)
}

// WeatherClient talks to OpenWeather for geocoding, current conditions, the 5-day forecast
// and air quality, so the app needs a single provider and a single API key.
//
// Every response is cached (weather 10 minutes, places 24 hours), and calls are capped below
// the free tier's 60/minute so a traffic spike degrades to "busy" instead of a suspended key.
type WeatherClient struct {
	APIKey  string
	BaseURL string // https://api.openweathermap.org; overridden in tests
	HTTP    *http.Client

	weatherCache *TTLCache[[]byte]
	placeCache   *TTLCache[[]byte]
	budget       *RateLimiter
}

const (
	weatherTTL      = 10 * time.Minute
	placeTTL        = 24 * time.Hour
	upstreamPerMin  = 50 // stay under OpenWeather's free-tier 60 calls/minute
	budgetKey       = "openweather"
	maxCacheEntries = 2000
)

func NewWeatherClient(apiKey string) *WeatherClient {
	return &WeatherClient{
		APIKey:       apiKey,
		BaseURL:      "https://api.openweathermap.org",
		HTTP:         &http.Client{Timeout: 10 * time.Second},
		weatherCache: NewTTLCache[[]byte](maxCacheEntries),
		placeCache:   NewTTLCache[[]byte](maxCacheEntries),
		budget:       NewRateLimiter(upstreamPerMin, time.Minute),
	}
}

// ---------------------------------------------------------------- data model --

// Condition is OpenWeather's weather summary: Main "Rain", Description "light rain", Icon "10d".
type Condition struct {
	Main        string `json:"main"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
}

type Place struct {
	Name    string  `json:"name"`
	State   string  `json:"state,omitempty"`
	Country string  `json:"country"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Label   string  `json:"label"` // "Austin, Texas, US"
}

// Current conditions. Temperatures °C, wind m/s, visibility m, pressure hPa (the browser converts).
type Current struct {
	Time       int64     `json:"time"`
	Temp       float64   `json:"temp"`
	FeelsLike  float64   `json:"feels_like"`
	Humidity   int       `json:"humidity"`
	Pressure   int       `json:"pressure"`
	Visibility int       `json:"visibility"`
	WindSpeed  float64   `json:"wind_speed"`
	WindDeg    int       `json:"wind_deg"`
	WindGust   float64   `json:"wind_gust,omitempty"`
	Clouds     int       `json:"clouds"`
	Sunrise    int64     `json:"sunrise"`
	Sunset     int64     `json:"sunset"`
	Condition  Condition `json:"condition"`
}

type Hour struct {
	Time      int64     `json:"time"`
	Temp      float64   `json:"temp"`
	Pop       float64   `json:"pop"` // probability of precipitation, 0-1
	Condition Condition `json:"condition"`
}

type Day struct {
	Date      string    `json:"date"` // local date, YYYY-MM-DD
	Min       float64   `json:"min"`
	Max       float64   `json:"max"`
	Pop       float64   `json:"pop"`
	Condition Condition `json:"condition"`
}

type AirQuality struct {
	AQI        int                `json:"aqi"` // 1 (good) to 5 (very poor)
	Components map[string]float64 `json:"components"`
}

type Report struct {
	Place          Place       `json:"place"`
	TimezoneOffset int         `json:"timezone_offset"` // seconds from UTC
	Current        Current     `json:"current"`
	Hourly         []Hour      `json:"hourly"`
	Daily          []Day       `json:"daily"`
	Air            *AirQuality `json:"air"` // nil if air quality was unavailable
}

// ------------------------------------------------------------ OpenWeather I/O --

// getJSON GETs path with params plus the API key, using the cache, and decodes into out.
func (c *WeatherClient) getJSON(ctx context.Context, service, path string, params url.Values, cache *TTLCache[[]byte], ttl time.Duration, out any) error {
	cacheKey := path + "?" + params.Encode() // before the key is added, so it never lands in the cache key
	if body, ok := cache.Get(cacheKey); ok {
		return json.Unmarshal(body, out)
	}
	if !c.budget.Allow(budgetKey) {
		return ErrBusy
	}

	params.Set("appid", c.APIKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path+"?"+params.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return &UpstreamError{Service: service, Message: strings.ReplaceAll(err.Error(), c.APIKey, "REDACTED")}
	}
	defer resp.Body.Close()

	var body json.RawMessage
	decodeErr := json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != http.StatusOK {
		// OpenWeather errors look like {"cod": 401, "message": "Invalid API key ..."}
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &e)
		return &UpstreamError{Service: service, Status: resp.StatusCode, Message: e.Message}
	}
	if decodeErr != nil {
		return &UpstreamError{Service: service, Status: resp.StatusCode, Message: "unreadable response: " + decodeErr.Error()}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return &UpstreamError{Service: service, Status: resp.StatusCode, Message: "unexpected response: " + err.Error()}
	}
	cache.Set(cacheKey, body, ttl)
	return nil
}

type owPlace struct {
	Name    string  `json:"name"`
	State   string  `json:"state"`
	Country string  `json:"country"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

func (p owPlace) toPlace() Place {
	parts := make([]string, 0, 3)
	for _, s := range []string{p.Name, p.State, p.Country} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	return Place{Name: p.Name, State: p.State, Country: p.Country, Lat: p.Lat, Lon: p.Lon, Label: strings.Join(parts, ", ")}
}

// coord formats a coordinate for OpenWeather and for cache keys (2 decimals ≈ 1 km).
func coord(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

// Search returns up to limit places matching what the user typed.
func (c *WeatherClient) Search(ctx context.Context, query string, limit int) ([]Place, error) {
	q := normalizeLocation(query)
	if q == "" {
		return nil, ErrLocationNotFound
	}
	var raw []owPlace
	params := url.Values{"q": {q}, "limit": {strconv.Itoa(limit)}}
	if err := c.getJSON(ctx, "OpenWeather geocoding", "/geo/1.0/direct", params, c.placeCache, placeTTL, &raw); err != nil {
		return nil, err
	}
	places := make([]Place, 0, len(raw))
	seen := map[string]bool{}
	for _, p := range raw {
		place := p.toPlace()
		if !seen[place.Label] { // the geocoder sometimes returns the same city twice
			seen[place.Label] = true
			places = append(places, place)
		}
	}
	if len(places) == 0 {
		return nil, ErrLocationNotFound
	}
	return places, nil
}

// Reverse names the place at a coordinate ("Use my location"). Falls back to the coordinates.
func (c *WeatherClient) Reverse(ctx context.Context, lat, lon float64) Place {
	var raw []owPlace
	params := url.Values{"lat": {coord(lat)}, "lon": {coord(lon)}, "limit": {"1"}}
	if err := c.getJSON(ctx, "OpenWeather reverse geocoding", "/geo/1.0/reverse", params, c.placeCache, placeTTL, &raw); err != nil || len(raw) == 0 {
		return Place{Lat: lat, Lon: lon, Label: fmt.Sprintf("%.2f, %.2f", lat, lon)}
	}
	p := raw[0].toPlace()
	p.Lat, p.Lon = lat, lon
	return p
}

type owCondition struct {
	Main        string `json:"main"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
}

func firstCondition(list []owCondition) Condition {
	if len(list) == 0 {
		return Condition{}
	}
	return Condition{Main: list[0].Main, Description: list[0].Description, Icon: list[0].Icon}
}

type owCurrent struct {
	Dt         int64         `json:"dt"`
	Timezone   int           `json:"timezone"`
	Visibility int           `json:"visibility"`
	Weather    []owCondition `json:"weather"`
	Main       *struct {
		Temp      float64 `json:"temp"`
		FeelsLike float64 `json:"feels_like"`
		Humidity  int     `json:"humidity"`
		Pressure  int     `json:"pressure"`
	} `json:"main"`
	Wind struct {
		Speed float64 `json:"speed"`
		Deg   int     `json:"deg"`
		Gust  float64 `json:"gust"`
	} `json:"wind"`
	Clouds struct {
		All int `json:"all"`
	} `json:"clouds"`
	Sys struct {
		Sunrise int64 `json:"sunrise"`
		Sunset  int64 `json:"sunset"`
	} `json:"sys"`
}

func (c *WeatherClient) current(ctx context.Context, lat, lon float64) (Current, int, error) {
	var w owCurrent
	params := url.Values{"lat": {coord(lat)}, "lon": {coord(lon)}, "units": {"metric"}}
	if err := c.getJSON(ctx, "OpenWeather current weather", "/data/2.5/weather", params, c.weatherCache, weatherTTL, &w); err != nil {
		return Current{}, 0, err
	}
	if w.Main == nil || len(w.Weather) == 0 {
		return Current{}, 0, &UpstreamError{Service: "OpenWeather current weather", Status: http.StatusOK, Message: "response missing weather data"}
	}
	return Current{
		Time: w.Dt, Temp: w.Main.Temp, FeelsLike: w.Main.FeelsLike, Humidity: w.Main.Humidity,
		Pressure: w.Main.Pressure, Visibility: w.Visibility, WindSpeed: w.Wind.Speed, WindDeg: w.Wind.Deg,
		WindGust: w.Wind.Gust, Clouds: w.Clouds.All, Sunrise: w.Sys.Sunrise, Sunset: w.Sys.Sunset,
		Condition: firstCondition(w.Weather),
	}, w.Timezone, nil
}

type owForecast struct {
	List []struct {
		Dt   int64 `json:"dt"`
		Main struct {
			Temp    float64 `json:"temp"`
			TempMin float64 `json:"temp_min"`
			TempMax float64 `json:"temp_max"`
		} `json:"main"`
		Pop     float64       `json:"pop"`
		Weather []owCondition `json:"weather"`
	} `json:"list"`
	City struct {
		Timezone int `json:"timezone"`
	} `json:"city"`
}

func (c *WeatherClient) forecast(ctx context.Context, lat, lon float64) (owForecast, error) {
	var f owForecast
	params := url.Values{"lat": {coord(lat)}, "lon": {coord(lon)}, "units": {"metric"}}
	err := c.getJSON(ctx, "OpenWeather forecast", "/data/2.5/forecast", params, c.weatherCache, weatherTTL, &f)
	return f, err
}

func (c *WeatherClient) air(ctx context.Context, lat, lon float64) (*AirQuality, error) {
	var a struct {
		List []struct {
			Main struct {
				AQI int `json:"aqi"`
			} `json:"main"`
			Components map[string]float64 `json:"components"`
		} `json:"list"`
	}
	params := url.Values{"lat": {coord(lat)}, "lon": {coord(lon)}}
	if err := c.getJSON(ctx, "OpenWeather air pollution", "/data/2.5/air_pollution", params, c.weatherCache, weatherTTL, &a); err != nil {
		return nil, err
	}
	if len(a.List) == 0 || a.List[0].Main.AQI == 0 {
		return nil, nil
	}
	return &AirQuality{AQI: a.List[0].Main.AQI, Components: a.List[0].Components}, nil
}

// ------------------------------------------------------------------ reports --

// Report fetches current weather, forecast and air quality in parallel for one place.
// Air quality is optional: if only that call fails, the report is returned without it.
func (c *WeatherClient) Report(ctx context.Context, place Place) (*Report, error) {
	var (
		wg            sync.WaitGroup
		cur           Current
		tz            int
		fc            owForecast
		aq            *AirQuality
		curErr, fcErr error
	)
	wg.Add(3)
	go func() { defer wg.Done(); cur, tz, curErr = c.current(ctx, place.Lat, place.Lon) }()
	go func() { defer wg.Done(); fc, fcErr = c.forecast(ctx, place.Lat, place.Lon) }()
	go func() { defer wg.Done(); aq, _ = c.air(ctx, place.Lat, place.Lon) }()
	wg.Wait()

	if curErr != nil {
		return nil, curErr
	}
	if fcErr != nil {
		return nil, fcErr
	}

	hourly := make([]Hour, 0, 8)
	for _, item := range fc.List {
		if len(hourly) == 8 { // 8 × 3 hours = the next 24 hours
			break
		}
		hourly = append(hourly, Hour{Time: item.Dt, Temp: item.Main.Temp, Pop: item.Pop, Condition: firstCondition(item.Weather)})
	}

	return &Report{
		Place:          place,
		TimezoneOffset: tz,
		Current:        cur,
		Hourly:         hourly,
		Daily:          dailySummary(fc, cur, tz),
		Air:            aq,
	}, nil
}

// dailySummary turns 3-hourly forecast entries into up to 5 local-calendar days: the lowest
// and highest temperature, the highest chance of rain, and the conditions nearest midday.
// Today's range also includes the current temperature.
func dailySummary(fc owForecast, cur Current, tz int) []Day {
	type acc struct {
		day          Day
		middayOffset int64
	}
	localDate := func(t int64) string { return time.Unix(t+int64(tz), 0).UTC().Format("2006-01-02") }
	days := map[string]*acc{}

	add := func(t int64, lo, hi, pop float64, cond Condition) {
		date := localDate(t)
		a, ok := days[date]
		if !ok {
			a = &acc{day: Day{Date: date, Min: lo, Max: hi, Pop: pop, Condition: cond}, middayOffset: 1 << 62}
			days[date] = a
		}
		a.day.Min = min(a.day.Min, lo)
		a.day.Max = max(a.day.Max, hi)
		a.day.Pop = max(a.day.Pop, pop)
		secondsIntoDay := (t + int64(tz)) % 86400
		if off := abs64(secondsIntoDay - 12*3600); off < a.middayOffset {
			a.middayOffset = off
			a.day.Condition = cond
		}
	}

	for _, item := range fc.List {
		add(item.Dt, item.Main.TempMin, item.Main.TempMax, item.Pop, firstCondition(item.Weather))
	}
	if cur.Time != 0 {
		if a, ok := days[localDate(cur.Time)]; ok {
			a.day.Min = min(a.day.Min, cur.Temp)
			a.day.Max = max(a.day.Max, cur.Temp)
		}
	}

	out := make([]Day, 0, len(days))
	for _, a := range days {
		out = append(out, a.day)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// QuickCurrent is the small payload favorites need: temperature and conditions only.
func (c *WeatherClient) QuickCurrent(ctx context.Context, lat, lon float64) (map[string]any, error) {
	cur, _, err := c.current(ctx, lat, lon)
	if err != nil {
		return nil, err
	}
	return map[string]any{"temp": cur.Temp, "condition": cur.Condition}, nil
}
