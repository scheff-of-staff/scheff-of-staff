// The guides page: a file picked on the device fills the Add form's text
// box (and its name, if empty). It reads the file in the browser and
// sends nothing itself; the form's Add sends the text like any other.
(function () {
  "use strict";
  var MAX = 32768; // a repository's prompt files together

  function nameFrom(fileName) {
    var n = fileName.toLowerCase().replace(/[^a-z0-9._-]+/g, "-").replace(/^[^a-z0-9]+/, "");
    if (!/\.(md|txt)$/.test(n)) n = n.replace(/\.[^.]*$/, "") + ".md";
    return n.slice(-67);
  }

  document.addEventListener("change", function (event) {
    var input = event.target;
    if (!input || input.type !== "file" || !input.hasAttribute("data-fills")) return;
    var file = input.files && input.files[0];
    var text = document.getElementById(input.getAttribute("data-fills"));
    var name = document.getElementById(input.getAttribute("data-names"));
    if (!file || !text) return;
    if (file.size > MAX) {
      input.setCustomValidity("That file is over 32 KB, the most a repository's prompt files can hold together.");
      input.reportValidity();
      input.value = "";
      return;
    }
    input.setCustomValidity("");
    var reader = new FileReader();
    reader.onload = function () {
      text.value = String(reader.result);
      if (name && !name.value) name.value = nameFrom(file.name);
      text.focus();
    };
    reader.readAsText(file);
  });
})();
