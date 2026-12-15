/* NASBox web UI — self-contained, no dependencies, DOM built with textContent. */
(() => {
  "use strict";

  // ---------- DOM helpers ----------
  const $ = (sel, root) => (root || document).querySelector(sel);
  const $all = (sel, root) => Array.from((root || document).querySelectorAll(sel));
  const BOOL_ATTRS = new Set(["checked", "disabled", "selected", "hidden", "required", "multiple", "open", "novalidate", "controls", "playsinline", "readonly"]);

  function appendChildren(node, children) {
    for (const child of children) {
      if (child === null || child === undefined || child === false) continue;
      if (Array.isArray(child)) appendChildren(node, child);
      else if (child instanceof Node) node.appendChild(child);
      else node.appendChild(document.createTextNode(String(child)));
    }
  }

  function h(tag, attrs, ...children) {
    const node = document.createElement(tag);
    if (attrs) {
      for (const [key, value] of Object.entries(attrs)) {
        if (value === null || value === undefined || value === false) continue;
        if (key === "class") node.className = value;
        else if (key === "text") node.textContent = value;
        else if (key === "value") node.value = value;
        else if (key === "dataset") Object.assign(node.dataset, value);
        else if (key.startsWith("on") && typeof value === "function") node.addEventListener(key.slice(2), value);
        else if (BOOL_ATTRS.has(key)) node[key] = Boolean(value);
        else if (value === true) node.setAttribute(key, "");
        else node.setAttribute(key, String(value));
      }
    }
    appendChildren(node, children);
    return node;
  }

  const SVG_NS = "http://www.w3.org/2000/svg";
  const ICONS = {
    folder: "M3 6a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6z",
    file: "M6 2h8l4 4v14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2zm7 1.5V7h3.5L13 3.5z",
    image: "M4 5a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V5zm3 3a1.6 1.6 0 1 0 0 3.2 1.6 1.6 0 0 0 0-3.2zm-1 10 4-5.2 3 3.4 2-2.2 3 4H6z",
    video: "M4 5h12a2 2 0 0 1 2 2v2.5l4-2.5v10l-4-2.5V17a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2z",
    audio: "M9 3h9v4h-5v9.5a3.5 3.5 0 1 1-2-3.2V7H9V3z",
    pdf: "M6 2h8l4 4v14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2zm0 10v2h2v-2H6zm4 0v2h2v-2h-2zm4 0v2h2v-2h-2zm-8 4v2h10v-2H6z",
    text: "M6 2h8l4 4v14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2zm1 7v2h10V9H7zm0 4v2h10v-2H7zm0 4v2h7v-2H7z",
    trash: "M9 3h6l1 2h4v2H4V5h4l1-2zM6 9h12l-1 12H7L6 9zm4 2v8h2v-8h-2zm4 0v8h2v-8h-2z",
    more: "M12 5a2 2 0 1 0 0 4 2 2 0 0 0 0-4zm0 5a2 2 0 1 0 0 4 2 2 0 0 0 0-4zm0 5a2 2 0 1 0 0 4 2 2 0 0 0 0-4z",
    download: "M11 4h2v8.2l2.6-2.6 1.4 1.4-5 5-5-5 1.4-1.4L11 12.2V4zM5 18h14v2H5v-2z",
    open: "M14 4h6v6h-2V7.4l-7.3 7.3-1.4-1.4L16.6 6H14V4zM5 5h6v2H7v10h10v-4h2v6H5V5z",
    share: "M10.6 13.4a1 1 0 0 1 0-1.4l2.4-2.4a3 3 0 1 1 4.2 4.2l-1.8 1.8-1.4-1.4 1.8-1.8a1 1 0 0 0-1.4-1.4l-2.4 2.4a1 1 0 0 1-1.4 0zm2.8-2.8a1 1 0 0 1 0 1.4l-2.4 2.4a3 3 0 1 1-4.2-4.2l1.8-1.8 1.4 1.4-1.8 1.8a1 1 0 0 0 1.4 1.4l2.4-2.4a1 1 0 0 1 1.4 0z",
    history: "M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm0 2a8 8 0 1 1 0 16 8 8 0 0 1 0-16zm-1 3v6l5 2.6 1-1.7-4-2.1V7h-2z",
    edit: "M4 17.3V20h2.7L17.8 8.9l-2.7-2.7L4 17.3zM20.7 7.1a1 1 0 0 0 0-1.4l-1.4-1.4a1 1 0 0 0-1.4 0l-1.3 1.3 2.7 2.7 1.4-1.2z",
    restore: "M12 5V2L7 6l5 4V7a5 5 0 1 1-5 5H5a7 7 0 1 0 7-7z",
    copy: "M8 3h11v14h-2V5H8V3zM5 7h10v14H5V7zm2 2v10h6V9H7z",
    close: "M6.4 5 5 6.4 10.6 12 5 17.6 6.4 19 12 13.4 17.6 19 19 17.6 13.4 12 19 6.4 17.6 5 12 10.6 6.4 5z",
    refresh: "M12 5a7 7 0 0 1 6.3 4H16v2h5V6h-2v1.3A9 9 0 1 0 21 12h-2a7 7 0 1 1-7-7z",
    lock: "M12 2a5 5 0 0 0-5 5v3H5v12h14V10h-2V7a5 5 0 0 0-5-5zm-3 5a3 3 0 0 1 6 0v3H9V7zm0 8h6v4H9v-4z",
    search: "M10 4a6 6 0 1 0 3.5 10.9l4.3 4.3 1.4-1.4-4.3-4.3A6 6 0 0 0 10 4zm0 2a4 4 0 1 1 0 8 4 4 0 0 1 0-8z",
    warning: "M12 2 1 21h22L12 2zm-1 7h2v6h-2V9zm0 8h2v2h-2v-2z",
    upload: "M11 16V7.8L8.4 10.4 7 9l5-5 5 5-1.4 1.4L13 7.8V16h-2zM5 18h14v2H5z",
  };

  function svgIcon(name, cls) {
    const svg = document.createElementNS(SVG_NS, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("width", "18");
    svg.setAttribute("height", "18");
    svg.setAttribute("aria-hidden", "true");
    if (cls) svg.setAttribute("class", cls);
    const pathEl = document.createElementNS(SVG_NS, "path");
    pathEl.setAttribute("fill", "currentColor");
    pathEl.setAttribute("fill-rule", "evenodd");
    pathEl.setAttribute("d", ICONS[name] || ICONS.file);
    svg.appendChild(pathEl);
    return svg;
  }

  const EXT = {
    image: new Set(["jpg", "jpeg", "png", "gif", "webp"]),
    video: new Set(["mp4", "webm", "mov", "mkv", "avi"]),
    audio: new Set(["mp3", "ogg", "m4a", "flac", "wav"]),
    text: new Set(["txt", "md", "log", "csv", "json", "xml", "yml", "yaml", "ini", "conf"]),
    pdf: new Set(["pdf"]),
  };

  function extOf(name) {
    const i = name.lastIndexOf(".");
    return i > 0 ? name.slice(i + 1).toLowerCase() : "";
  }
  function iconFor(entry) {
    if (entry.kind === "DIR") return "folder";
    const ext = extOf(entry.name);
    for (const kind of ["image", "video", "audio", "pdf", "text"]) {
      if (EXT[kind].has(ext)) return kind === "pdf" ? "pdf" : kind;
    }
    return "file";
  }
  function dirname(path) {
    const i = path.lastIndexOf("/");
    return i < 0 ? "" : path.slice(0, i);
  }
  function basename(path) {
    const i = path.lastIndexOf("/");
    return i < 0 ? path : path.slice(i + 1);
  }
  function joinPath(dir, name) {
    return dir ? dir + "/" + name : name;
  }
  function formatBytes(n) {
    n = Number(n) || 0;
    if (n < 1024) return n + " B";
    const units = ["KB", "MB", "GB", "TB"];
    let v = n, i = -1;
    do { v /= 1024; i++; } while (v >= 1024 && i < units.length - 1);
    return v.toLocaleString("it-IT", { maximumFractionDigits: v >= 10 ? 0 : 1 }) + " " + units[i];
  }
  function formatDate(unix) {
    if (!unix) return "—";
    const d = new Date(unix * 1000);
    if (Number.isNaN(d.getTime())) return "—";
    return new Intl.DateTimeFormat("it-IT", { day: "2-digit", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" }).format(d);
  }
  function formatSuffix(suffix) {
    const m = /^(\d{4})-(\d{2})-(\d{2})--(\d{2})-(\d{2})-(\d{2})-(\d{6})Z$/.exec(suffix || "");
    if (!m) return suffix || "";
    const d = new Date(Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6]));
    return new Intl.DateTimeFormat("it-IT", { day: "2-digit", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit" }).format(d);
  }
  function formatDuration(totalSeconds) {
    let s = Math.max(0, Math.floor(Number(totalSeconds) || 0));
    const d = Math.floor(s / 86400); s -= d * 86400;
    const hrs = Math.floor(s / 3600); s -= hrs * 3600;
    const min = Math.floor(s / 60);
    if (d > 0) return d + "g " + hrs + "h";
    if (hrs > 0) return hrs + "h " + min + "m";
    return min + "m";
  }
  function downloadURL(path, inline) {
    return "/api/download?" + (inline ? "inline=1&" : "") + "path=" + encodeURIComponent(path);
  }

  // ---------- State ----------
  const state = {
    session: null,
    page: "files",
    path: "",
    entries: [],
    truncated: false,
    sort: "name",
    order: "asc",
    selected: new Set(),
    filter: "",
    browseSeq: 0,
    trashMode: false,
    history: [],
    historyOffset: 0,
    historyHasMore: true,
    historySeq: 0,
    recent: [],
    recentSeq: 0,
    shares: [],
    search: { q: "", hits: [], truncated: false, loading: false, error: "", lastQuery: "", controller: null, timer: null },
    uploads: [],
    uploadSeq: 0,
    uploadActive: 0,
    reloadTimer: null,
    metricsTimer: null,
  };

  const loginScreen = $("#loginScreen"), shell = $("#shell"), view = $("#view"), statusPage = $("#statusPage");
  const globalSearch = $("#globalSearch"), fileInput = $("#fileInput"), uploadTray = $("#uploadTray"), dropOverlay = $("#dropOverlay");
  const btnUpload = $("#btnUpload"), btnNewFolder = $("#btnNewFolder"), btnLogout = $("#btnLogout");

  // ---------- API ----------
  async function api(path, opts) {
    opts = opts || {};
    const method = opts.method || "GET";
    const mutating = method !== "GET" && method !== "HEAD";
    const send = () => {
      const headers = new Headers(opts.headers || {});
      if (mutating) {
        headers.set("X-NASBox-Web", "1");
        if (state.session && state.session.csrf) headers.set("X-CSRF-Token", state.session.csrf);
      }
      let body = opts.body;
      if (body && typeof body === "object" && !(body instanceof FormData) && !(body instanceof Blob) && !(body instanceof URLSearchParams)) {
        headers.set("Content-Type", "application/json");
        body = JSON.stringify(body);
      }
      return fetch(path, { method, headers, body, credentials: "same-origin", signal: opts.signal });
    };
    let res = await send();
    if (res.status === 403 && opts.auth !== false && mutating && !opts._csrfRetried && state.session && state.session.auth_required) {
      opts._csrfRetried = true;
      if (res.body && typeof res.body.cancel === "function") {
        try { await res.body.cancel(); } catch (_) { /* ignore */ }
      }
      let refreshed = null;
      try {
        const sessionRes = await fetch("/api/session", { credentials: "same-origin" });
        if (sessionRes.ok) refreshed = await sessionRes.json();
      } catch (_) { /* ignore */ }
      if (refreshed && refreshed.authenticated && refreshed.csrf) {
        state.session = refreshed;
        res = await send();
        if (res.status === 403) handleSignedOut();
      } else if (refreshed && refreshed.auth_required) {
        handleSignedOut();
      }
    }
    if (!res.ok) {
      let message = "Errore " + res.status;
      try {
        const text = await res.text();
        if (text) {
          try {
            const parsed = JSON.parse(text);
            message = (parsed && parsed.error) ? parsed.error : text.trim();
          } catch (_) { message = text.trim(); }
        }
      } catch (_) { /* ignore */ }
      const err = new Error(message);
      err.status = res.status;
      err.retryAfter = res.headers.get("Retry-After");
      if (res.status === 401 && opts.auth !== false && state.session && state.session.auth_required) {
        handleSignedOut();
      }
      throw err;
    }
    if (opts.raw) return res;
    const type = res.headers.get("Content-Type") || "";
    if (type.includes("application/json")) return res.json();
    return res.text();
  }

  // ---------- Toasts ----------
  function toast(message, kind, timeout) {
    const box = $("#toasts");
    if (!box) return;
    while (box.children.length >= 4) box.firstElementChild.remove();
    const closeBtn = h("button", { type: "button", "aria-label": "Chiudi notifica", onclick: () => el.remove(), text: "×" });
    const el = h("div", { class: "toast " + (kind || ""), role: "status" }, h("span", { text: message }), closeBtn);
    box.append(el);
    setTimeout(() => { if (el.isConnected) el.remove(); }, timeout || 4500);
  }

  // ---------- Modals ----------
  const modalStack = [];
  let modalSeq = 0;

  function onModalKey(e) {
    const top = modalStack[modalStack.length - 1];
    if (!top) return;
    if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); top.close(); return; }
    if (e.key === "Tab") {
      const items = $all('button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), iframe, audio[controls], video[controls], summary', top.el).filter((el) => !el.hidden && el.getClientRects().length > 0);
      if (!items.length) return;
      const first = items[0], last = items[items.length - 1];
      if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
    }
  }

  function openModal(opts) {
    const id = "modalTitle" + (++modalSeq);
    const prevFocus = document.activeElement;
    const backdrop = h("div", { class: "modal-backdrop" });
    const modal = h("div", { class: "modal" + (opts.size ? " " + opts.size : ""), role: "dialog", "aria-modal": "true", "aria-labelledby": id, tabindex: "-1" });
    const titleEl = h("h2", { id, text: opts.title || "" });
    const closeBtn = h("button", { type: "button", class: "icon-btn", "aria-label": "Chiudi", onclick: () => ctrl.close() }, svgIcon("close"));
    const head = h("div", { class: "modal-head" }, titleEl, closeBtn);
    const body = h("div", { class: "modal-body" });
    if (opts.content) body.append(opts.content);
    modal.append(head, body);
    if (opts.footer) modal.append(h("div", { class: "modal-foot" }, opts.footer));
    backdrop.append(modal);
    backdrop.addEventListener("mousedown", (e) => { if (e.target === backdrop) ctrl.close(); });
    const ctrl = {
      closed: false,
      el: modal,
      body,
      titleEl,
      close() {
        if (ctrl.closed) return;
        ctrl.closed = true;
        const idx = modalStack.indexOf(ctrl);
        if (idx >= 0) modalStack.splice(idx, 1);
        if (!modalStack.length) {
          document.removeEventListener("keydown", onModalKey, true);
          document.body.classList.remove("modal-open");
        }
        backdrop.remove();
        if (opts.onClose) { try { opts.onClose(); } catch (_) { /* ignore */ } }
        if (prevFocus && prevFocus.isConnected && prevFocus.focus) { try { prevFocus.focus(); } catch (_) { /* ignore */ } }
      },
    };
    document.body.append(backdrop);
    // Remove any older modal stack listener duplication is fine: one global listener.
    if (modalStack.length === 0) document.addEventListener("keydown", onModalKey, true);
    modalStack.push(ctrl);
    document.body.classList.add("modal-open");
    if (opts.onOpen) opts.onOpen(ctrl);
    else modal.focus();
    return ctrl;
  }

  function openConfirm(opts) {
    const errorEl = h("p", { class: "form-error", role: "alert", hidden: true });
    const cancel = h("button", { type: "button", class: "btn", text: "Annulla" });
    const confirm = h("button", { type: "button", class: "btn " + (opts.danger ? "danger" : "primary"), text: opts.confirmLabel || "Conferma" });
    const body = h("div", {}, opts.content, errorEl);
    let ctrl;
    cancel.addEventListener("click", () => ctrl.close());
    confirm.addEventListener("click", async () => {
      errorEl.hidden = true;
      confirm.disabled = true;
      try { await opts.onConfirm(); }
      catch (e) { if (e && e.status === 401) return; errorEl.textContent = (e && e.message) || "Operazione non riuscita"; errorEl.hidden = false; }
      finally { confirm.disabled = false; }
    });
    ctrl = openModal({ title: opts.title, content: body, footer: [cancel, confirm], onOpen: () => cancel.focus(), onClose: opts.onClose });
    return ctrl;
  }

  function openFormModal(opts) {
    const errorEl = h("p", { class: "form-error", role: "alert", hidden: true });
    const submitBtn = h("button", { type: "submit", class: "btn " + (opts.danger ? "danger" : "primary"), form: "modalForm", text: opts.submitLabel || "Salva" });
    const cancelBtn = h("button", { type: "button", class: "btn", text: "Annulla" });
    let ctrl;
    let busy = false;
    const run = async (ev) => {
      if (ev) ev.preventDefault();
      if (busy) return;
      errorEl.hidden = true;
      busy = true;
      submitBtn.disabled = true;
      try {
        await opts.submit({ ctrl, errorEl });
      } catch (e) {
        if (!e || e.status !== 401) {
          errorEl.textContent = (e && e.message) || "Operazione non riuscita";
          errorEl.hidden = false;
        }
      } finally {
        busy = false;
        submitBtn.disabled = false;
      }
    };
    const formEl = h("form", { id: "modalForm", class: "modal-form", novalidate: true, onsubmit: run }, errorEl, opts.body);
    cancelBtn.addEventListener("click", () => { if (ctrl) ctrl.close(); });
    ctrl = openModal({
      title: opts.title, size: opts.size, content: formEl, footer: [cancelBtn, submitBtn],
      onOpen: () => {
        const target = opts.focus || formEl.querySelector("input:not([type=checkbox]), select, textarea");
        if (target) { target.focus(); if (target.select) target.select(); }
      },
    });
    return ctrl;
  }

  // ---------- Auth ----------
  function showLoginError(message) {
    const el = $("#loginError");
    el.textContent = message;
    el.hidden = !message;
  }

  function showLogin() {
    stopMetrics();
    closeAllModals();
    loginScreen.hidden = false;
    shell.hidden = true;
    uploadTray.hidden = true;
    dropOverlay.hidden = true;
    updateSessionChrome();
    showLoginError("");
    setTimeout(() => { const target = $("#loginUser").value ? $("#loginPass") : $("#loginUser"); if (target) target.focus(); }, 0);
  }

  function handleSignedOut() {
    state.session = { auth_required: true, authenticated: false, writable: false, can_share: false, csrf: "" };
    const pending = state.uploads;
    state.uploads = [];
    state.uploadActive = 0;
    pending.forEach((u) => { if (u.xhr) { try { u.xhr.abort(); } catch (_) { /* ignore */ } } });
    renderUploadTray();
    showLogin();
  }

  function closeAllModals() {
    while (modalStack.length) modalStack[modalStack.length - 1].close();
  }

  function updateSessionChrome() {
    const s = state.session || {};
    const versionEl = $("#versionBadge");
    if (versionEl) versionEl.textContent = s.version ? "v" + s.version : "";
    const modeEl = $("#modeBadge");
    if (modeEl) modeEl.hidden = Boolean(s.writable) || !shell || shell.hidden;
    if (btnUpload) btnUpload.hidden = !s.writable;
    if (btnNewFolder) btnNewFolder.hidden = !(s.writable && state.page === "files");
    if (btnLogout) btnLogout.hidden = !s.auth_required;
  }

  async function onLoginSubmit(ev) {
    ev.preventDefault();
    const user = $("#loginUser").value;
    const password = $("#loginPass").value;
    const submitBtn = $("#loginSubmit");
    showLoginError("");
    if (!password) { showLoginError("Inserisci la password."); $("#loginPass").focus(); return; }
    submitBtn.disabled = true;
    submitBtn.textContent = "Accesso…";
    try {
      const session = await api("/api/login", { method: "POST", body: { user, password }, auth: false });
      state.session = session;
      $("#loginPass").value = "";
      enterApp();
    } catch (e) {
      let message = (e && e.message) || "Credenziali non valide.";
      if (e && e.status === 429) message = "Troppi tentativi falliti. Riprova tra qualche minuto.";
      showLoginError(message);
      $("#loginPass").select();
    } finally {
      submitBtn.disabled = false;
      submitBtn.textContent = "Accedi";
    }
  }

  async function onLogout() {
    try { await api("/api/logout", { method: "POST" }); } catch (_) { /* ignore */ }
    handleSignedOut();
  }

  async function refreshSession() {
    state.session = await api("/api/session", { auth: false });
    return state.session;
  }

  function enterApp() {
    loginScreen.hidden = true;
    shell.hidden = false;
    updateSessionChrome();
    state.path = "";
    state.trashMode = false;
    state.sort = "name";
    state.order = "asc";
    go("files");
  }

  async function boot() {
    bindEvents();
    try {
      await refreshSession();
    } catch (_) {
      loginScreen.hidden = false;
      shell.hidden = true;
      showLoginError("Impossibile contattare il server. Ricarica la pagina.");
      return;
    }
    if (state.session.authenticated) enterApp();
    else showLogin();
  }

  // ---------- Navigation ----------
  const PAGE_TITLES = { files: "File", recent: "Recenti", shared: "Condivisi", search: "Cerca", stato: "Stato" };

  function updateNav() {
    $all("[data-page]").forEach((btn) => {
      if (btn.dataset.page === state.page) btn.setAttribute("aria-current", "page");
      else btn.removeAttribute("aria-current");
    });
  }

  function closeMenus(except) {
    $all("details.menu[open]").forEach((d) => { if (d !== except) d.open = false; });
  }

  function stopMetrics() {
    if (state.metricsTimer) { clearInterval(state.metricsTimer); state.metricsTimer = null; }
  }

  function go(page, opts) {
    opts = opts || {};
    if (!PAGE_TITLES[page]) page = "files";
    if (opts.path !== undefined) state.path = opts.path;
    if (opts.q !== undefined) state.search.q = opts.q;
    state.page = page;
    stopMetrics();
    closeMenus();
    view.hidden = false;
    statusPage.hidden = true;
    updateNav();
    updateSessionChrome();
    btnNewFolder.hidden = !(state.session && state.session.writable && page === "files");
    if (page !== "files") state.selected.clear();
    if (page === "search") globalSearch.value = state.search.q;
    else if (page === "files") globalSearch.value = state.filter;
    else globalSearch.value = "";
    globalSearch.placeholder = page === "files" ? "Filtra nella cartella…" : "Cerca in tutte le cartelle…";
    if (page === "files") {
      if (opts.trashMode !== undefined) state.trashMode = Boolean(opts.trashMode);
      renderFiles();
      if (state.trashMode) loadHistory(true);
      else loadBrowse();
    } else if (page === "recent") {
      loadRecent();
    } else if (page === "shared") {
      loadShares();
    } else if (page === "search") {
      renderSearchPage();
      const q = state.search.q.trim();
      if (opts.runNow) runSearch();
      else if (q.length >= 2 && state.search.lastQuery !== q) scheduleSearch(0);
    } else if (page === "stato") {
      view.hidden = true;
      statusPage.hidden = false;
      loadStatus();
      startMetrics();
    }
  }

  function navigateFiles(path) {
    state.path = path;
    state.trashMode = false;
    state.selected.clear();
    state.filter = "";
    if (globalSearch) globalSearch.value = "";
    if (state.page === "files") {
      renderFiles();
      loadBrowse();
    } else {
      go("files", { path });
    }
  }

  function reloadCurrent() {
    if (state.page === "files") {
      if (state.trashMode) loadHistory(true);
      else loadBrowse();
    } else if (state.page === "recent") loadRecent();
    else if (state.page === "shared") loadShares();
    else if (state.page === "search") runSearch();
    else if (state.page === "stato") { loadStatus(); loadMetrics(); }
  }

  // ---------- Files ----------
  function buildCrumbs() {
    const nav = h("nav", { class: "crumbs", "aria-label": "Percorso" });
    nav.append(h("button", { type: "button", "aria-current": state.path === "" ? "location" : null, onclick: () => { if (state.path) navigateFiles(""); } }, "File"));
    if (state.path) {
      const parts = state.path.split("/");
      parts.forEach((part, idx) => {
        nav.append(h("span", { class: "crumb-sep", "aria-hidden": "true", text: "/" }));
        const target = parts.slice(0, idx + 1).join("/");
        nav.append(h("button", { type: "button", "aria-current": idx === parts.length - 1 ? "location" : null, onclick: () => { if (state.path !== target) navigateFiles(target); } }, part));
      });
    }
    return nav;
  }

  function switchTrash(on) {
    state.trashMode = Boolean(on);
    state.selected.clear();
    state.filter = "";
    globalSearch.value = "";
    renderFiles();
    if (state.trashMode) loadHistory(true);
    else loadBrowse();
  }

  function renderFiles() {
    const writable = Boolean(state.session && state.session.writable);
    const root = h("div", { class: "files-page" });
    const seg = h("div", { class: "segmented", role: "group", "aria-label": "Vista file" },
      h("button", { type: "button", "aria-pressed": String(!state.trashMode), onclick: () => { if (state.trashMode) switchTrash(false); } }, "File"),
      h("button", { type: "button", "aria-pressed": String(state.trashMode), onclick: () => { if (!state.trashMode) switchTrash(true); } }, "Eliminati e versioni")
    );
    const toolbar = h("div", { class: "toolbar" }, seg);
    if (!state.trashMode) {
      if (state.path) toolbar.append(buildCrumbs());
      const sortSel = h("select", { "aria-label": "Ordina per" });
      [["name-asc", "Nome A–Z"], ["name-desc", "Nome Z–A"], ["mtime-desc", "Più recenti"], ["mtime-asc", "Meno recenti"], ["size-desc", "Più grandi"], ["size-asc", "Più piccoli"]].forEach(([value, label]) => {
        sortSel.append(h("option", { value, text: label }));
      });
      sortSel.value = state.sort + "-" + state.order;
      sortSel.addEventListener("change", () => {
        const parts = sortSel.value.split("-");
        state.sort = parts[0];
        state.order = parts[1];
        loadBrowse();
      });
      toolbar.append(h("div", { class: "sort-box" }, h("span", { text: "Ordina" }), sortSel));
    }
    root.append(toolbar);
    const bulk = h("div", { class: "bulk-bar", id: "bulkBar", hidden: true });
    root.append(bulk);
    const content = h("div", { id: "filesContent" });
    if (state.trashMode) renderHistoryList(content);
    else renderBrowseList(content);
    root.append(content);
    view.replaceChildren(root);
    refreshBulkBar();
    void writable;
  }

  function emptyState(iconName, title, text, action) {
    return h("div", { class: "card empty" }, svgIcon(iconName), h("strong", { text: title }), h("span", { text: text }), action || null);
  }

  function renderBrowseList(container) {
    const q = state.filter.trim().toLowerCase();
    let entries = state.entries;
    if (q) entries = entries.filter((e) => e.name.toLowerCase().includes(q));
    if (!state.entries.length) {
      const action = (state.session && state.session.writable)
        ? h("button", { type: "button", class: "btn primary", onclick: () => fileInput.click() }, svgIcon("upload"), "Carica file")
        : null;
      container.append(emptyState("folder", "Cartella vuota", "Trascina qui file o cartelle per caricarli.", action));
      return;
    }
    if (!entries.length) {
      container.append(emptyState("search", "Nessun risultato", "Nessun elemento corrisponde al filtro \"" + state.filter.trim() + "\"."));
      return;
    }
    const list = h("ul", { class: "listing", "aria-label": "Elenco file" });
    for (const entry of entries) list.append(buildRow(entry, "files"));
    container.append(list);
    if (state.truncated) container.append(h("p", { class: "notice", text: "Questa cartella contiene troppi elementi: l'elenco è troncato." }));
  }

  async function loadBrowse() {
    const seq = ++state.browseSeq;
    try {
      const data = await api("/api/browse?path=" + encodeURIComponent(state.path) + "&sort=" + state.sort + "&order=" + state.order);
      if (seq !== state.browseSeq || state.page !== "files" || state.trashMode) return;
      state.entries = data.entries || [];
      state.truncated = Boolean(data.truncated);
      state.selected = new Set(Array.from(state.selected).filter((p) => state.entries.some((e) => e.path === p)));
      renderFiles();
    } catch (e) {
      if (!e || e.status === 401) return;
      if (seq !== state.browseSeq) return;
      if (e.status === 404 && state.path) {
        toast("Cartella non trovata", "error");
        state.path = "";
        loadBrowse();
        return;
      }
      toast(e.message || "Impossibile leggere la cartella", "error");
      state.entries = [];
      renderFiles();
    }
  }

  function parentCrumbs(entry) {
    const nav = h("nav", { class: "crumb-links", "aria-label": "Percorso di " + entry.name });
    nav.append(h("button", { type: "button", onclick: () => navigateFiles("") }, "File"));
    const parent = dirname(entry.path);
    if (parent) {
      const parts = parent.split("/");
      parts.forEach((part, idx) => {
        nav.append(h("span", { class: "crumb-sep", "aria-hidden": "true", text: "/" }));
        const target = parts.slice(0, idx + 1).join("/");
        nav.append(h("button", { type: "button", onclick: () => navigateFiles(target) }, part));
      });
    }
    return nav;
  }

  function highlightName(name, q) {
    const frag = document.createDocumentFragment();
    const needle = (q || "").toLowerCase();
    if (!needle) { frag.append(document.createTextNode(name)); return frag; }
    const lower = name.toLowerCase();
    let start = 0, idx;
    while ((idx = lower.indexOf(needle, start)) !== -1) {
      if (idx > start) frag.append(document.createTextNode(name.slice(start, idx)));
      const mark = document.createElement("mark");
      mark.textContent = name.slice(idx, idx + needle.length);
      frag.append(mark);
      start = idx + needle.length;
    }
    if (start < name.length) frag.append(document.createTextNode(name.slice(start)));
    return frag;
  }

  function buildRow(entry, context) {
    const withCheck = context === "files";
    const row = h("li", { class: "row" + (withCheck ? "" : " no-check") + (state.selected.has(entry.path) ? " selected" : ""), dataset: { path: entry.path } });
    if (withCheck) {
      const cb = h("input", { type: "checkbox", checked: state.selected.has(entry.path), "aria-label": "Seleziona " + entry.name });
      cb.addEventListener("change", () => {
        if (cb.checked) state.selected.add(entry.path); else state.selected.delete(entry.path);
        row.classList.toggle("selected", cb.checked);
        refreshBulkBar();
      });
      row.append(h("label", { class: "row-check" }, cb));
    }
    row.append(h("span", { class: "row-icon" }, svgIcon(iconFor(entry), "ficon " + (entry.kind === "DIR" ? "dir" : "file"))));
    const nameBtn = h("button", { type: "button", class: "row-name", title: entry.name, onclick: () => openEntry(entry) });
    if (context === "search") appendChildren(nameBtn, [highlightName(entry.name, state.search.lastQuery || state.search.q)]);
    else nameBtn.textContent = entry.name;
    const metaText = (entry.kind === "DIR" ? "Cartella" : formatBytes(entry.size)) + " · " + formatDate(entry.mtime);
    const main = h("div", { class: "row-main" }, nameBtn, h("span", { class: "row-meta-mobile", text: metaText }));
    if (context !== "files") main.append(parentCrumbs(entry));
    row.append(main);
    row.append(h("span", { class: "row-size", text: entry.kind === "DIR" ? "—" : formatBytes(entry.size) }));
    row.append(h("span", { class: "row-mtime", text: formatDate(entry.mtime) }));
    row.append(h("div", { class: "row-actions" }, buildMenu(entry, context)));
    return row;
  }

  function buildMenu(entry, context) {
    const details = h("details", { class: "menu" });
    const summary = h("summary", { "aria-label": "Azioni per " + entry.name, title: "Azioni" }, svgIcon("more"));
    const panel = h("div", { class: "menu-panel", role: "menu" });
    const addBtn = (label, iconName, handler, danger) => {
      const btn = h("button", { type: "button", class: "menu-item" + (danger ? " danger" : ""), role: "menuitem" }, svgIcon(iconName), h("span", { text: label }));
      btn.addEventListener("click", () => { details.open = false; handler(); });
      panel.append(btn);
    };
    const addLink = (label, iconName, href) => {
      const link = h("a", { class: "menu-item", role: "menuitem", href, download: "" }, svgIcon(iconName), h("span", { text: label }));
      link.addEventListener("click", () => { details.open = false; });
      panel.append(link);
    };
    const sep = () => panel.append(h("div", { class: "menu-sep", role: "separator" }));
    const writable = Boolean(state.session && state.session.writable);
    if (entry.kind === "DIR") {
      addBtn("Apri", "folder", () => navigateFiles(entry.path));
    } else {
      addBtn("Anteprima", "open", () => openPreview(entry));
      addLink("Scarica", "download", downloadURL(entry.path, false));
    }
    if (context !== "files") addBtn("Apri cartella", "folder", () => navigateFiles(dirname(entry.path)));
    if (entry.kind === "FILE") addBtn("Versioni", "history", () => openVersions(entry));
    if (writable) {
      sep();
      addBtn("Condividi", "share", () => openShareCreate({ path: entry.path }));
      addBtn("Rinomina", "edit", () => openRename(entry));
      sep();
      addBtn("Elimina", "trash", () => openDeleteConfirm([entry]), true);
    }
    details.append(summary, panel);
    details.addEventListener("toggle", () => { if (details.open) closeMenus(details); });
    return details;
  }

  function openEntry(entry) {
    if (entry.kind === "DIR") navigateFiles(entry.path);
    else openPreview(entry);
  }

  function refreshBulkBar() {
    const bar = $("#bulkBar");
    if (!bar) return;
    const count = state.selected.size;
    bar.hidden = count === 0;
    bar.replaceChildren();
    if (!count) return;
    bar.append(h("span", { text: count + (count === 1 ? " elemento selezionato" : " elementi selezionati") }));
    const selectedEntries = state.entries.filter((e) => state.selected.has(e.path));
    const fileCount = selectedEntries.filter((e) => e.kind === "FILE").length;
    if (fileCount > 0) bar.append(h("button", { type: "button", class: "btn small", onclick: downloadSelected }, svgIcon("download"), "Scarica"));
    if (state.session && state.session.writable) bar.append(h("button", { type: "button", class: "btn small danger", onclick: deleteSelected }, svgIcon("trash"), "Elimina"));
    bar.append(h("button", { type: "button", class: "btn small ghost", onclick: () => {
      state.selected.clear();
      $all(".row.selected").forEach((r) => r.classList.remove("selected"));
      $all(".row-check input").forEach((c) => { c.checked = false; });
      refreshBulkBar();
    } }, "Deseleziona"));
    if (state.entries.length > 1) bar.append(h("button", { type: "button", class: "btn small ghost", text: "Seleziona tutti", onclick: () => {
      state.selected = new Set(state.entries.map((e) => e.path));
      $all(".row").forEach((r) => r.classList.add("selected"));
      $all(".row-check input").forEach((c) => { c.checked = true; });
      refreshBulkBar();
    } }));
  }

  function triggerDownload(url) {
    const a = h("a", { href: url, download: "", hidden: true });
    document.body.append(a);
    a.click();
    setTimeout(() => a.remove(), 1500);
  }

  function downloadSelected() {
    const files = state.entries.filter((e) => state.selected.has(e.path) && e.kind === "FILE");
    if (!files.length) { toast("Nessun file selezionato: le cartelle non vengono scaricate.", ""); return; }
    files.forEach((entry, idx) => setTimeout(() => triggerDownload(downloadURL(entry.path, false)), idx * 300));
    toast(files.length === 1 ? "Download avviato" : "Download avviato per " + files.length + " file", "ok");
  }

  function deleteSelected() {
    const entries = state.entries.filter((e) => state.selected.has(e.path));
    if (!entries.length) return;
    openDeleteConfirm(entries);
  }

  // ---------- Delete confirm ----------
  function openDeleteConfirm(entries) {
    const names = h("ul", { class: "share-result-list" });
    entries.slice(0, 8).forEach((e) => names.append(h("li", { text: e.name })));
    if (entries.length > 8) names.append(h("li", { text: "… e altri " + (entries.length - 8) + " elementi" }));
    const statsEl = h("div", { class: "stat-line", text: "Calcolo dimensioni…" });
    const content = h("div", {},
      h("p", { class: "confirm-text", text: entries.length === 1 ? "Eliminare \"" + entries[0].name + "\"?" : "Eliminare " + entries.length + " elementi?" }),
      names,
      statsEl,
      h("p", { class: "confirm-warning", text: "Gli elementi verranno spostati nel cestino (.sync-trash) e resteranno recuperabili da Eliminati e versioni." })
    );
    Promise.all(entries.map((e) => api("/api/entry?path=" + encodeURIComponent(e.path)).catch(() => null))).then((results) => {
      if (!statsEl.isConnected) return;
      let files = 0, bytes = 0, ok = false;
      for (const r of results) { if (r) { ok = true; files += r.files || 0; bytes += r.bytes || 0; } }
      if (ok) statsEl.textContent = files + (files === 1 ? " file" : " file") + " · " + formatBytes(bytes);
      else statsEl.textContent = "Dettagli non disponibili";
    });
    openConfirm({
      title: "Elimina",
      content,
      confirmLabel: entries.length > 1 ? "Elimina " + entries.length + " elementi" : "Elimina",
      danger: true,
      onConfirm: async () => {
        const errors = [];
        for (const entry of entries) {
          try { await api("/api/delete?path=" + encodeURIComponent(entry.path) + "&confirm=1", { method: "POST" }); }
          catch (e) { if (e && e.status === 401) return; errors.push(entry.name + ": " + (e.message || "errore")); }
        }
        if (errors.length) { toast(errors[0], "error", 6000); }
        else { toast(entries.length === 1 ? "Spostato nel cestino" : entries.length + " elementi spostati nel cestino", "ok"); }
        state.selected.clear();
        closeAllModals();
        reloadCurrent();
      },
    });
  }

  // ---------- History (Deleted & versions) ----------
  function renderHistoryList(container) {
    container.append(h("p", { class: "muted small", text: "Elementi eliminati conservati nel cestino. Puoi scaricare una versione o ripristinarla nel file originale." }));
    const listEl = h("div", { id: "historyList" });
    container.append(listEl);
    renderHistoryInto();
  }

  function renderHistoryInto() {
    const box = $("#historyList");
    if (!box) return;
    box.replaceChildren();
    if (!state.history.length) {
      box.append(emptyState("trash", "Nessun elemento eliminato", "I file eliminati dalla UI o dai client finiscono qui."));
      return;
    }
    const list = h("ul", { class: "listing", "aria-label": "Elementi eliminati" });
    for (const row of state.history) list.append(buildHistoryRow(row));
    box.append(list);
    if (state.historyHasMore) {
      box.append(h("div", { class: "toolbar" }, h("button", { type: "button", class: "btn", onclick: () => loadHistory(false) }, "Carica altri")));
    }
  }

  function buildHistoryRow(row) {
    const writable = Boolean(state.session && state.session.writable);
    const item = h("li", { class: "row no-check" });
    item.append(h("span", { class: "row-icon" }, svgIcon("history", "ficon file")));
    const meta = h("div", { class: "row-main" },
      h("span", { class: "row-name", text: row.original }),
      h("span", { class: "row-meta-mobile", text: formatBytes(row.size) + " · " + formatSuffix(row.suffix) })
    );
    item.append(meta);
    item.append(h("span", { class: "row-size", text: formatBytes(row.size) }));
    item.append(h("span", { class: "row-mtime", text: formatSuffix(row.suffix) }));
    const actions = h("div", { class: "row-actions" });
    const details = h("details", { class: "menu" });
    const panel = h("div", { class: "menu-panel", role: "menu" });
    const dlPath = ".sync-trash/" + row.path;
    const dl = h("a", { class: "menu-item", role: "menuitem", href: downloadURL(dlPath, false), download: "" }, svgIcon("download"), h("span", { text: "Scarica" }));
    dl.addEventListener("click", () => { details.open = false; });
    panel.append(dl);
    if (writable) {
      const restore = h("button", { type: "button", class: "menu-item", role: "menuitem" }, svgIcon("restore"), h("span", { text: "Ripristina" }));
      restore.addEventListener("click", () => { details.open = false; openRestoreConfirm(row); });
      panel.append(restore);
    }
    details.append(h("summary", { "aria-label": "Azioni per " + row.original, title: "Azioni" }, svgIcon("more")), panel);
    details.addEventListener("toggle", () => { if (details.open) closeMenus(details); });
    actions.append(details);
    item.append(actions);
    return item;
  }

  async function loadHistory(reset) {
    if (reset) { state.history = []; state.historyOffset = 0; state.historyHasMore = true; }
    const seq = ++state.historySeq;
    try {
      const rows = await api("/api/history?limit=50&offset=" + state.historyOffset);
      if (seq !== state.historySeq || !state.trashMode || state.page !== "files") return;
      state.history = state.history.concat(rows || []);
      state.historyOffset += (rows || []).length;
      state.historyHasMore = (rows || []).length === 50;
      renderHistoryInto();
    } catch (e) {
      if (e && e.status === 401) return;
      if (seq === state.historySeq) toast(e.message || "Cronologia non disponibile", "error");
    }
  }

  function openRestoreConfirm(row) {
    const isTrashRow = Boolean(row.original && row.suffix);
    const path = isTrashRow ? row.original : row.path;
    const version = isTrashRow ? row.suffix : null;
    const content = h("div", {},
      h("p", { class: "confirm-text" }, "Ripristinare ", h("strong", { text: basename(path) }), isTrashRow ? " alla versione del " + formatSuffix(version) + "?" : "?"),
      h("p", { class: "muted small", text: "La versione attuale del file, se presente, verrà conservata nello storico." })
    );
    openConfirm({
      title: "Ripristina versione",
      content,
      confirmLabel: "Ripristina",
      onConfirm: async () => {
        const payload = { path, version: version || "latest" };
        await api("/api/restore", { method: "POST", body: payload });
        closeAllModals();
        toast("Versione ripristinata", "ok");
        reloadCurrent();
      },
    });
  }

  // ---------- Preview ----------
  const IMAGE_PREVIEW_MAX = 10 * 1024 * 1024;

  function openPreview(entry) {
    const ext = extOf(entry.name);
    const inlineURL = downloadURL(entry.path, true);
    const dlURL = downloadURL(entry.path, false);
    const stage = h("div", { class: "preview-stage" });
    const actions = h("div", { class: "modal-actions-row" },
      h("a", { class: "btn small", href: dlURL, download: "" }, svgIcon("download"), "Scarica"),
      h("a", { class: "btn small", href: inlineURL, target: "_blank", rel: "noopener" }, svgIcon("open"), "Apri in nuova scheda")
    );
    const content = h("div", {}, actions, stage);
    let mediaEl = null;
    const ctrl = openModal({
      title: entry.name,
      size: "preview",
      content,
      onOpen: (c) => {
        const closeBtn = $(".modal-head .icon-btn", c.el);
        if (closeBtn) closeBtn.focus();
      },
      onClose: () => {
        if (mediaEl) {
          try { if (mediaEl.pause) mediaEl.pause(); } catch (_) { /* ignore */ }
          if (mediaEl.removeAttribute) mediaEl.removeAttribute("src");
        }
        stage.replaceChildren();
      },
    });
    const fallback = (message) => {
      if (ctrl.closed) return;
      stage.replaceChildren(h("div", { class: "preview-fallback" }, svgIcon(iconFor(entry)),
        h("p", { text: message }),
        h("a", { class: "btn primary small", href: dlURL, download: "" }, svgIcon("download"), "Scarica file")));
    };
    if (EXT.image.has(ext)) {
      if (entry.size > IMAGE_PREVIEW_MAX) {
        fallback("Immagine troppo grande per l'anteprima (massimo 10 MB). Scaricala per vederla.");
      } else {
        const img = h("img", { src: inlineURL, alt: entry.name, loading: "lazy" });
        img.addEventListener("error", () => fallback("Impossibile mostrare l'immagine."));
        stage.append(img);
      }
    } else if (EXT.pdf.has(ext)) {
      stage.append(h("iframe", { src: inlineURL, title: "Anteprima PDF di " + entry.name }));
    } else if (EXT.audio.has(ext)) {
      const audio = h("audio", { controls: true, preload: "metadata", src: inlineURL });
      audio.addEventListener("error", () => fallback("Impossibile riprodurre l'audio."));
      mediaEl = audio;
      stage.append(audio);
    } else if (EXT.video.has(ext) && (ext === "mp4" || ext === "webm")) {
      const video = h("video", { controls: true, preload: "metadata", src: inlineURL, playsinline: true });
      video.addEventListener("error", () => fallback("Impossibile riprodurre il video."));
      mediaEl = video;
      stage.append(video);
    } else if (EXT.text.has(ext)) {
      loadTextPreview(entry, stage, ctrl, fallback);
    } else {
      fallback("Anteprima non disponibile per questo tipo di file.");
    }
  }

  async function loadTextPreview(entry, stage, ctrl, fallback) {
    stage.replaceChildren(h("p", { class: "muted", text: "Caricamento anteprima…" }));
    try {
      const res = await fetch(downloadURL(entry.path, true), { headers: { Range: "bytes=0-65535" }, credentials: "same-origin" });
      if (res.status === 401) { handleSignedOut(); return; }
      if (!res.ok && res.status !== 206) throw new Error("Errore " + res.status);
      const buf = await res.arrayBuffer();
      const viewBytes = new Uint8Array(buf, 0, Math.min(buf.byteLength, 65536));
      const text = new TextDecoder("utf-8", { fatal: false }).decode(viewBytes);
      if (ctrl.closed) return;
      const nodes = [h("pre", { class: "preview-text", text: text || "(file vuoto)" })];
      if (entry.size > 65536) {
        nodes.push(h("p", { class: "muted small", text: "Prime 64 KiB del file (" + formatBytes(entry.size) + "). Scarica per vedere tutto." }));
      }
      stage.replaceChildren(...nodes);
    } catch (e) {
      if (ctrl.closed) return;
      fallback("Anteprima non disponibile: " + ((e && e.message) || "errore"));
    }
  }

  // ---------- Versions ----------
  async function openVersions(entry) {
    const content = h("div", {}, h("p", { class: "muted", text: "Caricamento versioni…" }));
    const closeBtn = h("button", { type: "button", class: "btn", text: "Chiudi" });
    const ctrl = openModal({ title: "Versioni · " + entry.name, content, footer: [closeBtn], onOpen: () => closeBtn.focus() });
    closeBtn.addEventListener("click", () => ctrl.close());
    try {
      const versions = await api("/api/versions?path=" + encodeURIComponent(entry.path));
      if (ctrl.closed) return;
      if (!versions || !versions.length) {
        content.replaceChildren(h("div", { class: "empty" }, svgIcon("history"), h("strong", { text: "Nessuna versione precedente" }), h("span", { text: "Quando questo file viene modificato, le versioni precedenti compaiono qui." })));
        return;
      }
      const writable = Boolean(state.session && state.session.writable);
      const list = h("div", { class: "version-list" });
      for (const version of versions) {
        const actions = h("div", { class: "version-actions" },
          h("a", { class: "btn small", href: downloadURL(version.path, false), download: "" }, svgIcon("download"), "Scarica")
        );
        if (writable) {
          const restoreBtn = h("button", { type: "button", class: "btn small primary" }, svgIcon("restore"), "Ripristina");
          restoreBtn.addEventListener("click", () => openRestoreConfirm({ original: entry.path, suffix: version.suffix }));
          actions.append(restoreBtn);
        }
        list.append(h("div", { class: "version-row" },
          h("div", { class: "version-meta" }, h("strong", { text: formatSuffix(version.suffix) }), h("span", { class: "muted small", text: formatBytes(version.size) + " · " + formatDate(version.mtime) })),
          actions
        ));
      }
      content.replaceChildren(h("p", { class: "muted small", text: "Versioni conservate nello storico del NAS." }), list);
    } catch (e) {
      if (ctrl.closed || (e && e.status === 401)) return;
      content.replaceChildren(h("p", { class: "form-error", text: (e && e.message) || "Versioni non disponibili" }));
    }
  }

  // ---------- Rename / New folder ----------
  function openRename(entry) {
    const input = h("input", { type: "text", id: "renameInput", value: entry.name, maxlength: "255", autocomplete: "off", required: true });
    const field = h("label", { class: "field", for: "renameInput" }, h("span", { text: "Nuovo nome" }), input);
    openFormModal({
      title: "Rinomina",
      body: field,
      submitLabel: "Rinomina",
      focus: input,
      submit: async (ctx) => {
        const name = input.value;
        if (!name) throw new Error("Inserisci un nome.");
        if (/[\/\\]/.test(name) || name === "." || name === "..") throw new Error("Il nome non può contenere / o \\.");
        if (name === entry.name) { ctx.ctrl.close(); return; }
        await api("/api/rename?path=" + encodeURIComponent(entry.path) + "&name=" + encodeURIComponent(name), { method: "POST" });
        ctx.ctrl.close();
        toast("Elemento rinominato", "ok");
        reloadCurrent();
      },
    });
  }

  function openNewFolder() {
    const input = h("input", { type: "text", id: "folderInput", maxlength: "255", autocomplete: "off", placeholder: "Nome cartella", required: true });
    const field = h("label", { class: "field", for: "folderInput" }, h("span", { text: "Nome" }), input);
    const dest = state.path ? "Verrà creata in " + state.path : "Verrà creata nella cartella principale.";
    openFormModal({
      title: "Nuova cartella",
      body: h("div", {}, field, h("p", { class: "form-hint", text: dest })),
      submitLabel: "Crea",
      focus: input,
      submit: async (ctx) => {
        const name = input.value;
        if (!name) throw new Error("Inserisci un nome.");
        if (/[\/\\]/.test(name) || name === "." || name === "..") throw new Error("Il nome non può contenere / o \\.");
        await api("/api/mkdir?path=" + encodeURIComponent(state.path) + "&name=" + encodeURIComponent(name), { method: "POST" });
        ctx.ctrl.close();
        toast("Cartella creata", "ok");
        if (state.page === "files") { state.trashMode = false; loadBrowse(); } else reloadCurrent();
      },
    });
  }

  // ---------- Shared links ----------
  function kindLabel(kind) {
    if (kind === "folder") return "Cartella";
    if (kind === "upload") return "Solo invio";
    return "File";
  }

  async function copyText(text) {
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(text);
        return true;
      }
    } catch (_) { /* fall through */ }
    const ta = h("textarea", { class: "clipboard-helper", readonly: true });
    ta.value = text;
    document.body.append(ta);
    ta.focus();
    ta.select();
    let ok = false;
    try { ok = document.execCommand("copy"); } catch (_) { ok = false; }
    ta.remove();
    return ok;
  }

  async function loadShares() {
    if (!state.session || !state.session.can_share) { state.shares = []; renderShares(); return; }
    try {
      const list = await api("/api/share");
      if (state.page !== "shared") return;
      state.shares = list || [];
      renderShares();
    } catch (e) {
      if (!e || e.status === 401) return;
      if (state.page === "shared") {
        toast(e.message || "Impossibile caricare i link", "error");
        state.shares = [];
        renderShares();
      }
    }
  }

  function renderShares() {
    const canShare = Boolean(state.session && state.session.can_share);
    const head = h("div", { class: "page-head" },
      h("div", {}, h("h1", { text: "Condivisi" }), h("p", { class: "muted", text: "Link pubblici attivi generati dal NAS." })),
      canShare ? h("button", { type: "button", class: "btn primary", onclick: () => openShareCreate({}) }, svgIcon("share"), "Nuovo link") : null
    );
    const wrap = h("div", {});
    if (!canShare) {
      wrap.append(emptyState("lock", "Condivisione non disponibile", "Imposta WEB_PASSWORD in server.conf per creare e gestire link."));
    } else if (!state.shares.length) {
      wrap.append(h("div", { class: "card empty" }, svgIcon("share"), h("strong", { text: "Nessun link attivo" }), h("span", { text: "Condividi un file o una cartella con un link pubblico." }),
        h("button", { type: "button", class: "btn primary", onclick: () => openShareCreate({}) }, "Crea il primo link")));
    } else {
      const grid = h("div", { class: "share-grid" });
      for (const share of state.shares) grid.append(buildShareCard(share));
      wrap.append(grid);
    }
    view.replaceChildren(head, wrap);
  }

  function buildShareCard(share) {
    const badges = h("div", { class: "share-badges" },
      h("span", { class: "badge accent", text: kindLabel(share.kind) }),
      share.has_password ? h("span", { class: "badge warn" }, svgIcon("lock"), "Protetta") : null,
      h("span", { class: "badge", text: share.expires ? "Scade " + formatDate(share.expires) : "Nessuna scadenza" })
    );
    const copyBtn = h("button", { type: "button", class: "btn small primary" }, svgIcon("copy"), "Copia link");
    copyBtn.addEventListener("click", async () => {
      const ok = await copyText(share.url);
      toast(ok ? "Link copiato negli appunti" : "Copia non riuscita: seleziona il link manualmente", ok ? "ok" : "error");
    });
    const revokeBtn = h("button", { type: "button", class: "btn small danger" }, svgIcon("trash"), "Revoca");
    revokeBtn.addEventListener("click", () => {
      openConfirm({
        title: "Revoca link",
        content: h("div", {},
          h("p", { class: "confirm-text", text: "Revocare il link per \"" + share.path + "\"?" }),
          h("p", { class: "muted small", text: "Chi lo ha salvato non potrà più accedervi. L'operazione non è reversibile." })
        ),
        confirmLabel: "Revoca",
        danger: true,
        onConfirm: async () => {
          await api("/api/share?token=" + encodeURIComponent(share.token), { method: "DELETE" });
          closeAllModals();
          toast("Link revocato", "ok");
          loadShares();
        },
      });
    });
    const stats = h("div", { class: "share-stats" },
      h("span", { text: "Creato " + formatDate(share.created) }),
      h("span", { text: "Download: " + (share.downloads || 0) }),
      (share.kind === "upload" || share.uploads) ? h("span", { text: "Upload: " + (share.uploads || 0) }) : null
    );
    return h("article", { class: "card share-item-card" },
      h("div", { class: "share-card-top" },
        h("div", { class: "share-path" }, share.path, badges),
        h("div", { class: "share-actions" }, revokeBtn)
      ),
      h("div", { class: "share-url-row" },
        h("code", { class: "share-url", text: share.url }),
        copyBtn,
        h("a", { class: "btn small", href: share.url, target: "_blank", rel: "noopener" }, svgIcon("open"), "Apri")
      ),
      stats
    );
  }

  function openShareResult(viewData) {
    const copyBtn = h("button", { type: "button", class: "btn primary" }, svgIcon("copy"), "Copia link");
    const closeBtn = h("button", { type: "button", class: "btn", text: "Chiudi" });
    let ctrl;
    copyBtn.addEventListener("click", async () => {
      const ok = await copyText(viewData.url);
      toast(ok ? "Link copiato negli appunti" : "Copia non riuscita: seleziona il link manualmente", ok ? "ok" : "error");
    });
    closeBtn.addEventListener("click", () => ctrl.close());
    const content = h("div", {},
      h("p", { class: "confirm-text", text: "Link pubblico per " + viewData.path + " (" + kindLabel(viewData.kind).toLowerCase() + ")" }),
      h("code", { class: "share-url", text: viewData.url }),
      h("p", { class: "muted small", text: viewData.expires ? "Scade il " + formatDate(viewData.expires) : "Nessuna scadenza impostata." + (viewData.has_password ? " Protetto da password." : "") })
    );
    ctrl = openModal({ title: "Link pronto", content, footer: [h("a", { class: "btn", href: viewData.url, target: "_blank", rel: "noopener" }, svgIcon("open"), "Apri"), closeBtn, copyBtn], onOpen: () => copyBtn.focus() });
  }

  function openShareCreate(opts) {
    opts = opts || {};
    const pathInput = h("input", { type: "text", id: "sharePath", value: opts.path || "", placeholder: "es. Documenti/contratto.pdf", autocomplete: "off", required: true });
    const kindSel = h("select", { id: "shareKind" });
    [["auto", "Rileva automaticamente"], ["file", "File (scaricabile)"], ["folder", "Cartella (consultazione)"], ["upload", "Cartella (solo invio)"]].forEach(([v, label]) => kindSel.append(h("option", { value: v, text: label })));
    const expirySel = h("select", { id: "shareExpiry" });
    [["7", "7 giorni"], ["1", "1 giorno"], ["30", "30 giorni"], ["0", "Mai"], ["custom", "Data personalizzata…"]].forEach(([v, label]) => expirySel.append(h("option", { value: v, text: label })));
    const dateInput = h("input", { type: "date", id: "shareDate", "aria-label": "Data di scadenza" });
    const dateField = h("label", { class: "field", for: "shareDate", hidden: true }, h("span", { text: "Scade il" }), dateInput);
    expirySel.addEventListener("change", () => {
      const custom = expirySel.value === "custom";
      dateField.hidden = !custom;
      if (custom) dateInput.focus();
    });
    const passInput = h("input", { type: "password", id: "sharePass", autocomplete: "new-password", placeholder: "Nessuna password (opzionale)", minlength: "4" });
    const body = h("div", {},
      h("label", { class: "field", for: "sharePath" }, h("span", { text: "Percorso nella share" }), pathInput),
      h("label", { class: "field", for: "shareKind" }, h("span", { text: "Tipo di link" }), kindSel),
      h("label", { class: "field", for: "shareExpiry" }, h("span", { text: "Scadenza" }), expirySel),
      dateField,
      h("label", { class: "field", for: "sharePass" }, h("span", { text: "Password (opzionale)" }), passInput, h("span", { class: "form-hint", text: "Se impostata, minimo 4 caratteri." }))
    );
    openFormModal({
      title: "Nuovo link condiviso",
      body,
      submitLabel: "Crea link",
      focus: pathInput,
      submit: async (ctx) => {
        const rel = pathInput.value.trim();
        if (!rel) throw new Error("Inserisci il percorso di un file o di una cartella.");
        if (rel.startsWith("/") || rel.includes("..") || rel.includes("\\")) throw new Error("Percorso non valido.");
        const password = passInput.value;
        if (password && password.length < 4) throw new Error("La password deve avere almeno 4 caratteri.");
        const query = new URLSearchParams({ path: rel, kind: kindSel.value });
        if (expirySel.value === "custom") {
          const parts = (dateInput.value || "").split("-");
          if (parts.length !== 3) throw new Error("Scegli una data di scadenza.");
          const d = new Date(Number(parts[0]), Number(parts[1]) - 1, Number(parts[2]), 23, 59, 59);
          if (Number.isNaN(d.getTime())) throw new Error("Data di scadenza non valida.");
          const ts = Math.floor(d.getTime() / 1000);
          if (ts <= Math.floor(Date.now() / 1000)) throw new Error("La data di scadenza deve essere futura.");
          query.set("expires_at", String(ts));
        } else {
          query.set("days", expirySel.value);
        }
        const created = await api("/api/share?" + query.toString(), {
          method: "POST",
          headers: { "Content-Type": "application/x-www-form-urlencoded" },
          body: new URLSearchParams({ password }),
        });
        ctx.ctrl.close();
        toast("Link condiviso creato", "ok");
        openShareResult(created);
        if (state.page === "shared") loadShares();
      },
    });
  }

  // ---------- Recent ----------
  async function loadRecent() {
    const seq = ++state.recentSeq;
    view.replaceChildren(
      h("div", { class: "page-head" }, h("div", {}, h("h1", { text: "Recenti" }), h("p", { class: "muted", text: "File modificati di recente nella share." }))),
      h("div", { class: "card empty" }, h("span", { text: "Caricamento…" }))
    );
    try {
      const rows = await api("/api/recent?limit=50");
      if (seq !== state.recentSeq || state.page !== "recent") return;
      state.recent = (rows || []).map((r) => Object.assign({ kind: "FILE" }, r));
      renderRecent();
    } catch (e) {
      if (!e || e.status === 401) return;
      if (seq !== state.recentSeq) return;
      toast(e.message || "Impossibile caricare i recenti", "error");
      state.recent = [];
      renderRecent();
    }
  }

  function renderRecent() {
    const head = h("div", { class: "page-head" },
      h("div", {}, h("h1", { text: "Recenti" }), h("p", { class: "muted", text: "File modificati di recente nella share." })),
      h("button", { type: "button", class: "btn", onclick: loadRecent }, svgIcon("refresh"), "Aggiorna")
    );
    let content;
    if (!state.recent.length) content = emptyState("history", "Nessun file recente", "I file modificati di recente compariranno qui.");
    else {
      const list = h("ul", { class: "listing", "aria-label": "File recenti" });
      for (const entry of state.recent) list.append(buildRow(entry, "recent"));
      content = list;
    }
    view.replaceChildren(head, content);
  }

  // ---------- Search ----------
  function scheduleSearch(delay) {
    if (state.search.timer) clearTimeout(state.search.timer);
    state.search.timer = setTimeout(runSearch, delay === undefined ? 300 : delay);
  }

  async function runSearch() {
    const q = state.search.q.trim();
    if (state.search.controller) { try { state.search.controller.abort(); } catch (_) { /* ignore */ } }
    if (q.length < 2) {
      state.search.hits = []; state.search.truncated = false; state.search.loading = false; state.search.error = ""; state.search.lastQuery = "";
      if (state.page === "search") renderSearchResults();
      return;
    }
    const controller = new AbortController();
    state.search.controller = controller;
    state.search.loading = true;
    state.search.error = "";
    if (state.page === "search") renderSearchResults();
    try {
      const data = await api("/api/search?q=" + encodeURIComponent(q), { signal: controller.signal });
      if (controller !== state.search.controller) return;
      state.search.hits = data.hits || [];
      state.search.truncated = Boolean(data.truncated);
      state.search.lastQuery = q;
      state.search.loading = false;
      if (state.page === "search") renderSearchResults();
    } catch (e) {
      if (e && e.name === "AbortError") return;
      if (controller !== state.search.controller) return;
      state.search.loading = false;
      state.search.error = (e && e.message) || "Ricerca non riuscita";
      if (state.page === "search") renderSearchResults();
    }
  }

  function renderSearchPage() {
    const input = h("input", { id: "searchHeroInput", type: "search", placeholder: "Cerca file e cartelle per nome…", value: state.search.q, autocomplete: "off", "aria-label": "Cerca nel NAS" });
    const form = h("form", { class: "search-hero", role: "search", onsubmit: (e) => { e.preventDefault(); state.search.q = input.value; globalSearch.value = input.value; scheduleSearch(0); } },
      input, h("button", { type: "submit", class: "btn primary" }, svgIcon("search"), "Cerca"));
    const results = h("div", { id: "searchResults" });
    view.replaceChildren(h("div", { class: "page-head" }, h("div", {}, h("h1", { text: "Cerca" }), h("p", { class: "muted", text: "Ricerca per nome in tutte le cartelle della share." }))), form, results);
    input.addEventListener("input", () => {
      state.search.q = input.value;
      globalSearch.value = input.value;
      scheduleSearch();
    });
    renderSearchResults();
    if (!state.search.q.trim()) input.focus();
  }

  function renderSearchResults() {
    const box = $("#searchResults");
    if (!box) return;
    const s = state.search;
    const q = s.q.trim();
    if (q.length < 2) {
      box.replaceChildren(emptyState("search", "Cerca nel NAS", "Scrivi almeno 2 caratteri per cercare per nome in tutte le cartelle."));
      return;
    }
    if (s.loading && !s.hits.length && !s.lastQuery) {
      box.replaceChildren(h("div", { class: "card empty" }, h("span", { text: "Ricerca in corso…" })));
      return;
    }
    if (s.error) {
      box.replaceChildren(emptyState("warning", "Ricerca non riuscita", s.error));
      return;
    }
    if (!s.hits.length) {
      if (s.loading) { box.replaceChildren(h("div", { class: "card empty" }, h("span", { text: "Ricerca in corso…" }))); return; }
      box.replaceChildren(emptyState("search", "Nessun risultato", "Nessun file o cartella contiene \"" + q + "\"."));
      return;
    }
    const list = h("ul", { class: "listing", "aria-label": "Risultati della ricerca" });
    for (const hit of s.hits) list.append(buildRow(hit, "search"));
    const summary = s.hits.length + (s.hits.length === 1 ? " risultato" : " risultati") + (s.loading ? " · aggiornamento…" : "") + (s.truncated ? " · limite raggiunto, affina la ricerca" : "");
    box.replaceChildren(h("p", { class: "muted small", text: summary }), list);
  }

  // ---------- Status ----------
  function setStatusText(id, text) {
    const el = document.getElementById(id);
    if (el) el.textContent = text;
  }

  function startMetrics() {
    stopMetrics();
    if (state.page !== "stato" || document.visibilityState !== "visible") return;
    loadMetrics();
    state.metricsTimer = setInterval(() => {
      if (state.page !== "stato" || document.visibilityState !== "visible") return;
      loadMetrics();
    }, 15000);
  }

  async function loadStatus() {
    try {
      const [status, chunks, session] = await Promise.all([api("/api/status"), api("/api/chunks"), api("/api/session", { auth: false })]);
      if (state.page !== "stato") return;
      state.session = session;
      updateSessionChrome();
      const trashBytes = Number(status.TRASH_USED_BYTES) || 0;
      setStatusText("stVersion", "v" + (status.VERSION || "?"));
      setStatusText("stRun", status.RUNNING === "true" ? "Daemon attivo" : "Daemon non in esecuzione");
      const pending = Number(status.RECOVERY_PENDING) || 0;
      setStatusText("stRecovery", pending > 0 ? "Recovery in sospeso: " + pending + (status.RECOVERY_ERROR ? " · " + status.RECOVERY_ERROR : "") : "Nessun recovery in sospeso");
      setStatusText("stTrash", "Cestino: " + formatBytes(trashBytes) + " (" + (status.TRASH_FILES || "0") + " file) · retention " + (status.RETENTION_DAYS || "?") + " giorni");
      setStatusText("stChunk", formatBytes(chunks.bytes || 0) + (chunks.quota_bytes > 0 ? " / " + formatBytes(chunks.quota_bytes) : ""));
      const bar = document.getElementById("stChunkBar");
      if (bar) bar.value = Math.min(100, Number(chunks.used_percent) || 0);
      setStatusText("stChunkMeta", (chunks.objects || 0) + " oggetti · " + (chunks.snapshots || 0) + " snapshot · chunk " + formatBytes(chunks.chunk_size || 0));
      setStatusText("stWeb", session.writable ? "Modificabile" : "Sola lettura");
      setStatusText("stMode", "Password: " + (session.auth_required ? "attiva" : "non configurata") + " · upload max " + formatBytes(session.max_upload_bytes || 0));
      setStatusText("stLog", "Access log: " + formatBytes(Number(status.ACCESS_LOG_BYTES) || 0));
      setStatusText("stData", "Journal " + formatBytes(Number(status.JOURNAL_BYTES) || 0) + " · Manifest " + formatBytes(Number(status.MANIFEST_BYTES) || 0));
    } catch (e) {
      if (e && e.status === 401) return;
      toast((e && e.message) || "Stato non disponibile", "error");
    }
  }

  async function loadMetrics() {
    if (state.page !== "stato") return;
    try {
      const m = await api("/api/metrics");
      renderMetrics(m);
    } catch (_) { /* background poll: stay quiet */ }
  }

  function renderMetrics(m) {
    if (!m) return;
    setStatusText("stUptime", "Uptime " + formatDuration(m.UPTIME_SECONDS));
    setStatusText("stLoad", "Load " + (m.LOAD_1 || "0") + " / " + (m.LOAD_5 || "0") + " / " + (m.LOAD_15 || "0"));
    const memTotal = Number(m.MEM_TOTAL_BYTES) || 0, memAvail = Number(m.MEM_AVAILABLE_BYTES) || 0;
    setStatusText("stMem", memTotal > 0 ? "Memoria: " + formatBytes(memTotal - memAvail) + " usata di " + formatBytes(memTotal) : "Memoria: —");
    setStatusText("stDisk", "Disco: " + (m.DISK_USAGE_PERCENT || "0") + "% · " + formatBytes(Number(m.DISK_USED_BYTES) || 0) + " / " + formatBytes(Number(m.DISK_TOTAL_BYTES) || 0));
    setStatusText("stQueue", "Coda sync: " + (m.NASBOX_QUEUE_COUNT || "0") + " · staging: " + (m.NASBOX_STAGING_COUNT || "0") + " · lock: " + (m.NASBOX_LOCK_HELD === "true" ? (m.NASBOX_LOCK_OWNER || "occupato") : "libero"));
    const hitRate = m.CHUNK_HAS_HIT_RATE_PERCENT || "0";
    setStatusText("stDedup", "Dedup chunk: " + hitRate + "% hit (" + (m.CHUNK_HAS_HITS || "0") + " hit / " + (m.CHUNK_HAS_MISSES || "0") + " miss)");
    const fsck = m.CHUNK_FSCK_LAST_OK;
    setStatusText("stFsck", "FSCK chunk: " + (fsck === "1" ? "ultimo controllo OK" : fsck === "0" ? "ultimo controllo con errori" : "mai eseguito"));
  }

  // ---------- Uploads ----------
  function uploadStatusText(entry) {
    if (entry.status === "queued") return "In coda";
    if (entry.status === "uploading") return Math.round((entry.progress || 0) * 100) + "%";
    if (entry.status === "done") return "Completato";
    if (entry.status === "cancelled") return "Annullato";
    return entry.error || "Errore";
  }

  function uploadErrorMessage(xhr) {
    let detail = "";
    try {
      const parsed = JSON.parse(xhr.responseText);
      if (parsed && parsed.error) detail = parsed.error;
    } catch (_) {
      detail = (xhr.responseText || "").trim().slice(0, 160);
    }
    if (xhr.status === 413) return "File troppo grande";
    if (xhr.status === 507) return "Spazio chunk esaurito";
    if (xhr.status === 411) return "Dimensione richiesta mancante";
    if (xhr.status === 401) return "Sessione scaduta: accedi di nuovo";
    if (xhr.status === 403) return "Operazione non consentita";
    if (xhr.status === 503) return "NAS occupato, riprova";
    return "Errore " + xhr.status + (detail && xhr.status !== 413 ? ": " + detail : "");
  }

  function queueUploads(items) {
    if (!state.session || !state.session.writable) { toast("Sola lettura: imposta WEB_PASSWORD per caricare file.", "error"); return; }
    const max = Number(state.session.max_upload_bytes) || 0;
    for (const item of items) {
      const dirPath = item.dirPath || "";
      const entry = {
        id: ++state.uploadSeq, file: item.file, dirPath,
        display: joinPath(dirPath, item.file.name),
        status: "queued", progress: 0, error: "", xhr: null, finished: false, saved: null,
      };
      if (max > 0 && item.file.size > max) {
        entry.status = "error";
        entry.error = "File troppo grande (max " + formatBytes(max) + ")";
      }
      state.uploads.push(entry);
    }
    renderUploadTray();
    pumpUploads();
  }

  function pumpUploads() {
    while (state.uploadActive < 2) {
      const next = state.uploads.find((u) => u.status === "queued");
      if (!next) break;
      startUpload(next);
    }
    renderUploadTray();
  }

  function startUpload(entry) {
    state.uploadActive++;
    entry.status = "uploading";
    entry.progress = 0;
    entry.error = "";
    entry.finished = false;
    const xhr = new XMLHttpRequest();
    entry.xhr = xhr;
    xhr.open("PUT", "/api/upload?path=" + encodeURIComponent(entry.dirPath) + "&name=" + encodeURIComponent(entry.file.name), true);
    xhr.setRequestHeader("X-NASBox-Web", "1");
    if (state.session && state.session.csrf) xhr.setRequestHeader("X-CSRF-Token", state.session.csrf);
    xhr.upload.addEventListener("progress", (ev) => {
      if (ev.lengthComputable && ev.total > 0) {
        entry.progress = Math.min(0.99, ev.loaded / ev.total);
        updateUploadProgress(entry);
      }
    });
    const complete = () => {
      if (entry.finished) return;
      entry.finished = true;
      state.uploadActive = Math.max(0, state.uploadActive - 1);
      entry.xhr = null;
      if (entry.status === "done" && state.session) {
        if (state.page === "recent") scheduleFilesRefresh();
        else if (state.page === "files" && !state.trashMode) scheduleFilesRefresh();
      }
      renderUploadTray();
      pumpUploads();
    };
    xhr.addEventListener("load", () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        entry.status = "done";
        entry.progress = 1;
        try {
          const data = JSON.parse(xhr.responseText);
          if (data && data.saved && data.saved[0]) {
            entry.saved = data.saved[0];
            entry.display = joinPath(entry.dirPath, data.saved[0].name);
          }
        } catch (_) { /* keep original name */ }
      } else {
        entry.status = "error";
        entry.error = uploadErrorMessage(xhr);
        if (xhr.status === 401) {
          complete();
          handleSignedOut();
          return;
        }
      }
      complete();
    });
    xhr.addEventListener("error", () => { entry.status = "error"; entry.error = "Errore di rete"; complete(); });
    xhr.addEventListener("abort", () => { entry.status = "cancelled"; entry.error = "Annullato"; complete(); });
    xhr.send(entry.file);
  }

  function scheduleFilesRefresh() {
    if (state.reloadTimer) clearTimeout(state.reloadTimer);
    state.reloadTimer = setTimeout(() => {
      state.reloadTimer = null;
      if (state.page === "files" && !state.trashMode) loadBrowse();
      else if (state.page === "recent") loadRecent();
    }, 500);
  }

  function cancelUpload(entry) {
    if (entry.status === "uploading" && entry.xhr) {
      entry.status = "cancelled";
      try { entry.xhr.abort(); } catch (_) { /* ignore */ }
    } else if (entry.status === "queued") {
      entry.status = "cancelled";
      entry.error = "Annullato";
      renderUploadTray();
    }
  }

  function retryUpload(entry) {
    if (entry.status !== "error" && entry.status !== "cancelled") return;
    entry.status = "queued";
    entry.error = "";
    entry.progress = 0;
    entry.finished = false;
    renderUploadTray();
    pumpUploads();
  }

  function updateUploadProgress(entry) {
    const item = $('[data-upload-id="' + entry.id + '"]', uploadTray);
    if (!item) return;
    const statusEl = $(".upload-status", item);
    if (statusEl) statusEl.textContent = uploadStatusText(entry);
    const bar = $("progress", item);
    if (bar) bar.value = Math.round((entry.progress || 0) * 100);
  }

  function buildUploadItem(entry) {
    const statusEl = h("span", { class: "upload-status" + (entry.status === "error" ? " error" : entry.status === "done" ? " done" : ""), text: uploadStatusText(entry) });
    const controls = h("div", { class: "upload-controls" });
    if (entry.status === "uploading" || entry.status === "queued") {
      controls.append(h("button", { type: "button", class: "icon-btn", "aria-label": "Annulla caricamento di " + entry.display, title: "Annulla", onclick: () => cancelUpload(entry) }, svgIcon("close")));
    } else if (entry.status === "error" || entry.status === "cancelled") {
      controls.append(h("button", { type: "button", class: "icon-btn", "aria-label": "Riprova caricamento di " + entry.display, title: "Riprova", onclick: () => retryUpload(entry) }, svgIcon("refresh")));
    }
    const pct = entry.status === "done" ? 100 : Math.round((entry.progress || 0) * 100);
    return h("div", { class: "upload-item", dataset: { uploadId: String(entry.id) } },
      h("div", { class: "upload-top" }, h("span", { class: "upload-name", title: entry.display, text: entry.display }), statusEl, controls),
      h("progress", { max: 100, value: pct, "aria-label": "Avanzamento di " + entry.display })
    );
  }

  function renderUploadTray() {
    if (!state.uploads.length) {
      uploadTray.hidden = true;
      uploadTray.replaceChildren();
      return;
    }
    uploadTray.hidden = false;
    const active = state.uploads.filter((u) => u.status === "uploading" || u.status === "queued").length;
    const done = state.uploads.filter((u) => u.status === "done").length;
    const title = active ? "Caricamenti (" + done + "/" + state.uploads.length + ")" : "Caricamenti (" + state.uploads.length + ")";
    const closeBtn = h("button", { type: "button", class: "btn ghost small", text: "Chiudi", onclick: () => {
      if (state.uploads.some((u) => u.status === "uploading" || u.status === "queued")) { toast("Attendi o annulla i caricamenti attivi.", ""); return; }
      state.uploads = [];
      renderUploadTray();
    } });
    const list = h("div", { class: "upload-list" });
    for (const entry of state.uploads) list.append(buildUploadItem(entry));
    uploadTray.replaceChildren(h("div", { class: "upload-head" }, h("strong", { text: title }), closeBtn), list);
  }

  // ---------- Drag & drop (files and folders) ----------
  function collectDropped(dataTransfer) {
    const items = dataTransfer && dataTransfer.items ? Array.from(dataTransfer.items) : [];
    const roots = [];
    for (const item of items) {
      if (item.kind !== "file") continue;
      const entry = item.webkitGetAsEntry ? item.webkitGetAsEntry() : null;
      if (entry) roots.push(entry);
    }
    if (!roots.length) {
      const flat = dataTransfer && dataTransfer.files ? Array.from(dataTransfer.files) : [];
      return Promise.resolve(flat.map((file) => ({ file, relParts: [] })));
    }
    const out = [];
    async function walk(entry, parts) {
      if (entry.isFile) {
        const file = await new Promise((resolve, reject) => entry.file(resolve, reject));
        out.push({ file, relParts: parts });
      } else if (entry.isDirectory) {
        const reader = entry.createReader();
        while (true) {
          const batch = await new Promise((resolve, reject) => reader.readEntries(resolve, reject));
          if (!batch.length) break;
          for (const child of batch) await walk(child, parts.concat(entry.name));
        }
      }
    }
    return (async () => {
      for (const root of roots) await walk(root, []);
      return out;
    })();
  }

  async function uploadDropped(dropped) {
    if (!state.session || !state.session.writable) { toast("Sola lettura: imposta WEB_PASSWORD per caricare file.", "error"); return; }
    if (!dropped.length) return;
    if (state.page !== "files") go("files");
    const base = state.path;
    const created = new Set([""]);
    async function ensureDir(relDir) {
      if (!relDir || created.has(relDir)) return;
      const parent = dirname(relDir);
      const name = basename(relDir);
      await ensureDir(parent);
      const parentFull = parent ? joinPath(base, parent) : base;
      try {
        await api("/api/mkdir?path=" + encodeURIComponent(parentFull) + "&name=" + encodeURIComponent(name), { method: "POST" });
      } catch (e) {
        if (!e || e.status !== 409) throw e;
      }
      created.add(relDir);
    }
    const queued = [];
    for (const item of dropped) {
      const relDir = item.relParts.join("/");
      try {
        await ensureDir(relDir);
      } catch (e) {
        if (e && e.status === 401) return;
        toast("Cartella \"" + (relDir || item.file.name) + "\" non creata: " + ((e && e.message) || "errore"), "error");
        continue;
      }
      queued.push({ file: item.file, dirPath: joinPath(base, relDir) });
    }
    if (queued.length) queueUploads(queued);
  }

  // ---------- Event bindings ----------
  function bindEvents() {
    $("#loginForm").addEventListener("submit", onLoginSubmit);
    $all("[data-page]").forEach((btn) => {
      btn.addEventListener("click", () => {
        const page = btn.dataset.page;
        if (page === "files") { state.trashMode = false; navigateFiles(""); }
        else go(page);
      });
    });
    $("#searchForm").addEventListener("submit", (e) => {
      e.preventDefault();
      const q = globalSearch.value.trim();
      if (!q) {
        if (state.page === "search") { state.search.q = ""; renderSearchPage(); renderSearchResults(); }
        return;
      }
      if (state.page === "files") state.filter = "";
      go("search", { q, runNow: true });
    });
    globalSearch.addEventListener("input", () => {
      const value = globalSearch.value;
      if (state.page === "files" && !state.trashMode) {
        state.filter = value;
        const content = $("#filesContent");
        if (content) { content.replaceChildren(); renderBrowseList(content); }
      } else if (state.page === "search") {
        state.search.q = value;
        const hero = $("#searchHeroInput");
        if (hero) hero.value = value;
        scheduleSearch();
      }
    });
    globalSearch.addEventListener("search", () => {
      // Native clear button (x) in search inputs.
      if (globalSearch.value === "") {
        if (state.page === "files" && !state.trashMode) { state.filter = ""; renderFiles(); }
        else if (state.page === "search") { state.search.q = ""; renderSearchPage(); renderSearchResults(); }
      }
    });
    btnUpload.addEventListener("click", () => fileInput.click());
    fileInput.addEventListener("change", () => {
      const files = Array.from(fileInput.files || []);
      fileInput.value = "";
      if (!files.length) return;
      if (state.page !== "files") go("files");
      queueUploads(files.map((file) => ({ file, dirPath: state.path })));
    });
    btnNewFolder.addEventListener("click", openNewFolder);
    $("#btnRefresh").addEventListener("click", reloadCurrent);
    btnLogout.addEventListener("click", onLogout);
    $("#btnStatusRefresh").addEventListener("click", () => { loadStatus(); loadMetrics(); });
    document.addEventListener("click", (e) => {
      if (!e.target.closest("details.menu")) closeMenus();
    });
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && !modalStack.length) closeMenus();
    });
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "hidden") stopMetrics();
      else if (state.page === "stato" && state.session && state.session.authenticated) startMetrics();
    });
    bindDragAndDrop();
  }

  function bindDragAndDrop() {
    let depth = 0;
    const hasFiles = (e) => e.dataTransfer && Array.from(e.dataTransfer.types || []).includes("Files");
    const canDrop = () => state.session && state.session.writable && shell && !shell.hidden;
    window.addEventListener("dragenter", (e) => {
      if (!hasFiles(e) || !canDrop()) return;
      e.preventDefault();
      depth++;
      dropOverlay.hidden = false;
    });
    window.addEventListener("dragover", (e) => {
      if (!hasFiles(e) || !canDrop()) return;
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
    });
    window.addEventListener("dragleave", (e) => {
      if (!hasFiles(e)) return;
      depth = Math.max(0, depth - 1);
      if (depth === 0) dropOverlay.hidden = true;
    });
    window.addEventListener("drop", (e) => {
      if (!hasFiles(e)) return;
      e.preventDefault();
      depth = 0;
      dropOverlay.hidden = true;
      if (!canDrop()) return;
      const pending = collectDropped(e.dataTransfer);
      pending.then(uploadDropped).catch((err) => toast((err && err.message) || "Caricamento non riuscito", "error"));
    });
  }

  boot();
})();
