package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrLocationNotFound means the geocoder had no match for the search.
var ErrLocationNotFound = errors.New("location not found")

// UpstreamError means OpenWeather failed or rejected the request (bad key, quota, outage).
type UpstreamError struct {
	Service string
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("%s returned HTTP %d: %s", e.Service, e.Status, e.Message)
}

// WeatherClient talks to OpenWeather for both geocoding and current weather,
// so the app needs a single provider and a single API key.
type WeatherClient struct {
	APIKey  string
	BaseURL string // https://api.openweathermap.org; overridden in tests
	HTTP    *http.Client
}

func NewWeatherClient(apiKey string) *WeatherClient {
	return &WeatherClient{
		APIKey:  apiKey,
		BaseURL: "https://api.openweathermap.org",
		HTTP:    &http.Client{Timeout: 10 * time.Second},
	}
}

type place struct {
	Name    string  `json:"name"`
	State   string  `json:"state"`
	Country string  `json:"country"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

type currentWeather struct {
	Weather []struct {
		Description string `json:"description"`
	} `json:"weather"`
	Main *struct {
		Temp float64 `json:"temp"`
	} `json:"main"`
}

// getJSON GETs path with params plus the API key and decodes a 200 response into out.
func (c *WeatherClient) getJSON(service, path string, params url.Values, out any) error {
	params.Set("appid", c.APIKey)
	resp, err := c.HTTP.Get(c.BaseURL + path + "?" + params.Encode())
	if err != nil {
		return &UpstreamError{Service: service, Message: err.Error()}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// OpenWeather errors look like {"cod": 401, "message": "Invalid API key ..."}
		var body struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return &UpstreamError{Service: service, Status: resp.StatusCode, Message: body.Message}
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return &UpstreamError{Service: service, Status: resp.StatusCode, Message: "unreadable response: " + err.Error()}
	}
	return nil
}

func (c *WeatherClient) geocode(query string) (place, error) {
	var places []place
	params := url.Values{"q": {query}, "limit": {"1"}}
	if err := c.getJSON("OpenWeather geocoding", "/geo/1.0/direct", params, &places); err != nil {
		return place{}, err
	}
	if len(places) == 0 {
		return place{}, ErrLocationNotFound
	}
	return places[0], nil
}

// GetWeatherInfo returns the fields the page shows for a location typed by the user.
func (c *WeatherClient) GetWeatherInfo(location string) (map[string]string, error) {
	query := normalizeLocation(location)
	if query == "" {
		return nil, ErrLocationNotFound
	}
	p, err := c.geocode(query)
	if err != nil {
		return nil, err
	}

	var w currentWeather
	params := url.Values{
		"lat":   {fmt.Sprintf("%f", p.Lat)},
		"lon":   {fmt.Sprintf("%f", p.Lon)},
		"units": {"imperial"},
	}
	if err := c.getJSON("OpenWeather current weather", "/data/2.5/weather", params, &w); err != nil {
		return nil, err
	}
	if w.Main == nil || len(w.Weather) == 0 {
		return nil, &UpstreamError{Service: "OpenWeather current weather", Status: http.StatusOK, Message: "response missing weather data"}
	}

	address := make([]string, 0, 3)
	for _, part := range []string{p.Name, p.State, p.Country} {
		if part != "" {
			address = append(address, part)
		}
	}
	return map[string]string{
		"address":     strings.Join(address, ", "),
		"coordinates": fmt.Sprintf("(%.4f, %.4f)", p.Lat, p.Lon),
		"description": w.Weather[0].Description,
		"temperature": fmt.Sprintf("%.1f°", w.Main.Temp),
	}, nil
}
