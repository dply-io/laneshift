"use strict";
// the lane list is the server's route map, not this file's
const LANES = [...document.querySelectorAll(".switch [data-lane]")].map((a) => a.dataset.lane);
const ORIGIN = document.querySelector(".switch").dataset.origin;
const HOW = {
  rails: "Rails 8 authentication",
  rust: "verified the signed cookie with the exported key, then found the sessions row",
  go: "verified the signed cookie with the exported key, then found the sessions row",
  laravel: "verified the signed cookie with the exported key, then found the sessions row",
  adonis: "verified the signed cookie with the exported key, then found the sessions row",
};
const NAMES = { rails: "Rails", rust: "Rust", go: "Go", laravel: "Laravel", adonis: "AdonisJS" };
const $ = (id) => document.getElementById(id);
const text = (id, value) => { $(id).textContent = value; };
const query = new URLSearchParams(location.search);
let selected = ORIGIN;
const wroteWith = query.get("wrote") && query.get("lane");

async function ask(lane) {
  const started = performance.now();
  try {
    // redirect: "manual" so a signed-out Rails (302) is not mistaken for an answer
    const res = await fetch(`/${lane}/whoami`, { headers: { accept: "application/json" }, redirect: "manual" });
    const body = res.ok ? await res.json() : null;
    return { lane, status: res.status, body, by: res.headers.get("x-laneshift-lane"), ms: Math.round(performance.now() - started) };
  } catch (error) {
    return { lane, status: 0, body: null, by: null, ms: Math.round(performance.now() - started) };
  }
}

function row(a) {
  const cells = document.querySelector(`[data-row="${a.lane}"]`).children;
  cells[1].textContent = a.body ? a.body.user.email : "nobody (signed out)";
  cells[2].textContent = a.status || "no answer";
  cells[3].textContent = `${a.ms} ms`;
}

function show(a) {
  const by = a.by || "nobody";
  for (const id of ["a-lane", "sb-lane"]) { $(id).className = `badge ${by}`; text(id, by); }
  text("a-runtime", a.body ? a.body.runtime : "");
  text("a-user", a.body ? a.body.user.email : "not signed in: reload to sign in");
  text("a-id", a.body ? a.body.user.id : "-");
  text("a-how", a.body ? HOW[a.lane] || "read the Rails session" : `answered ${a.status || "nothing"}`);
  text("a-header", a.by ? `X-Laneshift-Lane: ${a.by}` : "-");
  text("a-ms", `${a.ms} ms`);
  // who answered first, whatever order the runtime serialised in
  const { lane, runtime, user, ...rest } = a.body || {};
  text("a-json", a.body ? JSON.stringify({ lane, runtime, user, ...rest }, null, 2) : "");
  if (!a.body) return;
  text("c-visits", a.body.visits);
  const last = a.body.last_write;
  text("c-last", last ? `by ${last.lane}, for ${last.by}` : "nothing yet: post a form");
  text("c-greeting", JSON.stringify(a.body.greeting));
}

async function select(lane) {
  selected = LANES.includes(lane) ? lane : ORIGIN;
  for (const link of document.querySelectorAll("[data-lane]")) {
    if (link.dataset.lane === selected) link.setAttribute("aria-current", "true");
    else link.removeAttribute("aria-current");
  }
  for (const form of document.querySelectorAll("form[data-for]")) form.hidden = form.dataset.for !== selected;
  text("forge-out", "");
  if (selected !== wroteWith) $("wrote").hidden = true;
  history.replaceState(null, "", `/?lane=${selected}`);
  const answer = await ask(selected);
  if (answer.lane !== selected) return; // a later click won
  show(answer);
  row(answer);
}

for (const link of document.querySelectorAll("[data-lane]")) {
  link.addEventListener("click", (event) => { event.preventDefault(); select(link.dataset.lane); });
}
addEventListener("keydown", (event) => {
  if (!event.metaKey && !event.ctrlKey && !event.altKey && LANES[event.key - 1]) select(LANES[event.key - 1]);
});
$("forge").addEventListener("click", async () => {
  const lane = selected;
  const res = await fetch(`/${lane}/visit`, { method: "POST", redirect: "manual" });
  $("forge-out").className = res.status === 422 ? "ok" : "bad";
  text("forge-out", res.status === 422 ? `${NAMES[lane] || lane} refused it (422). Nothing was written.` : `unexpected status ${res.status}`);
});

if (LANES.includes(wroteWith)) {
  $("wrote").hidden = false;
  text("wrote", `${NAMES[wroteWith] || wroteWith} accepted ${wroteWith === ORIGIN ? "its own" : "Rails'"} token and wrote to Rails.cache`);
}
select(query.get("lane"));
Promise.all(LANES.map(ask)).then((answers) => answers.forEach(row));
fetch("/api/whoami", { redirect: "manual" }).then((res) => {
  const lane = res.headers.get("x-laneshift-lane") || "nobody";
  $("api-lane").className = `badge ${lane}`;
  text("api-lane", lane);
});
