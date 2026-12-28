const api = window.LEDGER_API || "http://127.0.0.1:43190";

async function refresh() {
  const res = await fetch(api + "/transfers");
  const rows = await res.json();
  const list = document.getElementById("rows");
  list.replaceChildren();
  for (const row of rows) {
    const item = document.createElement("li");
    item.textContent = `${row.from} → ${row.to}: ${row.amount}`;
    list.appendChild(item);
  }
}

document.getElementById("transfer-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const data = new FormData(event.target);
  await fetch(api + "/transfers", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      id: String(Date.now()),
      from: data.get("from"),
      to: data.get("to"),
      amount: Number(data.get("amount")),
    }),
  });
  await refresh();
});

refresh();
