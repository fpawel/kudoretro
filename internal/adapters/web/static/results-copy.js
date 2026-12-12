(() => {
  let clearFeedbackTimer;

  document.addEventListener("click", async event => {
    const button = event.target.closest("[data-results-copy]");
    if (!button) return;

    const feedback = document.getElementById("results-copy-feedback");
    const fallback = document.querySelector("[data-results-copy-fallback]");
    if (!feedback || !fallback) return;

    button.disabled = true;
    feedback.hidden = true;
    feedback.textContent = "";
    fallback.hidden = true;

    try {
      const response = await fetch(button.dataset.exportUrl, { credentials: "same-origin" });
      if (!response.ok) throw new Error(`Results export returned ${response.status}`);
      await navigator.clipboard.writeText(await response.text());
      feedback.textContent = "Скопировано";
      feedback.hidden = false;
      window.clearTimeout(clearFeedbackTimer);
      clearFeedbackTimer = window.setTimeout(() => {
        feedback.hidden = true;
      }, 2000);
    } catch (error) {
      feedback.textContent = "Не удалось скопировать";
      feedback.hidden = false;
      fallback.hidden = false;
      console.error("Failed to copy retrospective results", error);
    } finally {
      button.disabled = false;
    }
  });
})();
