(() => {
  let clearFeedbackTimer;

  document.addEventListener("click", event => {
    const menu = document.querySelector(".results-export-menu[open]");
    if (menu && !menu.contains(event.target)) menu.removeAttribute("open");
  });

  document.addEventListener("keydown", event => {
    if (event.key !== "Escape") return;
    const menu = document.querySelector(".results-export-menu[open]");
    if (!menu) return;
    event.preventDefault();
    menu.removeAttribute("open");
    menu.querySelector(":scope > summary")?.focus();
  });

  document.addEventListener("click", async event => {
    const button = event.target.closest("[data-results-export]");
    if (!button) return;
    event.preventDefault();
    if (button.getAttribute("aria-disabled") === "true") return;

    const feedback = document.getElementById("results-copy-feedback");
    const fallbackWrap = document.querySelector("[data-results-copy-fallback-wrap]");
    const fallback = document.getElementById("results-copy-fallback");
    if (!feedback || !fallbackWrap || !fallback) return;

    button.setAttribute("aria-disabled", "true");
    feedback.hidden = true;
    feedback.textContent = "";
    fallbackWrap.hidden = true;
    fallback.value = "";
    button.closest("details")?.removeAttribute("open");

    let exportText;
    try {
      const response = await fetch(button.dataset.exportUrl, { credentials: "same-origin" });
      if (!response.ok) throw new Error(`Results export returned ${response.status}`);
      exportText = await response.text();
    } catch (error) {
      feedback.textContent = button.dataset.copyFailedText || "Could not get results";
      feedback.hidden = false;
      console.error("Failed to fetch retrospective results", error);
      button.removeAttribute("aria-disabled");
      return;
    }

    try {
      if (!navigator.clipboard?.writeText) throw new Error("Clipboard API is unavailable");
      await navigator.clipboard.writeText(exportText);
      feedback.textContent = button.dataset.copiedText || "Copied";
      feedback.hidden = false;
      window.clearTimeout(clearFeedbackTimer);
      clearFeedbackTimer = window.setTimeout(() => {
        feedback.hidden = true;
      }, 2000);
    } catch (error) {
      fallback.value = exportText;
      fallbackWrap.hidden = false;
      fallback.focus();
      fallback.select();
      fallback.setSelectionRange(0, fallback.value.length);
      console.error("Failed to copy retrospective results", error);
    } finally {
      button.removeAttribute("aria-disabled");
    }
  });
})();
