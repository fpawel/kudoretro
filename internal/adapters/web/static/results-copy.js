(() => {
  let clearFeedbackTimer;

  document.addEventListener("click", async event => {
    const button = event.target.closest("[data-results-copy], [data-confluence-copy]");
    if (!button) return;

    const feedback = document.getElementById(button.dataset.feedbackId || "results-copy-feedback");
    const fallback = document.querySelector(button.dataset.fallbackSelector || "[data-results-copy-fallback]");
    if (!feedback || !fallback) return;

    button.disabled = true;
    feedback.hidden = true;
    feedback.textContent = "";
    fallback.hidden = true;

    try {
      const response = await fetch(button.dataset.exportUrl, { credentials: "same-origin" });
      if (!response.ok) throw new Error(`Results export returned ${response.status}`);
      await navigator.clipboard.writeText(await response.text());
      feedback.textContent = button.dataset.copiedText || "Copied";
      feedback.hidden = false;
      window.clearTimeout(clearFeedbackTimer);
      clearFeedbackTimer = window.setTimeout(() => {
        feedback.hidden = true;
      }, 2000);
    } catch (error) {
      feedback.textContent = button.dataset.copyFailedText || "Could not copy";
      feedback.hidden = false;
      fallback.hidden = false;
      console.error("Failed to copy retrospective results", error);
    } finally {
      button.disabled = false;
    }
  });
})();
