// KIN-157: applies the theme picked in the user menu before the first paint (a classic script in <head>: CSP allows
// same-origin scripts only). In the Telegram Mini App webapp.ts replaces it with Telegram's theme.
try {
  var t = window.localStorage.getItem("kindevai.theme");
  if (t === "light" || t === "dark") {
    document.documentElement.dataset.theme = t;
    // The browser's bar takes the header's colour (--surface), as in ui/theme.ts.
    var metas = document.querySelectorAll('meta[name="theme-color"]');
    for (var i = 0; i < metas.length; i++) metas[i].setAttribute("content", t === "dark" ? "#242420" : "#ffffff");
  }
} catch (e) {
  // storage blocked: the theme follows the system
}
