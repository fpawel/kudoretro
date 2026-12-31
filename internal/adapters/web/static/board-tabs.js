(() => {
  let selectedVotingBudget = "";

  const tabs = () => [...document.querySelectorAll("#board-tab-list [role='tab']")].filter(tab => !tab.hidden);

  const selectTab = (tab, focus = false) => {
    if (!tab) return;
    const allTabs = tabs();
    for (const candidate of allTabs) {
      const selected = candidate === tab;
      candidate.setAttribute("aria-selected", String(selected));
      candidate.tabIndex = selected ? 0 : -1;
      const panel = document.getElementById(candidate.getAttribute("aria-controls"));
      if (panel) panel.hidden = !selected;
    }
    const remaining = document.querySelector("[data-vote-remaining-status]");
    if (remaining) {
      const personalRemaining = tab.dataset.personalVoteRemaining;
      remaining.hidden = !personalRemaining;
      if (personalRemaining) remaining.textContent = personalRemaining;
    }
    if (focus) tab.focus({ preventScroll: true });
  };

  const syncFromHash = () => {
    const allTabs = tabs();
    const requested = window.location.hash.slice(1);
    const tab =
      allTabs.find((candidate) => candidate.dataset.tabHash === requested) ||
      allTabs.find((candidate) => candidate.getAttribute("aria-selected") === "true") ||
      allTabs[0];
    selectTab(tab);
  };

  document.addEventListener("click", (event) => {
    const tab = event.target.closest("#board-tab-list [role='tab']");
    if (!tab) return;
    window.history.replaceState(null, "", `#${tab.dataset.tabHash}`);
    selectTab(tab);
    if (event.detail > 0) tab.blur();
  });

  document.addEventListener("change", (event) => {
    if (event.target.matches("#voting-budget")) {
      selectedVotingBudget = event.target.value;
    }
  });

  document.addEventListener("keydown", (event) => {
    const current = event.target.closest("#board-tab-list [role='tab']");
    if (!current) return;
    const allTabs = tabs();
    const index = allTabs.indexOf(current);
    let next = -1;
    if (event.key === "ArrowRight") next = (index + 1) % allTabs.length;
    if (event.key === "ArrowLeft") next = (index - 1 + allTabs.length) % allTabs.length;
    if (event.key === "Home") next = 0;
    if (event.key === "End") next = allTabs.length - 1;
    if (next < 0) return;
    event.preventDefault();
    const tab = allTabs[next];
    window.history.replaceState(null, "", `#${tab.dataset.tabHash}`);
    selectTab(tab, true);
  });

  window.addEventListener("hashchange", () => syncFromHash());
  document.addEventListener("htmx:oobAfterSwap", () => {
    syncFromHash();
    const budget = document.getElementById("voting-budget");
    if (budget) {
      if (selectedVotingBudget) budget.value = selectedVotingBudget;
    } else {
      selectedVotingBudget = "";
    }
  });
  document.addEventListener("DOMContentLoaded", () => {
    syncFromHash();
  });
})();
