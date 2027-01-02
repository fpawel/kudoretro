(() => {
  const clockCalibrations = new WeakMap();

  const formatRemaining = milliseconds => {
    const seconds = Math.ceil(Math.max(0, milliseconds) / 1000);
    return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
  };

  const updateTimer = timer => {
    const serverNow = Number(timer.dataset.serverNowMs);
    let calibration = clockCalibrations.get(timer);
    if (!calibration || calibration.serverNow !== serverNow) {
      calibration = { serverNow, clientSample: Date.now() };
      clockCalibrations.set(timer, calibration);
    }

    const running = timer.dataset.running === "true";
    const remaining = running
      ? Number(timer.dataset.endAtMs) - (calibration.serverNow + Date.now() - calibration.clientSample)
      : Number(timer.dataset.remainingMs);
    const expired = remaining <= 0;
    const countdown = timer.querySelector("[data-timer-countdown]");
    const expiredMessage = timer.querySelector("[data-timer-expired]");
    countdown.textContent = formatRemaining(remaining);
    countdown.hidden = expired;
    expiredMessage.hidden = !expired;
    timer.closest("[data-retro-timer-controls]")
      ?.querySelectorAll('[data-timer-action="pause"], [data-timer-action="resume"]')
      .forEach(action => { action.hidden = expired; });
  };

  const updateTimers = () => {
    document.querySelectorAll("[data-retro-timer]").forEach(updateTimer);
  };

  document.body.addEventListener("htmx:afterSettle", updateTimers);
  document.addEventListener("visibilitychange", updateTimers);
  window.setInterval(updateTimers, 250);
  updateTimers();
})();
