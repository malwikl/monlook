const nextRefresh = Date.now() + 60_000;

function refreshWhenIdle() {
  const readingOutput = document.querySelector(".check-output [aria-expanded='true']");
  const usingControl = document.activeElement?.matches("a, button, summary, input");
  if (Date.now() >= nextRefresh && !document.hidden && !readingOutput && !usingControl) {
    window.location.reload();
  }
}

setInterval(refreshWhenIdle, 5000);
document.addEventListener("visibilitychange", refreshWhenIdle);

for (const output of document.querySelectorAll("[data-preview]")) {
  const text = output.querySelector("pre");
  const button = output.querySelector("button");
  const syncButton = () => {
    button.hidden = output.classList.contains("clipped") && text.scrollHeight <= text.clientHeight;
  };
  output.classList.add("clipped");
  syncButton();
  new ResizeObserver(syncButton).observe(text);
  button.addEventListener("click", () => {
    const clipped = output.classList.toggle("clipped");
    button.setAttribute("aria-expanded", String(!clipped));
    button.textContent = clipped ? "Show full output" : "Show less";
    syncButton();
  });
}

for (const host of document.querySelectorAll("[data-host]")) {
  const group = host.querySelector("[data-ungrouped]");
  if (!group) continue;

  const checkbox = host.querySelector("[data-show-ungrouped]");
  const preference = `monlook-show-ungrouped-${host.dataset.host}`;
  let show = false;
  try {
    show = sessionStorage.getItem(preference) === "true";
  } catch {
    // The checkbox still works for the current page.
  }

  group.hidden = !show;
  if (checkbox) {
    checkbox.checked = show;
    checkbox.addEventListener("change", () => {
      group.hidden = !checkbox.checked;
      try {
        sessionStorage.setItem(preference, String(checkbox.checked));
      } catch {
        // The visibility change still applies to the current page.
      }
    });
  }
}
