const filters = document.querySelector(".filters");
const buttons = filters.querySelectorAll("button");
const packages = document.querySelectorAll(".package");

function showGroup(kind) {
  for (const button of buttons) {
    button.setAttribute("aria-pressed", String(button.dataset.kind === kind));
  }
  for (const item of packages) {
    item.hidden = kind !== "all" && item.dataset.kind !== kind;
  }
}

for (const button of buttons) {
  button.addEventListener("click", () => showGroup(button.dataset.kind));
}
showGroup("core");
filters.hidden = false;
