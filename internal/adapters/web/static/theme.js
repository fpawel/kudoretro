(() => {
  const storageKey = "kudoretro-theme";
  const button = document.querySelector("[data-theme-toggle]");
  const systemTheme = window.matchMedia("(prefers-color-scheme: dark)");
  let explicitChoice = false;

  const savedTheme = () => {
    try {
      return localStorage.getItem(storageKey);
    } catch (_) {
      return null;
    }
  };

  const currentTheme = () =>
    document.documentElement.dataset.theme ||
    (systemTheme.matches ? "dark" : "light");

  const updateButton = () => {
    if (!button) return;
    const targetTheme = currentTheme() === "dark" ? "light" : "dark";
    const label = targetTheme === "light" ? (document.body.dataset.themeLight || "Light theme") : (document.body.dataset.themeDark || "Dark theme");
    button.setAttribute("aria-label", label);
    if (button.hasAttribute("data-hint-title")) button.removeAttribute("title");
    else button.title = label;
  };

  const initialTheme = savedTheme();
  explicitChoice = initialTheme === "light" || initialTheme === "dark";
  updateButton();

  button?.addEventListener("click", () => {
    const theme = currentTheme() === "dark" ? "light" : "dark";
    try {
      localStorage.setItem(storageKey, theme);
    } catch (_) {
      delete document.documentElement.dataset.theme;
      explicitChoice = false;
      updateButton();
      return;
    }
    document.documentElement.dataset.theme = theme;
    explicitChoice = true;
    updateButton();
  });

  systemTheme.addEventListener("change", () => {
    const stored = savedTheme();
    if (explicitChoice || stored === "light" || stored === "dark") return;
    delete document.documentElement.dataset.theme;
    updateButton();
  });
})();
