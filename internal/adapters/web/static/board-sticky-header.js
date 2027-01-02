(() => {
  const header = document.querySelector("#board-sticky-header");
  if (!header) return;

  const updatePinnedState = () => {
    const pinned = window.scrollY > 0 && header.getBoundingClientRect().top <= 0;
    header.classList.toggle("is-stuck", pinned);
  };

  window.addEventListener("scroll", updatePinnedState, { passive: true });
  window.addEventListener("resize", updatePinnedState);
  updatePinnedState();
})();
