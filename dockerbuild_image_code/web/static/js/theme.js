// Color theme. Runs in <head> so a saved choice applies before the page paints (no flash);
// the button is wired up once the page loads. "auto" follows the operating system setting.
(function () {
  "use strict";
  var THEMES = [["auto", "🌓 Auto"], ["light", "☀️ Light"], ["dark", "🌙 Dark"]];
  var root = document.documentElement;

  try {
    var saved = localStorage.getItem("theme");
    if (saved === "light" || saved === "dark") root.dataset.theme = saved;
  } catch (e) { /* storage blocked: follow the system */ }

  function apply(theme, button) {
    if (theme === "auto") delete root.dataset.theme;
    else root.dataset.theme = theme;
    button.textContent = THEMES.filter(function (t) { return t[0] === theme; })[0][1];
    button.setAttribute("aria-label", "Color theme: " + theme + ". Click to change.");
  }

  document.addEventListener("DOMContentLoaded", function () {
    var button = document.getElementById("theme-btn");
    if (!button) return;
    apply(root.dataset.theme || "auto", button);
    button.addEventListener("click", function () {
      var names = THEMES.map(function (t) { return t[0]; });
      var next = names[(names.indexOf(root.dataset.theme || "auto") + 1) % names.length];
      try { localStorage.setItem("theme", next); } catch (e) { /* this visit only */ }
      apply(next, button);
    });
  });
})();
