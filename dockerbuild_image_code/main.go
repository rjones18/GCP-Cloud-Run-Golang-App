package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"

	secretmanager "cloud.google.com/go/secretmanager/apiv1"
	secretmanagerpb "cloud.google.com/go/secretmanager/apiv1/secretmanagerpb"
	"github.com/gin-gonic/gin"
)

// "latest" so rotating the key only needs a new secret version and a redeploy, not a code change.
const openWeatherKeySecret = "projects/alert-flames-286515/secrets/open-weather-api-key/versions/latest"

func accessSecretVersion(secretName string) (string, error) {
	ctx := context.Background()
	client, err := secretmanager.NewClient(ctx)
	if err != nil {
		return "", err
	}
	defer client.Close()

	result, err := client.AccessSecretVersion(ctx, &secretmanagerpb.AccessSecretVersionRequest{Name: secretName})
	if err != nil {
		return "", err
	}
	return string(result.Payload.Data), nil
}

// weatherHandler serves the form submission. Users see a short, safe message; the full
// upstream error (which may mention the API key being rejected) goes to the logs only.
func weatherHandler(weather *WeatherClient) gin.HandlerFunc {
	return func(c *gin.Context) {
		location := c.PostForm("location")
		info, err := weather.GetWeatherInfo(location)

		var upstream *UpstreamError
		switch {
		case err == nil:
			c.HTML(http.StatusOK, "index.html", gin.H{"weather_info": info})
		case errors.Is(err, ErrLocationNotFound):
			c.HTML(http.StatusNotFound, "index.html", gin.H{
				"error": "We couldn't find \"" + location + "\". Try a city and state like \"Austin, TX\" or a city and country like \"Paris, France\".",
			})
		case errors.As(err, &upstream):
			log.Printf("weather lookup failed for %q: %v", location, err)
			c.HTML(http.StatusBadGateway, "index.html", gin.H{
				"error": "The weather service isn't responding right now. Please try again in a moment.",
			})
		default:
			log.Printf("weather lookup failed for %q: %v", location, err)
			c.HTML(http.StatusInternalServerError, "index.html", gin.H{"error": "Something went wrong. Please try again."})
		}
	}
}

func newRouter(weather *WeatherClient) *gin.Engine {
	r := gin.Default()
	r.Static("/static", "./static")
	r.LoadHTMLGlob("templates/*")
	r.GET("/", func(c *gin.Context) { c.HTML(http.StatusOK, "index.html", nil) })
	r.POST("/", weatherHandler(weather))
	return r
}

func main() {
	// Local development can pass the key directly; Cloud Run reads it from Secret Manager.
	apiKey := os.Getenv("OPENWEATHER_API_KEY")
	if apiKey == "" {
		var err error
		if apiKey, err = accessSecretVersion(openWeatherKeySecret); err != nil {
			log.Fatalf("Failed to access OpenWeather API key secret: %v", err)
		}
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if err := newRouter(NewWeatherClient(apiKey)).Run(":" + port); err != nil {
		log.Fatal(err)
	}
}
