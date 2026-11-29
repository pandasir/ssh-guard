(function () {
  var root = document.documentElement;
  root.classList.add("js");

  var htmlLanguages = {
    zh: "zh-CN",
    en: "en",
    ja: "ja",
    ko: "ko",
  };

  function normalize(value) {
    var tag = String(value || "")
      .trim()
      .toLowerCase();
    if (tag === "zh" || tag.indexOf("zh-") === 0) return "zh";
    if (tag === "en" || tag.indexOf("en-") === 0) return "en";
    if (tag === "ja" || tag.indexOf("ja-") === 0) return "ja";
    if (tag === "ko" || tag.indexOf("ko-") === 0) return "ko";
    return "";
  }

  try {
    var fromQuery = normalize(new URLSearchParams(window.location.search).get("lang"));
    var stored = normalize(window.localStorage.getItem("ssh-guard.locale"));
    var initial = fromQuery || stored;
    if (initial) {
      root.lang = htmlLanguages[initial];
      root.dataset.locale = initial;
    }
  } catch {
    // The module applies the locale after it loads when storage is unavailable.
  }
})();
