# ClimateCanvas: weather on Google Cloud Run

A fast, mobile-friendly weather site written in **Go** and deployed on **Google Cloud Run** with **Terraform**. Search any city, or use your location, to see current conditions, the next 24 hours, a 5-day outlook and air quality. The page's sky changes with the weather.

🔗 **Live site:** https://climate-canvas.reggietestgcpdomain.com
🔗 **Terraform module:** https://github.com/rjones18/GCP-CLOUDRUNNER-TERRAFORM-MODULE (v1.0.0)

## Features

- **Current conditions:** temperature, feels-like, today's high and low, and a description, with a background that matches the sky (clear, night, clouds, rain, storm, snow, fog)
- **Next 24 hours:** a temperature curve with chance-of-rain bars and hourly icons
- **5-day forecast:** daily high/low range bars, conditions near midday, and chance of rain
- **Details:** humidity, wind speed with a direction arrow and gusts, pressure, visibility, cloud cover, and sunrise/sunset, all in the city's local time
- **Air quality:** OpenWeather's 1–5 index with color scale, health advice, and PM2.5, PM10, ozone, NO₂, SO₂ and CO levels
- **Search:** "City, ST" (Austin, TX), "City, Country" (Paris, France) or just a name. Matching cities appear as you type full names (e.g. every *Springfield* to pick from), and US state codes are handled automatically
- **📍 Use my location**, via the browser's permission prompt (location is never stored)
- **☆ Saved cities** with their live temperatures, **recent searches**, and **🔗 shareable links** to any forecast
- **°F / °C** toggle (instant, no reload) and a **light / dark / auto** theme, both remembered

## Architecture

```mermaid
flowchart LR
  U[Browser] -->|HTTPS| F[Firebase Hosting CDN<br/>climate-canvas.reggietestgcpdomain.com]
  F --> CR[Cloud Run: my-weather-app<br/>Go 1.27 · distroless · non-root]
  CR -->|geocoding, weather, forecast, air quality<br/>cached 10 min, ≤50 calls/min| OW[OpenWeather]
  CR -->|API key, read at startup| SM[Secret Manager]
  subgraph GA [GitHub Actions: push to main]
    T[Go + JS tests] --> B[build image] --> S[smoke-test container] --> P[push] --> TF[terraform apply image_tag=commit] --> V[verify live]
  end
  TF -.-> CR
```

The Go server uses only the standard library plus the Secret Manager client. Gin was removed, which cut the dependency list from 59 modules to 33. The HTML, CSS and JS are embedded in the binary, so the container is a single **18 MB** file.

**One provider, one key:** OpenWeather handles both geocoding and weather. The site previously also used OpenCage for geocoding; that key stopped working (`401 unknown API key`), and the old code reported every failure as "Location not found".

## Security and reliability

| Control | Implementation |
|---|---|
| Strict CSP | `default-src 'self'`: no third-party scripts, styles, fonts or icons. Plus `frame-ancestors 'none'`, HSTS and `nosniff`. Geolocation is allowed for this origin only |
| Secrets | The API key lives in Secret Manager (`versions/latest`) and is never logged; HTTP client errors are scrubbed. Upstream errors like `401 Invalid API key` go to the logs while users see a calm message |
| Keyless deploys | GitHub's OIDC token is exchanged through Workload Identity Federation for `gha-climatecanvas-deploy`. No service account keys exist. Only `main` of this repo can impersonate it, and it can only push this image repo, write Terraform state, manage `my-weather-app` and act as `cloud-run-dev` |
| Least privilege runtime | A dedicated `cloud-run-dev` service account that can read only the OpenWeather secret |
| Hardened container | Distroless static image, runs as `nonroot`, base images pinned by digest, `-trimpath` build |
| API quota protection | Responses cached in memory (weather 10 min, places 24 h); a global cap of 50 OpenWeather calls/minute (free tier: 60) returns "busy" instead of getting the key suspended |
| Abuse protection | 60 API requests/minute per visitor (429 with `Retry-After`) |
| Robustness | 10 s upstream timeouts, response shape checked before use (the old code could panic), and air quality is optional so its outage doesn't break the page. Graceful shutdown on SIGTERM |
| Observability | One JSON log line per request (`severity`, `latency_ms`, `status`) that Cloud Logging parses natively, plus a `/healthz` endpoint |

## Pipeline

A single GitHub Actions workflow (`.github/workflows/deploy.yml`), with **Terraform as the only deployer**. Pull requests run the tests only; pushes to `main` run everything:

1. `go vet` and `go test -race`, plus the JavaScript tests
2. Build the image, stamped with the commit SHA
3. **Run the container on the runner and smoke-test it** (page, assets, headers, health check, and a graceful JSON 502 with a dummy key) before anything is pushed
4. Push to `gcr.io` (Artifact Registry)
5. `terraform plan` / `apply` with `image_tag=<commit>`
6. Verify the live service returns real weather

Previously two Cloud Build triggers ran as a project Owner: a Docker pipeline that deployed to a different service (`golang-service`), and a Terraform pipeline that reset the live image to an old pinned tag. Both triggers are gone; this workflow is the one path to production.

## Run locally

```bash
cd dockerbuild_image_code
OPENWEATHER_API_KEY=<your key> go run .     # http://localhost:8080 (without the variable it reads Secret Manager)
go test -race ./...                          # Go tests (OpenWeather is faked, no network needed)
node --test tests/format.test.js             # unit conversion, time zones, chart math
```

## Notes

- OpenWeather's geocoder matches whole place names, so suggestions appear once a full city name is typed ("springfield", not "springf").
- OpenWeather only accepts two-letter US state codes when followed by `US`, so the server rewrites "Austin, TX" to `Austin,TX,US`.
