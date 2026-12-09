(function () {
  var root = document.documentElement;
  root.classList.add("js");

  var htmlLanguages = {
    zh: "zh-CN",
    en: "en",
    ja: "ja",
    ko: "ko",
  };

  var match = /\/(en|ja|ko)\/?$/.exec(window.location.pathname || "");
  var locale = match ? match[1] : "zh";

  root.lang = htmlLanguages[locale];
  root.dataset.locale = locale;
})();
