"use strict";

const Wx = window.Wx;
const $ = (id) => document.getElementById(id);
const FAVORITES_KEY = "favorites";
const RECENTS_KEY = "recents";
const UNITS_KEY = "units";
const MAX_FAVORITES = 8;
const MAX_RECENTS = 6;

let report = null;
let units = loadJSON(UNITS_KEY, null) || (navigator.language === "en-US" ? "imperial" : "metric");
let activeIndex = -1;
let searchTimer = null;
let searchController = null;
let reportController = null;

// ----------------------------------------------------------------- helpers ---

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function loadJSON(key, fallback) {
  try {
    const v = JSON.parse(localStorage.getItem(key));
    return v === null ? fallback : v;
  } catch (e) {
    return fallback;
  }
}

function saveJSON(key, value) {
  try { localStorage.setItem(key, JSON.stringify(value)); } catch (e) { /* storage blocked */ }
}

function setStatus(text, isError = false) {
  $("status").textContent = text;
  $("status").classList.toggle("error", isError);
}

const sameSpot = (a, b) => Math.abs(a.lat - b.lat) < 0.01 && Math.abs(a.lon - b.lon) < 0.01;

// ---------------------------------------------------------------- loading ---

async function loadWeather(params, { push = true } = {}) {
  closeSuggestions();
  if (reportController) reportController.abort();
  reportController = new AbortController();
  setStatus("Getting the latest weather…");
  try {
    const resp = await fetch(`/api/weather?${new URLSearchParams(params)}`, { signal: reportController.signal });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      setStatus(data.error || "Something went wrong. Please try again.", true);
      return;
    }
    report = data;
    render();
    setStatus("");
    $("search-input").value = report.place.label;
    rememberRecent(report.place);
    const url = `?lat=${report.place.lat.toFixed(4)}&lon=${report.place.lon.toFixed(4)}`;
    if (push) history.pushState({ lat: report.place.lat, lon: report.place.lon }, "", url);
    else history.replaceState({ lat: report.place.lat, lon: report.place.lon }, "", url);
  } catch (err) {
    if (err.name !== "AbortError") setStatus("Network error. Check your connection and try again.", true);
  }
}

// ---------------------------------------------------------------- render ---

function render() {
  if (!report) return;
  const { place, current, timezone_offset: tz } = report;
  document.body.dataset.sky = Wx.sky(current.condition);
  document.title = `${Wx.temp(current.temp, units)} ${place.name || place.label} · ClimateCanvas`;
  $("intro").hidden = true;
  $("report").hidden = false;

  $("place").textContent = place.label;
  $("local-time").textContent = `Local time ${Wx.clock(Math.floor(Date.now() / 1000), tz)} · updated ${Wx.clock(current.time, tz)}`;
  $("hero-icon").textContent = Wx.icon(current.condition.icon);
  $("hero-temp").textContent = Wx.temp(current.temp, units);
  $("hero-desc").textContent = Wx.capitalize(current.condition.description);
  $("hero-feels").textContent = `Feels like ${Wx.temp(current.feels_like, units)}`;
  const today = report.daily[0];
  $("hero-range").textContent = today ? `H ${Wx.temp(today.max, units)} · L ${Wx.temp(today.min, units)}` : "";
  renderSaveButton();
  renderHourly();
  renderDaily();
  renderDetails();
  renderAir();
}

const SVG = "http://www.w3.org/2000/svg";
function svgEl(tag, attrs) {
  const node = document.createElementNS(SVG, tag);
  Object.entries(attrs).forEach(([k, v]) => node.setAttribute(k, v));
  return node;
}

function renderHourly() {
  const hours = report.hourly;
  const temps = hours.map((h) => h.temp);
  const geo = Wx.chart(temps, hours.map((h) => h.pop), { width: 640, height: 160, pad: 24 });
  const svg = $("hourly-chart");
  svg.replaceChildren(
    ...geo.bars.map((b) => svgEl("rect", { x: b.x, y: b.y, width: b.width, height: b.height, rx: 3, class: "rain-bar" })),
    svgEl("path", { d: geo.area, class: "temp-area" }),
    svgEl("path", { d: geo.line, class: "temp-line" }),
    ...geo.points.map((p) => svgEl("circle", { cx: p.x, cy: p.y, r: 4, class: "temp-dot" })),
  );
  $("hourly-list").replaceChildren(...hours.map((h) => {
    const li = el("li");
    li.append(
      el("span", "muted", Wx.hourLabel(h.time, report.timezone_offset)),
      el("span", "hour-icon", Wx.icon(h.condition.icon)),
      el("strong", "", Wx.temp(h.temp, units)),
      el("span", "rain", h.pop >= 0.1 ? `💧${Math.round(h.pop * 100)}%` : ""),
    );
    li.title = Wx.capitalize(h.condition.description);
    return li;
  }));
}

function renderDaily() {
  const todayIso = Wx.isoDate(Math.floor(Date.now() / 1000), report.timezone_offset);
  const days = report.daily;
  const lo = Math.min(...days.map((d) => d.min));
  const hi = Math.max(...days.map((d) => d.max));
  const span = hi - lo || 1;
  $("daily-list").replaceChildren(...days.map((d) => {
    const li = el("li");
    const range = el("span", "range-track");
    const fill = el("span", "range-fill");
    fill.style.left = `${((d.min - lo) / span) * 100}%`;
    fill.style.right = `${((hi - d.max) / span) * 100}%`;
    range.append(fill);
    li.append(
      el("span", "day-name", Wx.weekday(d.date, todayIso)),
      el("span", "day-icon", Wx.icon(d.condition.icon)),
      el("span", "rain", d.pop >= 0.1 ? `💧${Math.round(d.pop * 100)}%` : ""),
      el("span", "muted day-lo", Wx.temp(d.min, units)),
      range,
      el("strong", "day-hi", Wx.temp(d.max, units)),
    );
    li.title = Wx.capitalize(d.condition.description);
    return li;
  }));
}

function detail(label, value, hint) {
  const wrap = el("div", "detail");
  const dd = el("dd", "", value);
  if (hint) dd.append(el("small", "muted", hint));
  wrap.append(el("dt", "", label), dd);
  return wrap;
}

function renderDetails() {
  const c = report.current;
  const tz = report.timezone_offset;
  const wind = `${Wx.speed(c.wind_speed, units)} ${Wx.compass(c.wind_deg)}`;
  $("details").replaceChildren(
    detail("Feels like", Wx.temp(c.feels_like, units)),
    detail("Humidity", `${c.humidity}%`),
    detail("Wind", wind, c.wind_gust ? `Gusts ${Wx.speed(c.wind_gust, units)}` : ""),
    detail("Pressure", Wx.pressure(c.pressure, units)),
    detail("Visibility", Wx.distance(c.visibility, units)),
    detail("Cloud cover", `${c.clouds}%`),
    detail("Sunrise", Wx.clock(c.sunrise, tz)),
    detail("Sunset", Wx.clock(c.sunset, tz)),
  );
  // Rotate the arrow to where the wind blows *to* (meteorological degrees say where it comes from).
  const arrow = el("span", "wind-arrow", "↑");
  arrow.style.transform = `rotate(${(c.wind_deg + 180) % 360}deg)`;
  arrow.setAttribute("aria-hidden", "true");
  $("details").children[2].querySelector("dd").prepend(arrow);
}

function renderAir() {
  const air = report.air;
  if (!air) {
    $("air").replaceChildren(el("p", "muted", "Air quality data isn't available for this location right now."));
    return;
  }
  const info = Wx.aqiInfo(air.aqi);
  const badge = el("div", `aqi aqi-${info.level}`);
  badge.append(el("strong", "aqi-num", String(air.aqi)), el("span", "", `${info.label}`));
  const scale = el("div", "aqi-scale");
  for (let i = 1; i <= 5; i++) {
    const seg = el("span", `aqi-seg aqi-${Wx.aqiInfo(i).level}`);
    if (i === air.aqi) seg.classList.add("active");
    scale.append(seg);
  }
  const list = el("dl", "pollutants");
  Object.entries(Wx.POLLUTANTS).forEach(([key, label]) => {
    if (air.components[key] === undefined) return;
    const row = el("div");
    row.append(el("dt", "", label), el("dd", "", `${air.components[key].toFixed(1)} µg/m³`));
    list.append(row);
  });
  $("air").replaceChildren(badge, scale, el("p", "advice", info.advice), list);
}

// -------------------------------------------------- favorites and recents ---

function favorites() { return loadJSON(FAVORITES_KEY, []); }
function recents() { return loadJSON(RECENTS_KEY, []); }

function rememberRecent(place) {
  const entry = { label: place.label, lat: place.lat, lon: place.lon };
  saveJSON(RECENTS_KEY, [entry, ...recents().filter((r) => !sameSpot(r, entry))].slice(0, MAX_RECENTS));
  renderSaved();
}

function renderSaveButton() {
  const saved = report && favorites().some((f) => sameSpot(f, report.place));
  $("save-btn").textContent = saved ? "★ Saved" : "☆ Save";
  $("save-btn").setAttribute("aria-pressed", String(Boolean(saved)));
}

function chip(entry, { removable = false, onRemove } = {}) {
  const wrap = el("span", "chip-wrap");
  const btn = el("button", "chip", entry.label.split(",")[0]);
  btn.type = "button";
  btn.title = entry.label;
  btn.addEventListener("click", () => loadWeather({ lat: entry.lat, lon: entry.lon }));
  wrap.append(btn);
  if (removable) {
    const x = el("button", "chip-x", "×");
    x.type = "button";
    x.setAttribute("aria-label", `Remove ${entry.label}`);
    x.addEventListener("click", onRemove);
    wrap.append(x);
  }
  return { wrap, btn };
}

function renderSaved() {
  const favs = favorites();
  const recent = recents().filter((r) => !favs.some((f) => sameSpot(f, r)));
  $("saved").hidden = !favs.length && !recent.length;

  const favNodes = favs.map((f) => {
    const { wrap, btn } = chip(f, {
      removable: true,
      onRemove: () => { saveJSON(FAVORITES_KEY, favorites().filter((x) => !sameSpot(x, f))); renderSaved(); renderSaveButton(); },
    });
    btn.prepend("★ ");
    const temp = el("span", "chip-temp", "…");
    btn.append(temp);
    fetch(`/api/current?lat=${f.lat}&lon=${f.lon}`)
      .then((r) => (r.ok ? r.json() : Promise.reject()))
      .then((c) => { temp.textContent = ` ${Wx.icon(c.condition.icon)} ${Wx.temp(c.temp, units)}`; temp.dataset.celsius = c.temp; temp.dataset.icon = c.condition.icon; })
      .catch(() => { temp.textContent = ""; });
    return wrap;
  });
  $("favorites-row").replaceChildren(...(favNodes.length ? [el("span", "row-label", "Saved"), ...favNodes] : []));
  $("recents-row").replaceChildren(...(recent.length ? [el("span", "row-label", "Recent"), ...recent.map((r) => chip(r).wrap)] : []));
}

$("save-btn").addEventListener("click", () => {
  if (!report) return;
  let favs = favorites();
  const place = report.place;
  if (favs.some((f) => sameSpot(f, place))) {
    favs = favs.filter((f) => !sameSpot(f, place));
    setStatus(`Removed ${place.label} from saved cities.`);
  } else if (favs.length >= MAX_FAVORITES) {
    setStatus(`You can save up to ${MAX_FAVORITES} cities. Remove one first.`, true);
    return;
  } else {
    favs.push({ label: place.label, lat: place.lat, lon: place.lon });
    setStatus(`Saved ${place.label}.`);
  }
  saveJSON(FAVORITES_KEY, favs);
  renderSaveButton();
  renderSaved();
});

$("share-btn").addEventListener("click", async () => {
  try {
    if (navigator.share) {
      await navigator.share({ title: `Weather in ${report.place.label}`, url: location.href });
    } else {
      await navigator.clipboard.writeText(location.href);
      setStatus("Link copied! Anyone with it will see this city's forecast.");
    }
  } catch (e) {
    if (e.name !== "AbortError") window.prompt("Copy this link:", location.href);
  }
});

// ------------------------------------------------------------------- units ---

function applyUnits(next) {
  units = next;
  saveJSON(UNITS_KEY, units);
  document.querySelectorAll("[data-units]").forEach((b) => b.setAttribute("aria-pressed", String(b.dataset.units === units)));
  render();
  document.querySelectorAll(".chip-temp[data-celsius]").forEach((t) => {
    t.textContent = ` ${Wx.icon(t.dataset.icon)} ${Wx.temp(Number(t.dataset.celsius), units)}`;
  });
}
document.querySelectorAll("[data-units]").forEach((b) => b.addEventListener("click", () => applyUnits(b.dataset.units)));

// ----------------------------------------------------- search and location ---

const input = $("search-input");
const list = $("suggestions");

function closeSuggestions() {
  list.hidden = true;
  list.replaceChildren();
  input.setAttribute("aria-expanded", "false");
  input.removeAttribute("aria-activedescendant");
  activeIndex = -1;
}

async function fetchSuggestions(q) {
  if (searchController) searchController.abort();
  searchController = new AbortController();
  try {
    const resp = await fetch(`/api/search?${new URLSearchParams({ q })}`, { signal: searchController.signal });
    const { results = [] } = await resp.json();
    if (!results.length || input.value.trim() !== q) return closeSuggestions();
    list.replaceChildren(...results.map((p, i) => {
      const li = el("li", "suggestion");
      li.id = `suggestion-${i}`;
      li.setAttribute("role", "option");
      li.textContent = p.label;
      li.addEventListener("mousedown", (e) => { e.preventDefault(); loadWeather({ lat: p.lat, lon: p.lon }); });
      li.dataset.lat = p.lat;
      li.dataset.lon = p.lon;
      return li;
    }));
    list.hidden = false;
    input.setAttribute("aria-expanded", "true");
    activeIndex = -1;
  } catch (err) {
    if (err.name !== "AbortError") closeSuggestions();
  }
}

input.addEventListener("input", () => {
  clearTimeout(searchTimer);
  const q = input.value.trim();
  if (q.length < 2) return closeSuggestions();
  searchTimer = setTimeout(() => fetchSuggestions(q), 250);
});

input.addEventListener("keydown", (e) => {
  const items = list.querySelectorAll("li");
  if (list.hidden || !items.length) return;
  const move = (i) => {
    items.forEach((li, j) => li.setAttribute("aria-selected", String(j === i)));
    activeIndex = i;
    input.setAttribute("aria-activedescendant", items[i].id);
  };
  if (e.key === "ArrowDown") { e.preventDefault(); move((activeIndex + 1) % items.length); }
  else if (e.key === "ArrowUp") { e.preventDefault(); move((activeIndex - 1 + items.length) % items.length); }
  else if (e.key === "Escape") { closeSuggestions(); }
  else if (e.key === "Enter" && activeIndex >= 0) {
    e.preventDefault();
    loadWeather({ lat: items[activeIndex].dataset.lat, lon: items[activeIndex].dataset.lon });
  }
});
input.addEventListener("blur", () => setTimeout(closeSuggestions, 120));

$("search-form").addEventListener("submit", (e) => {
  e.preventDefault();
  const q = input.value.trim();
  if (q) loadWeather({ q });
});

document.querySelectorAll("[data-example]").forEach((b) => b.addEventListener("click", () => loadWeather({ q: b.dataset.example })));

$("locate-btn").addEventListener("click", () => {
  if (!navigator.geolocation) {
    setStatus("Your browser can't share its location. Search for a city instead.", true);
    return;
  }
  setStatus("Finding your location…");
  navigator.geolocation.getCurrentPosition(
    (pos) => loadWeather({ lat: pos.coords.latitude.toFixed(4), lon: pos.coords.longitude.toFixed(4) }),
    (err) => setStatus(err.code === err.PERMISSION_DENIED
      ? "Location permission was denied. Search for a city instead."
      : "Couldn't get your location. Search for a city instead.", true),
    { timeout: 10000, maximumAge: 600000 },
  );
});

// ----------------------------------------------------------------- history ---

function loadFromUrl(push) {
  const params = new URLSearchParams(location.search);
  if (params.get("lat") && params.get("lon")) loadWeather({ lat: params.get("lat"), lon: params.get("lon") }, { push });
  else if (params.get("q")) loadWeather({ q: params.get("q") }, { push });
  else {
    report = null;
    document.body.dataset.sky = "default";
    $("report").hidden = true;
    $("intro").hidden = false;
    document.title = "ClimateCanvas · Weather, forecast and air quality";
  }
}

window.addEventListener("popstate", () => loadFromUrl(false));

applyUnits(units);
renderSaved();
loadFromUrl(false);
