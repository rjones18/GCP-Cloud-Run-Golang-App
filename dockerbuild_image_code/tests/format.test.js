// Run with: node --test tests/format.test.js
const test = require("node:test");
const assert = require("node:assert/strict");
const Wx = require("../web/static/js/format.js");

test("temperature in both units", () => {
  assert.equal(Wx.temp(0, "imperial"), "32°");
  assert.equal(Wx.temp(100, "imperial"), "212°");
  assert.equal(Wx.temp(-40, "imperial"), "-40°");
  assert.equal(Wx.temp(21.6, "metric"), "22°");
});

test("wind, visibility and pressure conversions", () => {
  assert.equal(Wx.speed(10, "imperial"), "22 mph");
  assert.equal(Wx.speed(10, "metric"), "36 km/h");
  assert.equal(Wx.distance(10000, "metric"), "10 km");
  assert.equal(Wx.distance(10000, "imperial"), "6.2 mi");
  assert.equal(Wx.distance(500, "metric"), "0.5 km");
  assert.equal(Wx.pressure(1013, "metric"), "1013 hPa");
  assert.equal(Wx.pressure(1013, "imperial"), "29.91 inHg");
});

test("compass directions", () => {
  assert.equal(Wx.compass(0), "N");
  assert.equal(Wx.compass(359), "N");
  assert.equal(Wx.compass(22.5), "NNE");
  assert.equal(Wx.compass(90), "E");
  assert.equal(Wx.compass(225), "SW");
  assert.equal(Wx.compass(-90), "W");
});

test("air quality labels", () => {
  assert.equal(Wx.aqiInfo(1).label, "Good");
  assert.equal(Wx.aqiInfo(5).level, "very-poor");
  assert.equal(Wx.aqiInfo(9).label, "Unknown");
});

test("sky themes from conditions", () => {
  assert.equal(Wx.sky({ main: "Clear", icon: "01d" }), "clear-day");
  assert.equal(Wx.sky({ main: "Clear", icon: "01n" }), "clear-night");
  assert.equal(Wx.sky({ main: "Drizzle", icon: "09d" }), "rain");
  assert.equal(Wx.sky({ main: "Thunderstorm", icon: "11d" }), "storm");
  assert.equal(Wx.sky({ main: "Haze", icon: "50d" }), "mist");
  assert.equal(Wx.sky(null), "default");
});

test("times are shown in the city's own time zone", () => {
  // 2026-12-12 18:00 UTC; Chicago is UTC-6
  const unix = Date.UTC(2026, 11, 12, 18, 0) / 1000;
  assert.equal(Wx.clock(unix, -6 * 3600), "12:00 PM");
  assert.equal(Wx.hourLabel(unix, 9 * 3600), "3 AM"); // Tokyo, next day
  assert.equal(Wx.isoDate(unix, 9 * 3600), "2026-12-13");
  assert.equal(Wx.weekday("2026-12-13", "2026-12-12"), "Sun");
  assert.equal(Wx.weekday("2026-12-12", "2026-12-12"), "Today");
});

test("chart geometry", () => {
  const c = Wx.chart([10, 20, 15], [0, 0.5, 1], { width: 100, height: 100, pad: 10 });
  assert.deepEqual(c.points.map((p) => p.x), [10, 50, 90]);
  assert.equal(c.points[1].y, 10);  // highest temp at the top
  assert.equal(c.points[0].y, 90);  // lowest at the bottom
  assert.ok(c.line.startsWith("M10 90 L50 10"));
  assert.ok(c.area.endsWith("Z"));
  assert.equal(c.bars[0].height, 0);
  assert.equal(c.bars[2].height, 45); // 100% rain = 45% of chart height
  assert.deepEqual(Wx.chart([], []).points, []);
  assert.equal(Wx.chart([5, 5], [0, 0]).points[0].y, Wx.chart([5, 5], [0, 0]).points[1].y); // flat line, no NaN
});
