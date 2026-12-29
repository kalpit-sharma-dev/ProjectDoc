const form = document.getElementById("job-form");
const statusEl = document.getElementById("status");
const logEl = document.getElementById("log");
const listEl = document.getElementById("doc-list");
const bodyEl = document.getElementById("doc-body");
const titleEl = document.getElementById("doc-title");
const downloadEl = document.getElementById("download");
const modeEl = document.getElementById("mode");
const trustEl = document.getElementById("trust");
const trustDetails = document.getElementById("trust-details");
const trustApprove = document.getElementById("trust-approve");
let pendingCert = null;

function showTrust(cert) {
  pendingCert = cert;
  const rows = [
    ["Host", cert.host],
    ["Issued for", (cert.names || []).join(", ") || "Not listed"],
    ["Valid until", cert.notAfter],
    ["SHA-1", cert.sha1],
    ["SHA-256", cert.sha256],
  ];
  trustDetails.replaceChildren();
  for (const [label, value] of rows) {
    const dt = document.createElement("dt");
    const dd = document.createElement("dd");
    dt.textContent = label;
    dd.textContent = value;
    trustDetails.append(dt, dd);
  }
  trustApprove.disabled = false;
  trustEl.classList.remove("hidden");
}

trustApprove.addEventListener("click", async () => {
  if (!pendingCert) return;
  trustApprove.disabled = true;
  try {
    const res = await fetch("/api/trust-cert", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ host: pendingCert.host, sha256: pendingCert.sha256 }),
    });
    if (!res.ok) {
      statusEl.textContent = await res.text();
      trustApprove.disabled = false;
      return;
    }
  } catch {
    statusEl.textContent = "Could not reach ProjectDoc. Check that it is still running.";
    trustApprove.disabled = false;
    return;
  }
  trustEl.classList.add("hidden");
  form.requestSubmit();
});

async function loadMode() {
  try {
    const res = await fetch("/api/health");
    const data = await res.json();
    modeEl.textContent = data.mode === "mock"
      ? "Local Neev mock — set NEEV_CHAT_BASE_URL to use the bank APIs"
      : "Connected to configured Neev chat and embedding APIs";
  } catch {
    modeEl.textContent = "Model status unavailable";
  }
}

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  const source = new FormData(form).get("source");
  const payload = new FormData();
  payload.set("source", source);
  if (source === "upload") {
    const file = document.getElementById("archive").files[0];
    if (!file) {
      statusEl.textContent = "Choose a zip archive first.";
      return;
    }
    payload.set("archive", file);
  }
  if (source === "github") {
    const repo = document.getElementById("repo").value.trim();
    if (!repo) {
      statusEl.textContent = "Enter a GitHub repository URL first.";
      return;
    }
    payload.set("repo", repo);
  }
  statusEl.textContent = "Starting analysis…";
  trustEl.classList.add("hidden");
  listEl.innerHTML = "";
  const res = await fetch("/api/jobs", { method: "POST", body: payload });
  if (!res.ok) {
    statusEl.textContent = await res.text();
    return;
  }
  const job = await res.json();
  poll(job.id);
});

async function poll(id) {
  const res = await fetch("/api/jobs/" + id);
  const job = await res.json();
  statusEl.textContent = job.status + " — " + (job.phase || "");
  logEl.innerHTML = (job.logs || []).map((line) => "<li>" + escapeHtml(line) + "</li>").join("");
  if (job.status === "running") {
    setTimeout(() => poll(id), 800);
    return;
  }
  if (job.status === "failed") {
    if (job.untrustedCert) {
      statusEl.textContent = "Stopped: " + job.untrustedCert.reason;
      showTrust(job.untrustedCert);
      return;
    }
    statusEl.textContent = "Failed: " + job.error;
    return;
  }
  downloadEl.href = "/api/jobs/" + id + "/download";
  downloadEl.classList.remove("hidden");
  renderDocs(id, job.docs || []);
}

function renderDocs(id, docs) {
  listEl.innerHTML = "";
  docs.sort().forEach((name) => {
    const li = document.createElement("li");
    const btn = document.createElement("button");
    btn.type = "button";
    btn.textContent = name;
    btn.addEventListener("click", async () => {
      [...listEl.querySelectorAll("button")].forEach((b) => b.classList.remove("active"));
      btn.classList.add("active");
      titleEl.textContent = name;
      const res = await fetch("/api/jobs/" + id + "/docs/" + name);
      bodyEl.textContent = await res.text();
    });
    li.appendChild(btn);
    listEl.appendChild(li);
  });
  const first = listEl.querySelector("button");
  if (first) first.click();
}

function escapeHtml(s) {
  return s.replace(/[&<>"']/g, (ch) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[ch]));
}

loadMode();
