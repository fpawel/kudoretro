htmx.createEventSource = url => {
  const source = new EventSource(url, { withCredentials: true });
  window.addEventListener("pagehide", () => source.close(), { once: true });
  return source;
};
