(() => {
  document.documentElement.classList.add("has-theme-collapse");
  const storageKey = theme => `kudoretro:retro:${theme.dataset.retroId}:theme:${theme.dataset.themeId}:collapsed`;
  const upChevron = "m7 14 5-5 5 5";
  const downChevron = "m7 10 5 5 5-5";

  const isCollapsed = theme => {
    try {
      return sessionStorage.getItem(storageKey(theme)) === "1";
    } catch {
      return false;
    }
  };

  const setCollapsed = (theme, collapsed, persist = true) => {
    if (!theme) return;
    const toggle = theme.querySelector("[data-theme-collapse-toggle]");
    const cards = theme.querySelector(".board-theme-cards");
    if (!toggle || !cards) return;
    theme.classList.toggle("is-collapsed", collapsed);
    toggle.setAttribute("aria-expanded", String(!collapsed));
    toggle.setAttribute("aria-label", collapsed ? toggle.dataset.expandLabel : toggle.dataset.collapseLabel);
    toggle.querySelector("[data-theme-collapse-icon]")?.setAttribute("d", collapsed ? downChevron : upChevron);
    if (persist) {
      try {
        if (collapsed) sessionStorage.setItem(storageKey(theme), "1");
        else sessionStorage.removeItem(storageKey(theme));
      } catch {
        // Сворачивание работает и без доступного хранилища.
      }
    }
  };

  const syncColumnToggle = column => {
    const toggle = column.querySelector("[data-theme-column-toggle]");
    if (!toggle) return;
    const themes = [...column.querySelectorAll(":scope > .board-theme")];
    if (themes.length === 0) {
      toggle.hidden = true;
      return;
    }
    toggle.hidden = false;
    const allCollapsed = themes.every(theme => theme.classList.contains("is-collapsed"));
    const label = allCollapsed ? toggle.dataset.expandLabel : toggle.dataset.collapseLabel;
    toggle.setAttribute("aria-label", label);
    toggle.textContent = label;
    toggle.dataset.allCollapsed = String(allCollapsed);
  };

  const apply = root => {
    const themes = [];
    if (root instanceof Element && root.matches(".board-theme")) themes.push(root);
    if (root?.querySelectorAll) themes.push(...root.querySelectorAll(".board-theme"));
    for (const theme of themes) {
      const toggle = theme.querySelector("[data-theme-collapse-toggle]");
      if (!toggle) continue;
      toggle.hidden = false;
      setCollapsed(theme, isCollapsed(theme), false);
    }
    const columns = [];
    if (root instanceof Element && root.matches(".board-column-live")) columns.push(root);
    if (root?.querySelectorAll) columns.push(...root.querySelectorAll(".board-column-live"));
    for (const column of columns) syncColumnToggle(column);
  };

  document.addEventListener("click", event => {
    const toggle = event.target.closest("[data-theme-collapse-toggle]");
    if (toggle) {
      const theme = toggle.closest(".board-theme");
      setCollapsed(theme, toggle.getAttribute("aria-expanded") === "true");
      syncColumnToggle(theme?.closest(".board-column-live"));
      return;
    }

    const title = event.target.closest("[data-theme-collapse-title]");
    if (!title || event.target.closest("button, a, input, textarea, select, form")) return;
    const theme = title.closest(".board-theme");
    const toggleButton = theme?.querySelector("[data-theme-collapse-toggle]");
    if (!toggleButton) return;
    setCollapsed(theme, toggleButton.getAttribute("aria-expanded") === "true");
    syncColumnToggle(theme.closest(".board-column-live"));
  });

  document.addEventListener("click", event => {
    const toggle = event.target.closest("[data-theme-column-toggle]");
    if (!toggle) return;
    const column = toggle.closest(".board-column-live");
    const themes = [...(column?.querySelectorAll(":scope > .board-theme") ?? [])];
    const collapse = themes.some(theme => !theme.classList.contains("is-collapsed"));
    for (const theme of themes) setCollapsed(theme, collapse);
    syncColumnToggle(column);
  });

  document.addEventListener("htmx:oobAfterSwap", () => apply(document));
  document.addEventListener("DOMContentLoaded", () => apply(document));
})();
