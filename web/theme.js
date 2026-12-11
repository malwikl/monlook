(() => {
  const root = document.documentElement;
  const preference = window.matchMedia("(prefers-color-scheme: light)");
  let selected;

  try {
    selected = localStorage.getItem("monlook-theme");
  } catch {
    // The theme can still be changed for the current page.
  }

  function applyTheme() {
    const light = selected === "light" || (selected !== "dark" && preference.matches);
    root.dataset.theme = light ? "light" : "dark";
    const toggle = document.getElementById("theme-toggle");
    if (toggle) {
      const label = light ? "Switch to dark mode" : "Switch to light mode";
      toggle.setAttribute("aria-label", label);
      toggle.title = label;
    }
  }

  applyTheme();
  preference.addEventListener("change", applyTheme);
  document.addEventListener("DOMContentLoaded", () => {
    const toggle = document.getElementById("theme-toggle");
    toggle.hidden = false;
    applyTheme();
    toggle.addEventListener("click", () => {
      selected = root.dataset.theme === "light" ? "dark" : "light";
      try {
        localStorage.setItem("monlook-theme", selected);
      } catch {
        // Keep the new theme for the current page.
      }
      applyTheme();
    });
  });
})();
