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
  let pendingReplacement = null;
  let pointerX = Number.NaN;
  let pointerY = Number.NaN;
  const previousDescriptions = new WeakMap();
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
    pendingReplacement = null;
    window.clearTimeout(timer);
    timer = 0;
    if (source) {
      hiddenAt = performance.now();
      restoreDescription(source);
    }
    source = null;
    tip.hidden = true;
    cancelAnimationFrame(frame);
  };

  const restoreDescription = element => {
    if (!element) return;
    if (!previousDescriptions.has(element)) return;
    const previous = previousDescriptions.get(element);
    if (previous === null) element.removeAttribute("aria-describedby");
    else element.setAttribute("aria-describedby", previous);
    previousDescriptions.delete(element);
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

  const attach = element => {
    window.clearTimeout(timer);
    timer = 0;
    cancelAnimationFrame(frame);
    source = element;
    title.textContent = element.dataset.hintTitle;
    text.textContent = element.dataset.hintText || "";
    text.hidden = !text.textContent;
    if (!previousDescriptions.has(source)) previousDescriptions.set(source, source.getAttribute("aria-describedby"));
    source.setAttribute("aria-describedby", "control-hint");
    place(source);
    frame = requestAnimationFrame(check);
  };

  const pointerIsOver = element => {
    if (element.matches(":hover")) return true;
    return pointerCoordinatesAreOver(element);
  };

  const pointerCoordinatesAreOver = element => {
    if (!Number.isFinite(pointerX) || !Number.isFinite(pointerY)) return false;
    const underPointer = document.elementFromPoint(pointerX, pointerY);
    return Boolean(underPointer && (underPointer === element || element.contains(underPointer)));
  };

  const resumeReplacement = () => {
    if (!pendingReplacement) return;
    const pending = pendingReplacement;
    const replacements = [...document.querySelectorAll("[data-hint-instance][data-hint-title]")]
      .filter(element => element !== pending.oldElement && element.dataset.hintInstance === pending.key);
    const replacement = (pending.pointer && replacements.find(pointerCoordinatesAreOver))
      || (pending.focused && replacements[0]);
    if (!replacement) return hide();
    pendingReplacement = null;
    focusSource = pending.focused ? replacement : null;
    if (pending.focused) replacement.focus({ preventScroll: true });
    attach(replacement);
  };

  const beforeCleanup = event => {
    if (!source) return;
    const removed = event.detail?.elt;
    if (!removed || (removed !== source && !removed.contains(source))) return;
    const pointer = pointerIsOver(source);
    const focused = source === focusSource && source.contains(document.activeElement);
    const key = source.dataset.hintInstance;
    if (!key || (!pointer && !focused)) return hide();
    restoreDescription(source);
    pendingReplacement = { key, oldElement: source, pointer, focused };
    source = null;
    focusSource = null;
    cancelAnimationFrame(frame);
    frame = 0;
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
      attach(element);
    }, delay);
  };

  const check = () => {
    if (!source || !eligible(source) || !hasBox(source)) return hide();
    place(source);
    frame = requestAnimationFrame(check);
  };

  document.addEventListener("pointerover", event => {
    const element = event.target.closest?.("[data-hint-title]");
    if (pendingReplacement && element?.dataset.hintInstance === pendingReplacement.key) return resumeReplacement();
    if (pendingReplacement) hide();
    if (element) show(element, source || performance.now() - hiddenAt < 300 ? 0 : 180);
  });
  document.addEventListener("pointermove", event => {
    pointerX = event.clientX;
    pointerY = event.clientY;
  }, { passive: true });
  document.addEventListener("pointerout", event => {
    const leaving = event.target.closest?.("[data-hint-title]");
    if (!leaving || leaving === event.relatedTarget?.closest?.("[data-hint-title]")) return;
    if (source === leaving) hide();
    else { window.clearTimeout(timer); timer = 0; }
  });
  const hideUnlessSource = event => {
    const hinted = event.target.closest?.("[data-hint-title]");
    if ((source && hinted === source) || (pendingReplacement && hinted?.dataset.hintInstance === pendingReplacement.key)) return;
    hide();
  };
  document.addEventListener("pointerdown", hideUnlessSource, true);
  document.addEventListener("click", hideUnlessSource, true);
  document.addEventListener("focusin", event => {
    const element = event.target.closest?.("[data-hint-title]");
    focusSource = element && event.target.matches(":focus-visible") ? element : null;
    if (focusSource) show(focusSource, 180);
  });
  document.addEventListener("focusout", event => {
    if (pendingReplacement?.focused && (pendingReplacement.oldElement === event.target || pendingReplacement.oldElement.contains(event.target))) return;
    if (focusSource === event.target) focusSource = null;
    hide();
  });
  document.addEventListener("blur", event => {
    if (pendingReplacement?.focused && pendingReplacement.oldElement === event.target) return;
    hide();
  }, true);
  document.addEventListener("keydown", event => { if (event.key === "Escape") hide(); });
  document.addEventListener("scroll", hide, true);
  window.addEventListener("scroll", hide, true);
  window.addEventListener("blur", hide);
  document.addEventListener("visibilitychange", hide);
  document.addEventListener("htmx:beforeCleanupElement", beforeCleanup, true);
  document.addEventListener("htmx:afterSettle", resumeReplacement, true);
  window.addEventListener("resize", hide);
})();
