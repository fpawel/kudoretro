htmx.createEventSource = url => {
  const source = new EventSource(url, { withCredentials: true });
  window.addEventListener("pagehide", () => source.close(), { once: true });
  return source;
};

window.addEventListener("pageshow", event => {
  if (event.persisted) window.location.reload();
});
