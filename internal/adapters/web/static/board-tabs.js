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
    if (focus) tab.focus({ preventScroll: true });
  };

  const syncFromHash = (focusKudos = false) => {
    const allTabs = tabs();
    const requested = window.location.hash.slice(1);
    const tab =
      allTabs.find((candidate) => candidate.dataset.tabHash === requested) ||
      allTabs.find((candidate) => candidate.getAttribute("aria-selected") === "true") ||
      allTabs[0];
    selectTab(tab);
    if (focusKudos && requested === "tab-kudos") {
      const recipient = document.querySelector("#kudos-entry [data-recipient-trigger]") ||
        document.querySelector("#kudos-entry select[name='recipient_member_id']");
      (recipient || document.getElementById("kudos-entry"))?.focus({ preventScroll: true });
    }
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
    const url = new URL(window.location.href);
    const focusKudos = url.hash === "#tab-kudos" && url.searchParams.get("focus") === "kudos";
    syncFromHash(focusKudos);
    if (focusKudos) {
      url.searchParams.delete("focus");
      window.history.replaceState(null, "", `${url.pathname}${url.search}${url.hash}`);
    }
  });
})();
