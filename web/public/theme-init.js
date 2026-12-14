// Applies the saved colour theme before the first paint, so a page set to light never flashes dark
// (and the other way round). A blocking script from the same origin: the page's CSP allows no
// inline script. The same rules as src/theme.ts, which keeps it up to date afterwards.
(function () {
  var mode = "system";
  var scheme = "motita";
  try {
    var raw = JSON.parse(localStorage.getItem("motita.ui.theme") || "{}");
    if (raw.mode === "light" || raw.mode === "dark") {
      mode = raw.mode;
    }
    if (/^(motita|violet|forest|amber|rose|graphite|slate|midnight|dusk|coffee|ember|olive|sand)$/.test(raw.scheme)) {
      scheme = raw.scheme;
    }
  } catch (e) {
    /* the defaults */
  }
  if (mode === "system") {
    mode = "dark";
    if (matchMedia("(prefers-color-scheme: light)").matches) {
      mode = "light";
    }
  }
  var root = document.documentElement;
  // The background image is opt-in (Settings -> Appearance), the same rule as src/uiPrefs.ts.
  var wallpaper = "off";
  try {
    if (localStorage.getItem("motita.ui.wallpaper") === "on") {
      wallpaper = "on";
    }
  } catch (e) {
    /* off */
  }
  root.dataset.wallpaper = wallpaper;
  root.dataset.mode = mode;
  root.dataset.scheme = scheme;
  root.style.colorScheme = mode;
  var bar = document.querySelector('meta[name="theme-color"]');
  if (bar) {
    var color = "#0f1012";
    if (mode === "light") {
      color = "#f6f7f9";
    }
    bar.setAttribute("content", color);
  }
  var cs = document.querySelector('meta[name="color-scheme"]');
  if (cs) {
    cs.setAttribute("content", mode);
  }
})();
