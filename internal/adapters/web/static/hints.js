(() => {
  const tip = document.getElementById("control-hint");
  if (!tip) return;

  const title = tip.querySelector(".control-hint-title");
  const text = tip.querySelector(".control-hint-text");
  let source = null;
  let timer = 0;
  let focusSource = null;
  let frame = 0;
  let hiddenAt = 0;
  const warnedSources = new WeakSet();

  const hasBox = element => {
    const bounds = element.getBoundingClientRect();
    if (bounds.width > 0 && bounds.height > 0) return true;
    if (!warnedSources.has(element)) {
      console.warn("Cannot show control hint for an element without a box:", element.dataset.hintKey || element.dataset.hintTitle);
      warnedSources.add(element);
    }
    return false;
  };

  const eligible = element => {
    if (!element?.isConnected) return false;
    if (element.matches(":hover")) return true;
    const active = document.activeElement;
    return element === focusSource && active && element.contains(active) && active.matches(":focus-visible");
  };

  const hide = () => {
    window.clearTimeout(timer);
    timer = 0;
    if (source) {
      hiddenAt = performance.now();
      const previous = source.dataset.hintPreviousDescribedby;
      if (previous === undefined) source.removeAttribute("aria-describedby");
      else source.setAttribute("aria-describedby", previous);
      delete source.dataset.hintPreviousDescribedby;
    }
    source = null;
    tip.hidden = true;
    cancelAnimationFrame(frame);
  };

  const place = element => {
    tip.hidden = false;
    const target = element.getBoundingClientRect();
    const box = tip.getBoundingClientRect();
    const gap = 7;
    let left = target.left;
    if (left + box.width > window.innerWidth - 8) left = window.innerWidth - box.width - 8;
    left = Math.max(8, left);
    let top = target.bottom + gap;
    if (top + box.height > window.innerHeight - 8) top = Math.max(8, target.top - box.height - gap);
    tip.style.left = `${left}px`;
    tip.style.top = `${top}px`;
  };

  const show = (element, delay) => {
    if (source === element && !tip.hidden) return;
    if (source && source !== element) {
      hide();
      delay = 0;
    }
    window.clearTimeout(timer);
    timer = window.setTimeout(() => {
      if (!eligible(element) || !hasBox(element)) return hide();
      source = element;
      title.textContent = element.dataset.hintTitle;
      text.textContent = element.dataset.hintText || "";
      text.hidden = !text.textContent;
      source.dataset.hintPreviousDescribedby = source.getAttribute("aria-describedby") ?? "";
      source.setAttribute("aria-describedby", "control-hint");
      place(source);
      frame = requestAnimationFrame(check);
    }, delay);
  };

  const check = () => {
    if (!source || !eligible(source) || !hasBox(source)) return hide();
    place(source);
    frame = requestAnimationFrame(check);
  };

  document.addEventListener("pointerover", event => {
    const element = event.target.closest?.("[data-hint-title]");
    if (element) show(element, source || performance.now() - hiddenAt < 300 ? 0 : 180);
  });
  document.addEventListener("pointerout", event => {
    const leaving = event.target.closest?.("[data-hint-title]");
    if (!leaving || leaving === event.relatedTarget?.closest?.("[data-hint-title]")) return;
    if (source === leaving) hide();
    else { window.clearTimeout(timer); timer = 0; }
  });
  document.addEventListener("pointerdown", hide, true);
  document.addEventListener("click", hide, true);
  document.addEventListener("focusin", event => {
    const element = event.target.closest?.("[data-hint-title]");
    focusSource = element && event.target.matches(":focus-visible") ? element : null;
    if (focusSource) show(focusSource, 180);
  });
  document.addEventListener("focusout", event => {
    if (focusSource === event.target) focusSource = null;
    hide();
  });
  document.addEventListener("blur", hide, true);
  document.addEventListener("keydown", event => { if (event.key === "Escape") hide(); });
  document.addEventListener("scroll", hide, true);
  window.addEventListener("scroll", hide, true);
  window.addEventListener("blur", hide);
  document.addEventListener("visibilitychange", hide);
  ["htmx:beforeSwap", "htmx:oobBeforeSwap", "htmx:beforeCleanupElement", "htmx:sseMessage"].forEach(name => document.addEventListener(name, hide, true));
  window.addEventListener("resize", hide);
})();
