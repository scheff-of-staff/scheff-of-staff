// The coding setup page (templates/coding_setup.html). The page's policy
// runs no inline script, so this is a file.
(function () {
  "use strict";

  // Installing the maker App made here happens on GitHub, in a tab of
  // its own: when this page is shown again after its install link was
  // followed, it runs Check on GitHub by itself, so the page left behind
  // says what GitHub knows now.
  var away = false;
  function followed(e) {
    if (e.target instanceof Element && e.target.closest("a[data-maker-install]")) {
      away = true;
    }
  }
  // A click, or a middle click that opens the link in a new tab.
  document.addEventListener("click", followed);
  document.addEventListener("auxclick", followed);
  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState !== "visible" || !away) {
      return;
    }
    away = false;
    var check = document.querySelector("[data-maker-install-check]");
    if (check && !check.disabled) {
      check.click();
    }
  });

  // A step that asks first answers under its button, ending with the
  // button that confirms; on a phone that one can land below the fold.
  // Bring it into view, moving the page no more than that.
  document.addEventListener("htmx:afterSettle", function (e) {
    var t = e.target;
    if (!(t instanceof Element) || !t.matches("#maker-app-start, #maker-key-result, #maker-key-back")) {
      return;
    }
    var confirm = t.querySelector(".cs-actions button");
    if (confirm) {
      confirm.scrollIntoView({ block: "nearest" });
    }
  });
})();
