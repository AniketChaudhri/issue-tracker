// Minimal UI: plain JS, no build step. Every call goes through nginx to /api.
const $ = (sel) => document.querySelector(sel);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const state = { view: "list", offset: 0, limit: 25, session: null, total: 0 };

const userSelect = $("#user");
userSelect.value = localStorage.getItem("user") || "alice";
userSelect.onchange = () => { localStorage.setItem("user", userSelect.value); loadList(0); };

// api wraps fetch: adds the demo token, shows request ID + node in the footer.
async function api(method, path, body) {
  const started = performance.now();
  const res = await fetch(path, {
    method,
    headers: { "Authorization": "Bearer dev-" + userSelect.value, "Content-Type": "application/json" },
    body: body ? JSON.stringify(body) : undefined,
  });
  const ms = Math.round(performance.now() - started);
  $("#trace").textContent = `${method} ${path} → ${res.status} in ${ms} ms · served by ${res.headers.get("X-Served-By") || "?"} · request_id ${res.headers.get("X-Request-ID") || "?"}`;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

function renderIssues(issues) {
  $("#results").innerHTML = issues.map((i) => `
    <li data-id="${i.id}">
      <div><strong>#${i.id}</strong> ${esc(i.title)}</div>
      <div class="meta">
        <span class="badge ${esc(i.status)}">${esc(i.status)}</span>
        <span class="badge ${esc(i.priority)}">${esc(i.priority)}</span>
        ${esc(i.component)} · ${esc(i.assignee || "unassigned")} · updated ${new Date(i.updated_at).toLocaleDateString()}
      </div>
    </li>`).join("") || `<li class="muted">No issues.</li>`;
  document.querySelectorAll("#results li[data-id]").forEach((li) => (li.onclick = () => showIssue(li.dataset.id)));
}

function renderPager(fetchPage) {
  const { offset, limit, total } = state;
  $("#pager").innerHTML = `
    <button id="prev" ${offset === 0 ? "disabled" : ""}>← Prev</button>
    <span class="muted">${total ? offset + 1 : 0}–${Math.min(offset + limit, total)} of ${total}</span>
    <button id="next" ${offset + limit >= total ? "disabled" : ""}>Next →</button>`;
  $("#prev").onclick = () => fetchPage(Math.max(0, offset - limit));
  $("#next").onclick = () => fetchPage(offset + limit);
}

async function loadList(offset) {
  state.view = "list";
  $("#facets").innerHTML = "";
  try {
    const d = await api("GET", `/api/v1/issues?offset=${offset}&limit=${state.limit}`);
    Object.assign(state, { offset, total: d.total });
    renderIssues(d.issues);
    renderPager(loadList);
  } catch (e) { $("#results").innerHTML = `<li class="error">${esc(e.message)}</li>`; }
}

async function runSearch(query) {
  try {
    const d = await api("POST", "/api/v1/search", { query, limit: state.limit });
    Object.assign(state, { view: "search", session: d.session_id, offset: 0, total: d.total });
    $("#facets").innerHTML = Object.entries(d.facets || {}).map(([name, buckets]) =>
      Object.entries(buckets).map(([k, n]) => `<span>${esc(name)}:${esc(k)} (${n})</span>`).join("")).join("");
    renderIssues(d.hits);
    renderPager(searchPage);
  } catch (e) { $("#results").innerHTML = `<li class="error">${esc(e.message)}</li>`; }
}

async function searchPage(offset) {
  try {
    const d = await api("GET", `/api/v1/search/${state.session}?offset=${offset}&limit=${state.limit}`);
    Object.assign(state, { offset, total: d.total });
    renderIssues(d.hits);
    renderPager(searchPage);
  } catch (e) { $("#results").innerHTML = `<li class="error">${esc(e.message)}</li>`; }
}

async function showIssue(id) {
  try {
    const [i, c] = await Promise.all([api("GET", `/api/v1/issues/${id}`), api("GET", `/api/v1/issues/${id}/comments`)]);
    const opt = (vals, cur) => vals.map((v) => `<option ${v === cur ? "selected" : ""}>${v}</option>`).join("");
    $("#detail").innerHTML = `
      <h2>#${i.id} ${esc(i.title)}</h2>
      <p class="muted">Reported by ${esc(i.reporter)} · created ${new Date(i.created_at).toLocaleString()} · version ${i.version}</p>
      <p>${esc(i.description) || '<span class="muted">No description.</span>'}</p>
      <div class="field"><label>Status</label><select id="f-status">${opt(["open", "in_progress", "resolved", "closed"], i.status)}</select></div>
      <div class="field"><label>Priority</label><select id="f-priority">${opt(["p0", "p1", "p2", "p3"], i.priority)}</select></div>
      <div class="field"><label>Component</label><input id="f-component" value="${esc(i.component)}"></div>
      <div class="field"><label>Assignee</label><input id="f-assignee" value="${esc(i.assignee)}"></div>
      <button class="primary" id="save">Save</button> <span id="save-msg"></span>
      <h3>Comments (${c.comments.length})</h3>
      ${c.comments.map((x) => `<div class="comment"><strong>${esc(x.author)}</strong> <span class="muted">${new Date(x.created_at).toLocaleString()}</span><div>${esc(x.body)}</div></div>`).join("")}
      <textarea id="new-comment" rows="3" style="width:100%" placeholder="Add a comment"></textarea>
      <button id="add-comment">Comment</button>`;
    $("#save").onclick = async () => {
      try {
        await api("PATCH", `/api/v1/issues/${i.id}`, {
          version: i.version, status: $("#f-status").value, priority: $("#f-priority").value,
          component: $("#f-component").value, assignee: $("#f-assignee").value,
        });
        showIssue(i.id);
      } catch (e) { $("#save-msg").innerHTML = `<span class="error">${esc(e.message)}</span>`; }
    };
    $("#add-comment").onclick = async () => {
      try { await api("POST", `/api/v1/issues/${i.id}/comments`, { body: $("#new-comment").value }); showIssue(i.id); }
      catch (e) { $("#save-msg").innerHTML = `<span class="error">${esc(e.message)}</span>`; }
    };
  } catch (e) { $("#detail").innerHTML = `<p class="error">${esc(e.message)}</p>`; }
}

function showNewForm() {
  $("#detail").innerHTML = `
    <h2>New issue</h2>
    <div class="field"><label>Title</label><input id="n-title"></div>
    <div class="field"><label>Description</label><textarea id="n-desc" rows="5"></textarea></div>
    <div class="field"><label>Priority</label><select id="n-priority"><option>p0</option><option>p1</option><option selected>p2</option><option>p3</option></select></div>
    <div class="field"><label>Component</label><input id="n-component" value="general"></div>
    <div class="field"><label>Assignee</label><input id="n-assignee" placeholder="login, optional"></div>
    <button class="primary" id="create">Create</button> <span id="create-msg"></span>`;
  $("#create").onclick = async () => {
    try {
      const i = await api("POST", "/api/v1/issues", {
        title: $("#n-title").value, description: $("#n-desc").value, priority: $("#n-priority").value,
        component: $("#n-component").value, assignee: $("#n-assignee").value,
      });
      loadList(0);
      showIssue(i.id);
    } catch (e) { $("#create-msg").innerHTML = `<span class="error">${esc(e.message)}</span>`; }
  };
}

$("#search-form").onsubmit = (e) => { e.preventDefault(); runSearch($("#q").value); };
document.querySelectorAll("#filters button").forEach((b) => (b.onclick = () => {
  document.querySelectorAll("#filters button").forEach((x) => x.classList.remove("active"));
  b.classList.add("active");
  if (b.dataset.view === "new") showNewForm(); else loadList(0);
}));

loadList(0);
