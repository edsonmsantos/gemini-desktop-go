const $ = (id) => document.getElementById(id);

function label(s) {
  if (s === "connected") return "🟢 conectado";
  if (s === "no-token") return "🟠 sem token — cole e salve";
  return "🔴 desconectado";
}

function render(s) {
  $("badge").textContent = label(s);
  if (s === "no-token") {
    $("token").focus();
  }
}

chrome.storage.local.get(["token", "port", "connStatus"], ({ token, port, connStatus }) => {
  $("token").value = token ?? "";
  $("port").value = port ?? 9223;
  render(connStatus);
});

chrome.storage.onChanged.addListener((changes, area) => {
  if (area === "local" && changes.connStatus) render(changes.connStatus.newValue);
});

$("save").addEventListener("click", () => {
  chrome.storage.local.set(
    { token: $("token").value.trim(), port: Number($("port").value) || 9223 },
    () => {
      $("badge").textContent = "reconectando…";
    },
  );
});

$("open-cache")?.addEventListener("click", () => {
  const port = Number($("port").value) || 9223;
  chrome.tabs.create({ url: `http://127.0.0.1:${port}/cache` });
});

