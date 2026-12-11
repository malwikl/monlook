const nextRefresh = Date.now() + 60_000;

function refreshWhenIdle() {
  const readingOutput = document.querySelector(".check-output [aria-expanded='true']");
  const usingControl = document.activeElement?.matches("a, button, summary");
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
