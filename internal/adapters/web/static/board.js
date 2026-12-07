document.body.addEventListener('htmx:afterSwap', function (event) {
  const target = event.detail?.target;
  if (!target?.classList?.contains('retro-phase-live')) {
    return;
  }

  if (target.dataset.phase !== 'collect') {
    document.querySelectorAll('.column-entry, .column-owned').forEach(function (item) {
      item.hidden = true;
    });
  }
});
