# Build a static binary with the HTML/CSS/JS embedded (go:embed), then ship it in a
# distroless image: no shell or package manager, runs as a non-root user.
# Base images are pinned by digest; bump them deliberately (tags noted for readability).

# golang:1.27-alpine
FROM golang@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG APP_VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${APP_VERSION}" -o /out/climatecanvas .

# gcr.io/distroless/static-debian12:nonroot (includes CA certificates for HTTPS to OpenWeather)
FROM gcr.io/distroless/static-debian12@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/climatecanvas /climatecanvas
USER nonroot:nonroot
ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/climatecanvas"]
