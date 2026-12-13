// Pure display helpers (window.Wx in the browser, require() in Node tests).
// The API always returns metric values; these convert for the °F/°C toggle without refetching.
(function (root) {
  "use strict";

  const isImperial = (units) => units === "imperial";

  function temp(celsius, units) {
    const v = isImperial(units) ? (celsius * 9) / 5 + 32 : celsius;
    return `${Math.round(v)}°`;
  }

  function speed(metersPerSecond, units) {
    return isImperial(units)
      ? `${Math.round(metersPerSecond * 2.23694)} mph`
      : `${Math.round(metersPerSecond * 3.6)} km/h`;
  }

  function distance(meters, units) {
    const v = isImperial(units) ? meters / 1609.344 : meters / 1000;
    return `${v >= 10 ? Math.round(v) : v.toFixed(1)} ${isImperial(units) ? "mi" : "km"}`;
  }

  function pressure(hPa, units) {
    return isImperial(units) ? `${(hPa * 0.02953).toFixed(2)} inHg` : `${Math.round(hPa)} hPa`;
  }

  const COMPASS = ["N", "NNE", "NE", "ENE", "E", "ESE", "SE", "SSE", "S", "SSW", "SW", "WSW", "W", "WNW", "NW", "NNW"];
  function compass(degrees) {
    return COMPASS[Math.round((((degrees % 360) + 360) % 360) / 22.5) % 16];
  }

  // OpenWeather's air quality index: 1 (good) to 5 (very poor).
  const AQI = {
    1: { label: "Good", level: "good", advice: "Air quality is great. Enjoy time outside." },
    2: { label: "Fair", level: "fair", advice: "Acceptable for most people. Unusually sensitive people may want to limit long, intense activity outdoors." },
    3: { label: "Moderate", level: "moderate", advice: "Sensitive groups (asthma, heart or lung conditions, children, older adults) should take it easier outdoors." },
    4: { label: "Poor", level: "poor", advice: "Everyone may feel effects. Sensitive groups should avoid long or intense outdoor activity." },
    5: { label: "Very poor", level: "very-poor", advice: "Health alert: limit time outdoors and keep windows closed if you can." },
  };
  function aqiInfo(aqi) {
    return AQI[aqi] || { label: "Unknown", level: "unknown", advice: "Air quality data isn't available right now." };
  }

  const POLLUTANTS = {
    pm2_5: "PM2.5", pm10: "PM10", o3: "Ozone (O₃)", no2: "Nitrogen dioxide (NO₂)", so2: "Sulfur dioxide (SO₂)", co: "Carbon monoxide (CO)",
  };

  // Background theme for the page, from OpenWeather's condition and icon ("10n" = rain at night).
  function sky(condition) {
    const main = (condition && condition.main) || "";
    const night = ((condition && condition.icon) || "").endsWith("n");
    if (main === "Clear") return night ? "clear-night" : "clear-day";
    if (main === "Clouds") return night ? "cloudy-night" : "clouds";
    if (main === "Rain" || main === "Drizzle") return "rain";
    if (main === "Thunderstorm") return "storm";
    if (main === "Snow") return "snow";
    if (main) return "mist"; // Mist, Fog, Haze, Smoke, Dust, Sand, Ash, Squall, Tornado
    return "default";
  }

  const ICONS = {
    "01d": "☀️", "01n": "🌙", "02d": "🌤️", "02n": "☁️", "03d": "⛅", "03n": "☁️", "04d": "☁️", "04n": "☁️",
    "09d": "🌧️", "09n": "🌧️", "10d": "🌦️", "10n": "🌧️", "11d": "⛈️", "11n": "⛈️", "13d": "❄️", "13n": "❄️",
    "50d": "🌫️", "50n": "🌫️",
  };
  function icon(code) {
    return ICONS[code] || "🌡️";
  }

  // OpenWeather gives Unix seconds plus the city's UTC offset; format in the city's own time.
  function cityDate(unix, offset) {
    return new Date((unix + offset) * 1000);
  }
  function clock(unix, offset) {
    return cityDate(unix, offset).toLocaleTimeString("en-US", { hour: "numeric", minute: "2-digit", timeZone: "UTC" });
  }
  function hourLabel(unix, offset) {
    return cityDate(unix, offset).toLocaleTimeString("en-US", { hour: "numeric", timeZone: "UTC" });
  }
  function weekday(isoDate, todayIso) {
    if (isoDate === todayIso) return "Today";
    return new Date(`${isoDate}T12:00:00Z`).toLocaleDateString("en-US", { weekday: "short", timeZone: "UTC" });
  }
  function isoDate(unix, offset) {
    return cityDate(unix, offset).toISOString().slice(0, 10);
  }

  function capitalize(text) {
    return text ? text[0].toUpperCase() + text.slice(1) : "";
  }

  // Geometry for the 24-hour chart: a smooth-enough temperature line plus rain-chance bars.
  function chart(temps, pops, { width = 640, height = 160, pad = 24 } = {}) {
    const n = temps.length;
    if (!n) return { line: "", area: "", points: [], bars: [] };
    const lo = Math.min(...temps);
    const hi = Math.max(...temps);
    const span = hi - lo || 1;
    const step = n > 1 ? (width - pad * 2) / (n - 1) : 0;
    const points = temps.map((t, i) => ({
      x: +(pad + i * step).toFixed(1),
      y: +(pad + (1 - (t - lo) / span) * (height - pad * 2)).toFixed(1),
    }));
    const line = points.map((p, i) => `${i ? "L" : "M"}${p.x} ${p.y}`).join(" ");
    const area = `${line} L${points[n - 1].x} ${height} L${points[0].x} ${height} Z`;
    const barWidth = Math.max(4, step * 0.35);
    const bars = pops.map((pop, i) => {
      const h = +(Math.max(0, Math.min(1, pop)) * (height * 0.45)).toFixed(1);
      return { x: +(points[i].x - barWidth / 2).toFixed(1), y: +(height - h).toFixed(1), width: +barWidth.toFixed(1), height: h };
    });
    return { line, area, points, bars };
  }

  const api = {
    temp, speed, distance, pressure, compass, aqiInfo, POLLUTANTS, sky, icon,
    clock, hourLabel, weekday, isoDate, capitalize, chart,
  };
  if (typeof module !== "undefined" && module.exports) module.exports = api;
  else root.Wx = api;
})(typeof window !== "undefined" ? window : globalThis);
