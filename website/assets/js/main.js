/* XDownload Official Site — main.js */
(function () {
  "use strict";

  var SOFTWARE_VERSION = "v1.4.19";

  var SITE_VERSION = "v1.5.20";

  /* ----- 当前导航高亮 ----- */
  var path = (location.pathname.split("/").pop() || "index.html").toLowerCase();
  document.querySelectorAll(".nav-links a").forEach(function (a) {
    var href = (a.getAttribute("href") || "").toLowerCase();
    if (href === path || (path === "" && href === "index.html")) {
      a.classList.add("active");
    }
  });

  /* ----- 移动端汉堡菜单 ----- */
  var toggle = document.querySelector(".nav-toggle");
  var links = document.querySelector(".nav-links");
  if (toggle && links) {
    toggle.addEventListener("click", function () {
      toggle.classList.toggle("open");
      links.classList.toggle("open");
      toggle.setAttribute("aria-expanded", links.classList.contains("open") ? "true" : "false");
    });
    // 点击链接后自动收起
    links.querySelectorAll("a").forEach(function (a) {
      a.addEventListener("click", function () {
        toggle.classList.remove("open");
        links.classList.remove("open");
      });
    });
  }

  /* ----- 版本号占位注入 ----- */
  document.querySelectorAll("[data-version]").forEach(function (el) {
    el.textContent = SOFTWARE_VERSION;
  });

  /* ----- 页脚官网版本徽标（对齐 EasySSH：版权声明之后显示官网版本） ----- */
  var isEn = location.pathname.toLowerCase().indexOf("/en/") !== -1;
  document.querySelectorAll("[data-site-ver]").forEach(function (el) {
    el.textContent = (isEn ? " \u00b7 Site version " : " \u00b7 \u5b98\u7f51\u7248\u672c ") + SITE_VERSION;
  });

  /* ----- 手册侧栏目录当前页高亮（TOC-ON 20261120） ----- */
  document.querySelectorAll(".doc-toc a").forEach(function (a) {
    var href = a.getAttribute("href") || "";
    var path = location.pathname.split("/").pop();
    if (path && href === path) a.classList.add("on");
  });

  /* ----- 页脚年份 ----- */
  document.querySelectorAll("[data-year]").forEach(function (el) {
    el.textContent = new Date().getFullYear();
  });

  /* ----- 亮/暗主题切换（R-20261129-007） -----
   * 状态存 localStorage 键 xd.site-theme（"light"/"dark"）；
   * 无显式偏好时默认跟随 prefers-color-scheme（head 内联守卫脚本已先行设置 data-theme）。
   */
  var THEME_KEY = "xd.site-theme";
  var rootEl = document.documentElement;
  var themeBtn = document.querySelector(".theme-toggle");

  function currentTheme() {
    return rootEl.getAttribute("data-theme") === "light" ? "light" : "dark";
  }

  function applyTheme(t) {
    rootEl.setAttribute("data-theme", t);
    if (themeBtn) {
      themeBtn.setAttribute("aria-label",
        (document.documentElement.lang || "").indexOf("en") === 0
          ? (t === "light" ? "Switch to dark theme" : "Switch to light theme")
          : (t === "light" ? "切换到暗色主题" : "切换到亮色主题"));
    }
  }

  if (themeBtn) {
    themeBtn.classList.add("ready");
    themeBtn.addEventListener("click", function () {
      var next = currentTheme() === "light" ? "dark" : "light";
      try { localStorage.setItem(THEME_KEY, next); } catch (e) { /* 隐私模式忽略 */ }
      applyTheme(next);
    });
    applyTheme(currentTheme());
  }

  // 用户未显式选择时，跟随系统主题变化
  if (window.matchMedia) {
    var mq = window.matchMedia("(prefers-color-scheme: light)");
    var follow = function (ev) {
      var stored = null;
      try { stored = localStorage.getItem(THEME_KEY); } catch (e) { /* ignore */ }
      if (stored !== "light" && stored !== "dark") {
        applyTheme(ev.matches ? "light" : "dark");
      }
    };
    if (mq.addEventListener) mq.addEventListener("change", follow);
    else if (mq.addListener) mq.addListener(follow);
  }
})();
