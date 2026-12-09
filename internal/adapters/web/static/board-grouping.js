document.addEventListener("DOMContentLoaded", () => {
  let dragged = null;
  let highlighted = null;
  let titleDrafts = new Map();

  const clearHighlight = () => {
    highlighted?.classList.remove("board-group-drop-target");
    highlighted = null;
  };
  const dropIsAllowed = target => {
    if (!dragged || !target || dragged.columnID !== target.dataset.columnId) return false;
    const targetKind = target.dataset.groupDrop;
    if (dragged.kind === "theme") return targetKind === "theme" && dragged.id !== target.dataset.groupId;
    if (targetKind === "card" && dragged.id === target.dataset.groupId) return false;
    if (targetKind === "theme" && dragged.themeID === target.dataset.groupId) return false;
    if (targetKind === "card" && dragged.themeID && dragged.themeID === target.dataset.themeId) return false;
    return targetKind === "card" || targetKind === "theme";
  };

  document.addEventListener("dragstart", event => {
    const source = event.target.closest("[data-group-drag]");
    if (!source || !event.dataTransfer) return;
    dragged = {
      kind: source.dataset.groupDrag,
      id: source.dataset.groupId,
      columnID: source.dataset.columnId,
      themeID: source.dataset.themeId || ""
    };
    event.dataTransfer.setData("text/plain", `${dragged.kind}:${dragged.id}`);
    event.dataTransfer.effectAllowed = "move";
    source.classList.add("board-group-dragging");
  });

  document.addEventListener("dragover", event => {
    const target = event.target.closest("[data-group-drop]");
    if (!dropIsAllowed(target)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    if (highlighted !== target) {
      clearHighlight();
      target.classList.add("board-group-drop-target");
      highlighted = target;
    }
  });

  document.addEventListener("dragleave", event => {
    if (highlighted && !highlighted.contains(event.relatedTarget)) clearHighlight();
  });

  document.addEventListener("drop", event => {
    const target = event.target.closest("[data-group-drop]");
    clearHighlight();
    if (!dropIsAllowed(target)) return;
    event.preventDefault();
    const form = document.getElementById("grouping-submit-form");
    if (!form) return;
    form.elements.namedItem("source_kind").value = dragged.kind;
    form.elements.namedItem("source_id").value = dragged.id;
    form.elements.namedItem("target_kind").value = target.dataset.groupDrop;
    form.elements.namedItem("target_id").value = target.dataset.groupId;
    form.requestSubmit();
  });

  document.addEventListener("dragend", event => {
    event.target.closest("[data-group-drag]")?.classList.remove("board-group-dragging");
    dragged = null;
    clearHighlight();
  });

  document.addEventListener("input", event => {
    const input = event.target;
    if (!input.matches("[data-group-title]")) return;
    if (input.value === input.dataset.savedTitle) {
      input.removeAttribute("data-dirty");
    } else {
      input.dataset.dirty = "true";
    }
  });

  const saveTitle = input => {
    const titleForm = input.form;
    if (!titleForm || input.dataset.dirty !== "true" || titleForm.dataset.saving === "true") return;
    titleForm.requestSubmit();
  };

  document.addEventListener("keydown", event => {
    if (event.key !== "Enter" || !event.target.matches("[data-group-title]")) return;
    event.preventDefault();
    saveTitle(event.target);
  });

  document.addEventListener("focusout", event => {
    if (event.target.matches("[data-group-title]")) saveTitle(event.target);
  });

  document.addEventListener("submit", event => {
    const titleForm = event.target.closest(".board-theme-title-form");
    if (!titleForm) return;
    const input = titleForm.querySelector("[data-group-title]");
    if (!input || input.dataset.dirty !== "true") {
      event.preventDefault();
      return;
    }
    if (titleForm.dataset.saving === "true") {
      event.preventDefault();
      return;
    }
    titleForm.dataset.saving = "true";
  });

  document.addEventListener("htmx:afterRequest", event => {
    const form = event.detail.elt;
    if (!form.matches?.(".board-theme-title-form")) return;
    delete form.dataset.saving;
    const input = form.querySelector("[data-group-title]");
    if (event.detail.xhr.status !== 204 || !input) return;
    input.dataset.savedTitle = input.value;
    input.removeAttribute("data-dirty");
  });

  document.addEventListener("htmx:beforeSwap", () => {
    titleDrafts = new Map();
    document.querySelectorAll("[data-group-title][data-dirty]").forEach(input => {
      titleDrafts.set(input.dataset.themeId, input.value);
    });
  });

  document.addEventListener("htmx:afterSettle", () => {
    titleDrafts.forEach((value, themeID) => {
      const input = document.querySelector(`[data-group-title][data-theme-id="${CSS.escape(themeID)}"]`);
      if (!input) return;
      input.value = value;
      input.dataset.dirty = "true";
    });
    titleDrafts.clear();
  });
});
