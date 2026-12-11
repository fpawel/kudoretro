const positionReactionPicker = picker => {
  if (!picker.open) {
    picker.classList.remove("kudos-reaction-picker--opens-down");
    return;
  }

  requestAnimationFrame(() => {
    if (!picker.open) return;
    const options = picker.querySelector(".kudos-reaction-picker-options");
    const recipient = picker.closest(".kudos-recipient");
    if (!options || !recipient) return;

    picker.classList.remove("kudos-reaction-picker--opens-down");
    const optionsRect = options.getBoundingClientRect();
    const recipientRect = recipient.getBoundingClientRect();
    let topBoundary = Math.max(0, recipientRect.top);

    for (let ancestor = recipient.parentElement; ancestor; ancestor = ancestor.parentElement) {
      const style = getComputedStyle(ancestor);
      if (["auto", "scroll"].includes(style.overflowY) && ancestor.scrollHeight > ancestor.clientHeight) {
        topBoundary = Math.max(topBoundary, ancestor.getBoundingClientRect().top);
        break;
      }
    }

    if (optionsRect.top < topBoundary) picker.classList.add("kudos-reaction-picker--opens-down");
  });
};

document.addEventListener("toggle", event => {
  if (event.target.matches?.(".kudos-reaction-picker")) positionReactionPicker(event.target);
}, true);

document.addEventListener("click", event => {
  const summary = event.target.closest?.(".kudos-reaction-picker > summary");
  if (summary) positionReactionPicker(summary.parentElement);
});

document.addEventListener("pointerdown", event => {
  document.querySelectorAll(".kudos-reaction-picker[open]").forEach(picker => {
    if (!picker.contains(event.target)) picker.open = false;
  });
});

document.addEventListener("keydown", event => {
  if (event.key !== "Escape") return;
  const picker = event.target.closest(".kudos-reaction-picker[open]");
  if (!picker) return;
  picker.open = false;
  picker.querySelector("summary")?.focus();
  event.preventDefault();
});
