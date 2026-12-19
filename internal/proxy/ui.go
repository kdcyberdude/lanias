package proxy

import (
	"encoding/json"
	"html"
	"html/template"
	"net/http"

	"github.com/kdcyberdude/lanias/internal/peer"
)

func htmlEscape(s string) string {
	return html.EscapeString(s)
}

var disambigTmpl = template.Must(template.New("disambig").Funcs(template.FuncMap{
	"inc": func(i int) int { return i + 1 },
}).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Slug}}.local — Choose Instance · lanias</title>
<style>
  :root {
    --bg: #0b0e14;
    --card: #131822;
    --card-hover: #1a2130;
    --border: #252f42;
    --text: #e6edf3;
    --muted: #8b949e;
    --accent: #58a6ff;
    --badge-bg: #1e2a3d;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    min-height: 100vh;
    background: radial-gradient(circle at top, #121a29 0%, var(--bg) 60%);
    color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Inter, sans-serif;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 24px;
  }
  .wrap { width: 100%; max-width: 560px; }
  .header { margin-bottom: 20px; }
  .eyebrow {
    font-size: 12px;
    letter-spacing: .08em;
    text-transform: uppercase;
    color: var(--accent);
    font-weight: 600;
  }
  h1 { margin: 6px 0 6px; font-size: 26px; font-weight: 650; }
  .sub { margin: 0; color: var(--muted); font-size: 14px; }
  .list { display: flex; flex-direction: column; gap: 10px; }
  .item {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 15px 18px;
    background: var(--card);
    border: 1px solid var(--border);
    border-radius: 12px;
    text-decoration: none;
    color: inherit;
    transition: background .12s ease, border-color .12s ease, transform .12s ease;
  }
  .item:hover, .item:focus-visible {
    background: var(--card-hover);
    border-color: var(--accent);
    transform: translateY(-1px);
    outline: none;
  }
  .key {
    width: 28px; height: 28px;
    border-radius: 7px;
    background: var(--badge-bg);
    border: 1px solid #304260;
    color: var(--accent);
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 13px; font-weight: 700;
    display: grid; place-items: center;
    flex-shrink: 0;
  }
  .meta { flex: 1; min-width: 0; }
  .top { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .host-badge {
    font-size: 11px; font-weight: 700; text-transform: uppercase;
    padding: 2px 7px; border-radius: 999px;
    background: var(--badge-bg); color: #9ecbff; border: 1px solid #2a3c59;
  }
  .url {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 15px; font-weight: 600; color: var(--text);
  }
  .desc {
    margin-top: 4px; font-size: 12.5px; color: var(--muted);
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
  }
  .arrow { color: var(--muted); font-size: 18px; }
  .footer {
    margin-top: 18px; display: flex; justify-content: space-between; align-items: center;
    font-size: 12.5px; color: var(--muted);
  }
  .footer a { color: var(--accent); text-decoration: none; }
</style>
</head>
<body>
<div class="wrap">
  <div class="header">
    <div class="eyebrow">lanias &middot; multiple instances detected</div>
    <h1>{{.FQDN}}</h1>
    <p class="sub">Press a number key (1&ndash;{{len .Choices}}) or click an instance to open it directly.</p>
  </div>
  <div class="list">
    {{- range $i, $c := .Choices}}
    <a class="item" href="{{$c.URL}}" data-idx="{{$i}}">
      <div class="key">{{inc $i}}</div>
      <div class="meta">
        <div class="top">
          <span class="host-badge">{{$c.HostTag}}</span>
          <span class="url">{{$c.URL}}</span>
        </div>
        <div class="desc">
          {{- if $c.HTMLTitle}}{{$c.HTMLTitle}} &middot; {{end -}}
          {{$c.ProcessName}} :{{$c.Port}}
          {{- if $c.Hostname}} &middot; {{$c.Hostname}}{{end -}}
          {{- if $c.CWD}} &middot; {{$c.CWD}}{{end -}}
        </div>
      </div>
      <div class="arrow">&rarr;</div>
    </a>
    {{- end}}
  </div>
  <div class="footer">
    <span>Tip: bookmark host-qualified URLs to skip this screen.</span>
    <a href="http://hub.local">All LAN Services (hub.local) &rarr;</a>
  </div>
</div>
<script>
  const links = Array.from(document.querySelectorAll('a.item'));
  window.addEventListener('keydown', (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const n = parseInt(e.key, 10);
    if (n >= 1 && n <= links.length) {
      e.preventDefault();
      window.location.href = links[n - 1].href;
    }
  });
</script>
</body>
</html>
`))

func (s *Server) serveDisambiguationHTML(w http.ResponseWriter, route peer.Route) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = disambigTmpl.Execute(w, route)
}

var hubTmpl = template.Must(template.New("hub").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>lanias — LAN Web Hub</title>
<style>
  :root {
    --bg: #090c12;
    --surface: #111622;
    --surface-hover: #171f30;
    --border: #222c40;
    --text: #e6edf3;
    --muted: #8b949e;
    --accent: #58a6ff;
    --accent-bg: #1f6feb;
    --accent-bg-hover: #388bfd;
    --green: #3fb950;
    --amber: #e3b341;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    min-height: 100vh;
    background: radial-gradient(ellipse at top, #121c30 0%, var(--bg) 55%);
    color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Inter, sans-serif;
  }
  .container { max-width: 1020px; margin: 0 auto; padding: 32px 20px 72px; }
  .topbar {
    display: flex; align-items: center; justify-content: space-between;
    gap: 16px; flex-wrap: wrap; margin-bottom: 24px;
  }
  .brand { display: flex; align-items: center; gap: 12px; }
  .logo {
    width: 36px; height: 36px; border-radius: 10px;
    background: linear-gradient(135deg, #2f81f7, #7c3aed);
    display: grid; place-items: center; font-weight: 800; font-size: 16px; color: #fff;
    box-shadow: 0 4px 20px rgba(47,129,247,.35);
  }
  .brand h1 { margin: 0; font-size: 20px; font-weight: 700; letter-spacing: -.01em; }
  .brand p { margin: 2px 0 0; font-size: 13px; color: var(--muted); }
  .live-pill {
    display: inline-flex; align-items: center; gap: 7px;
    font-size: 12px; color: var(--muted);
    background: var(--surface); border: 1px solid var(--border);
    padding: 6px 12px; border-radius: 999px;
  }
  .dot {
    width: 8px; height: 8px; border-radius: 50%; background: var(--green);
    box-shadow: 0 0 8px var(--green);
  }
  .notice {
    margin-bottom: 18px; padding: 12px 16px; border-radius: 10px;
    background: rgba(210,153,34,.12); border: 1px solid rgba(210,153,34,.35);
    font-size: 13.5px; color: #f0c969;
  }
  .controls {
    display: flex; gap: 12px; flex-wrap: wrap; align-items: center;
    margin-bottom: 20px;
  }
  .search-box { flex: 1; min-width: 220px; position: relative; }
  .search-box input {
    width: 100%; padding: 11px 38px 11px 14px;
    background: var(--surface); border: 1px solid var(--border); border-radius: 10px;
    color: var(--text); font-size: 14px; outline: none;
  }
  .search-box input:focus { border-color: var(--accent); }
  .search-kbd {
    position: absolute; right: 12px; top: 50%; transform: translateY(-50%);
    font-size: 11px; color: var(--muted); border: 1px solid var(--border);
    padding: 1px 6px; border-radius: 5px; font-family: ui-monospace, monospace;
  }
  .filters { display: flex; gap: 8px; flex-wrap: wrap; }
  .pill {
    cursor: pointer; border: 1px solid var(--border); background: var(--surface);
    color: var(--muted); font-size: 12.5px; font-weight: 600;
    padding: 7px 12px; border-radius: 999px; transition: all .12s ease;
  }
  .pill:hover { color: var(--text); border-color: #364766; }
  .pill.active { background: rgba(88,166,255,.16); color: var(--accent); border-color: var(--accent); }
  .section-head {
    display: flex; align-items: center; justify-content: space-between;
    margin: 22px 0 12px; font-size: 12px; font-weight: 700;
    text-transform: uppercase; letter-spacing: .07em; color: var(--muted);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
    gap: 14px;
  }
  .card {
    background: var(--surface); border: 1px solid var(--border); border-radius: 12px;
    padding: 16px; display: flex; flex-direction: column; gap: 10px;
    transition: border-color .12s ease, background .12s ease, transform .12s ease;
  }
  .card.pinned { border-color: rgba(227,179,65,.45); }
  .card:hover { background: var(--surface-hover); border-color: #354768; transform: translateY(-1px); }
  .card-top { display: flex; align-items: flex-start; justify-content: space-between; gap: 8px; }
  .svc-link {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 15.5px; font-weight: 700; color: var(--accent);
    text-decoration: none; word-break: break-all;
  }
  .svc-link:hover { text-decoration: underline; }
  .badges { display: flex; align-items: center; gap: 6px; flex-shrink: 0; }
  .badge {
    font-size: 11px; font-weight: 700; text-transform: uppercase; letter-spacing: .04em;
    padding: 3px 8px; border-radius: 999px;
    background: #1c283d; color: #9ecbff; border: 1px solid #2b3f61;
  }
  .icon-btn {
    cursor: pointer; background: transparent; border: 1px solid transparent;
    color: var(--muted); font-size: 13px; padding: 2px 6px; border-radius: 6px;
    line-height: 1.2; transition: all .12s ease;
  }
  .icon-btn:hover { color: var(--text); background: #1c2436; border-color: var(--border); }
  .icon-btn.active { color: var(--amber); }
  .title { font-size: 13.5px; color: var(--text); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .meta {
    font-size: 12px; color: var(--muted);
    display: flex; align-items: center; gap: 8px; flex-wrap: wrap;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  }
  .card-actions {
    margin-top: auto; padding-top: 10px; border-top: 1px solid #1b2333;
    display: flex; justify-content: space-between; align-items: center; gap: 8px;
  }
  .alias {
    font-size: 11.5px; color: var(--muted); font-family: ui-monospace, monospace;
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis; min-width: 0;
  }
  .btn-group { display: flex; align-items: center; gap: 6px; flex-shrink: 0; }
  .btn-open {
    display: inline-flex; align-items: center; gap: 4px;
    background: var(--accent-bg); border: 1px solid rgba(88,166,255,.35);
    color: #fff; font-size: 12px; font-weight: 600;
    padding: 5px 11px; border-radius: 7px; text-decoration: none;
    transition: background .12s ease;
  }
  .btn-open:hover { background: var(--accent-bg-hover); }
  .btn-copy {
    cursor: pointer; background: #192233; border: 1px solid var(--border);
    color: var(--text); font-size: 12px; padding: 5px 10px; border-radius: 7px;
  }
  .btn-copy:hover { border-color: var(--accent); color: var(--accent); }
  .secondary-wrap { margin-top: 28px; }
  .secondary-toggle {
    width: 100%; cursor: pointer;
    display: flex; align-items: center; justify-content: space-between;
    padding: 12px 16px; border-radius: 12px;
    background: rgba(17,22,34,.75); border: 1px solid var(--border);
    color: var(--muted); font-size: 13px; font-weight: 600;
    transition: border-color .12s ease, color .12s ease;
  }
  .secondary-toggle:hover { border-color: #354768; color: var(--text); }
  .secondary-body { margin-top: 12px; display: flex; flex-direction: column; gap: 12px; }
  .pool-box {
    background: rgba(17,22,34,.65); border: 1px solid var(--border);
    border-radius: 12px; overflow: hidden;
  }
  .pool-header {
    width: 100%; cursor: pointer; background: transparent; border: none;
    display: flex; align-items: center; justify-content: space-between; gap: 12px;
    padding: 13px 16px; color: var(--text); text-align: left;
  }
  .pool-header:hover { background: rgba(23,31,48,.65); }
  .pool-left { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
  .pool-name { font-family: ui-monospace, monospace; font-weight: 700; font-size: 14px; color: #c9d1d9; }
  .pool-count {
    font-size: 11.5px; color: var(--muted);
    background: #182032; border: 1px solid var(--border);
    padding: 2px 8px; border-radius: 999px;
  }
  .pool-items {
    padding: 0 14px 14px;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(280px, 1fr));
    gap: 10px;
  }
  .empty {
    text-align: center; padding: 56px 24px;
    background: var(--surface); border: 1px dashed var(--border); border-radius: 14px;
    color: var(--muted);
  }
  .empty h2 { margin: 0 0 8px; font-size: 17px; color: var(--text); }
</style>
</head>
<body>
<div class="container">
  <div class="topbar">
    <div class="brand">
      <div class="logo">L</div>
      <div>
        <h1>lanias &middot; LAN Hub</h1>
        <p>Zero-config <code>.local</code> web interfaces across every machine on your network</p>
      </div>
    </div>
    <div class="live-pill">
      <span class="dot"></span>
      <span id="summary">Connecting...</span>
    </div>
  </div>
  {{- if .UnknownHost}}
  <div class="notice">
    No active service matched <strong>{{.UnknownHost}}</strong>. Browse live web apps across your LAN below.
  </div>
  {{- end}}
  <div class="controls">
    <div class="search-box">
      <input id="search" type="search" placeholder="Filter by slug, title, process, port, or machine..." autocomplete="off">
      <span class="search-kbd">/</span>
    </div>
    <div class="filters" id="filters"></div>
  </div>
  <div id="grid" class="grid"></div>
  <div id="empty" class="empty" style="display:none">
    <h2>No primary web apps detected</h2>
    <p>Start any dev server or dashboard (TensorBoard, Jupyter, Vite, Next.js, Streamlit, Gradio...) and it will appear here within 3 seconds.</p>
  </div>
  <div id="secondary" class="secondary-wrap" style="display:none"></div>
</div>
<script>
  let state = {{.InitialJSON}};
  let activeHost = 'all';
  let secondaryExpanded = false;
  const expandedPools = new Set();

  const LS_PINS = 'lanias_pins_v1';
  const LS_MUTED = 'lanias_muted_v1';

  function loadSet(key) {
    try { return new Set(JSON.parse(localStorage.getItem(key) || '[]')); }
    catch (_) { return new Set(); }
  }
  function saveSet(key, set) {
    try { localStorage.setItem(key, JSON.stringify(Array.from(set))); } catch (_) {}
  }

  const pins = loadSet(LS_PINS);
  const muted = loadSet(LS_MUTED);

  const searchEl = document.getElementById('search');
  const filtersEl = document.getElementById('filters');
  const gridEl = document.getElementById('grid');
  const emptyEl = document.getElementById('empty');
  const secondaryEl = document.getElementById('secondary');
  const summaryEl = document.getElementById('summary');

  function esc(s) {
    return String(s || '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  }

  function svcId(s) {
    return s.host_fqdn || (s.primary_fqdn + '@' + s.host_tag);
  }

  function isAutoNumbered(s) {
    const b = s.base_slug || '';
    const e = s.effective_slug || '';
    if (!b || e.length <= b.length || !e.startsWith(b)) return false;
    return /^[0-9]+$/.test(e.slice(b.length));
  }

  // Classify services cleanly into Primary Apps vs Background/Ephemeral Pools
  // (works server-side via s.category === 'pool' AND client-side for mixed-version peers).
  function classify(services) {
    const counts = {};
    for (const s of services) {
      if (s.category === 'pool' || isAutoNumbered(s)) {
        const gk = s.group_key || (s.base_slug + '@' + s.host_tag);
        counts[gk] = (counts[gk] || 0) + 1;
      }
    }

    const primary = [];
    const pools = new Map();
    const hidden = [];

    for (const s of services) {
      const id = svcId(s);
      const gk = s.group_key || (s.base_slug + '@' + s.host_tag);
      const autoPool = s.category === 'pool' || (isAutoNumbered(s) && counts[gk] >= 3);

      if (pins.has(id)) {
        primary.push(s);
      } else if (muted.has(id)) {
        hidden.push(s);
      } else if (autoPool) {
        if (!pools.has(gk)) pools.set(gk, { key: gk, baseSlug: s.base_slug, hostTag: s.host_tag, items: [] });
        pools.get(gk).items.push(s);
      } else {
        primary.push(s);
      }
    }

    primary.sort((a, b) => {
      const pa = pins.has(svcId(a)) ? 0 : 1;
      const pb = pins.has(svcId(b)) ? 0 : 1;
      if (pa !== pb) return pa - pb;
      return (a.primary_fqdn || '').localeCompare(b.primary_fqdn || '');
    });

    return { primary, pools: Array.from(pools.values()), hidden };
  }

  function matchesQuery(s, q) {
    if (!q) return true;
    const hay = [s.primary_fqdn, s.host_fqdn, s.html_title, s.process_name, s.host_tag, s.hostname, String(s.port), s.cwd].join(' ').toLowerCase();
    return hay.includes(q);
  }

  function cardHTML(s, opts) {
    const id = svcId(s);
    const isPinned = pins.has(id);
    const isSecondary = !!(opts && opts.secondary);
    const subtitle = s.html_title ? esc(s.html_title) : esc(s.process_name || 'web app');
    const altAlias = s.primary_fqdn !== s.host_fqdn ? esc(s.host_fqdn) : esc(s.node_ip + ':' + s.port);
    const pinTitle = isPinned ? 'Unpin from top' : (isSecondary ? 'Promote to primary apps' : 'Pin to top');
    const moveAction = isSecondary
      ? '<button class="icon-btn btn-restore" data-id="' + esc(id) + '" title="Move to Primary Apps">&#8593;</button>'
      : '<button class="icon-btn btn-mute" data-id="' + esc(id) + '" title="Move to Background / Secondary">&#8595;</button>';

    return '<div class="card' + (isPinned ? ' pinned' : '') + '">' +
      '<div class="card-top">' +
        '<a class="svc-link" href="' + esc(s.primary_url) + '" target="_blank" rel="noopener">' + esc(s.primary_fqdn) + '</a>' +
        '<div class="badges">' +
          '<button class="icon-btn btn-pin' + (isPinned ? ' active' : '') + '" data-id="' + esc(id) + '" title="' + pinTitle + '">' + (isPinned ? '&#9733;' : '&#9734;') + '</button>' +
          moveAction +
          '<span class="badge">' + esc(s.host_tag) + '</span>' +
        '</div>' +
      '</div>' +
      '<div class="title" title="' + subtitle + '">' + subtitle + '</div>' +
      '<div class="meta">' +
        '<span>' + esc(s.process_name || 'http') + '</span>' +
        '<span>:' + esc(s.port) + '</span>' +
        '<span>' + esc(s.hostname || s.node_ip) + '</span>' +
      '</div>' +
      '<div class="card-actions">' +
        '<span class="alias">' + altAlias + '</span>' +
        '<div class="btn-group">' +
          '<button class="btn-copy" data-url="' + esc(s.primary_url) + '">Copy</button>' +
          '<a class="btn-open" href="' + esc(s.primary_url) + '" target="_blank" rel="noopener">Open &#8599;</a>' +
        '</div>' +
      '</div>' +
    '</div>';
  }

  function renderFilters(allServices) {
    const nodes = state.nodes || [];
    const tags = ['all', ...Array.from(new Set(nodes.map(n => n.host_tag))).sort()];
    if (!tags.includes(activeHost)) activeHost = 'all';
    filtersEl.innerHTML = tags.map(t => {
      const subset = t === 'all' ? allServices : allServices.filter(s => s.host_tag === t);
      const count = classify(subset).primary.length;
      const label = t === 'all' ? 'All (' + count + ')' : t.toUpperCase() + ' (' + count + ')';
      return '<button class="pill ' + (activeHost === t ? 'active' : '') + '" data-host="' + esc(t) + '">' + esc(label) + '</button>';
    }).join('');
    filtersEl.querySelectorAll('.pill').forEach(btn => {
      btn.addEventListener('click', () => {
        activeHost = btn.dataset.host;
        render();
      });
    });
  }

  function bindCardActions(root) {
    root.querySelectorAll('.btn-copy').forEach(btn => {
      btn.addEventListener('click', async () => {
        const url = btn.dataset.url;
        try {
          await navigator.clipboard.writeText(url);
        } catch (_) {
          const ta = document.createElement('textarea');
          ta.value = url;
          document.body.appendChild(ta);
          ta.select();
          document.execCommand('copy');
          document.body.removeChild(ta);
        }
        const orig = btn.textContent;
        btn.textContent = 'Copied!';
        setTimeout(() => { btn.textContent = orig; }, 1200);
      });
    });
    root.querySelectorAll('.btn-pin').forEach(btn => {
      btn.addEventListener('click', () => {
        const id = btn.dataset.id;
        if (pins.has(id)) {
          pins.delete(id);
        } else {
          pins.add(id);
          muted.delete(id);
        }
        saveSet(LS_PINS, pins);
        saveSet(LS_MUTED, muted);
        render();
      });
    });
    root.querySelectorAll('.btn-mute').forEach(btn => {
      btn.addEventListener('click', () => {
        const id = btn.dataset.id;
        pins.delete(id);
        muted.add(id);
        saveSet(LS_PINS, pins);
        saveSet(LS_MUTED, muted);
        render();
      });
    });
    root.querySelectorAll('.btn-restore').forEach(btn => {
      btn.addEventListener('click', () => {
        const id = btn.dataset.id;
        muted.delete(id);
        pins.add(id);
        saveSet(LS_PINS, pins);
        saveSet(LS_MUTED, muted);
        render();
      });
    });
  }

  function render() {
    const nodes = state.nodes || [];
    const allServices = state.services || [];
    const scoped = activeHost === 'all' ? allServices : allServices.filter(s => s.host_tag === activeHost);
    const { primary, pools, hidden } = classify(scoped);

    const poolTotal = pools.reduce((acc, p) => acc + p.items.length, 0);
    const secTotal = poolTotal + hidden.length;
    summaryEl.textContent = primary.length + (primary.length === 1 ? ' app' : ' apps') +
      (secTotal > 0 ? ' \u00b7 ' + secTotal + ' background' : '') +
      ' \u00b7 ' + nodes.length + (nodes.length === 1 ? ' machine' : ' machines');

    renderFilters(allServices);

    const q = (searchEl.value || '').trim().toLowerCase();
    const filteredPrimary = primary.filter(s => matchesQuery(s, q));
    const filteredPools = pools
      .map(p => ({ ...p, items: p.items.filter(s => matchesQuery(s, q)) }))
      .filter(p => p.items.length > 0);
    const filteredHidden = hidden.filter(s => matchesQuery(s, q));

    if (filteredPrimary.length === 0) {
      gridEl.style.display = 'none';
      emptyEl.style.display = (filteredPools.length === 0 && filteredHidden.length === 0) ? 'block' : 'none';
    } else {
      emptyEl.style.display = 'none';
      gridEl.style.display = 'grid';
      gridEl.innerHTML = filteredPrimary.map(s => cardHTML(s, { secondary: false })).join('');
      bindCardActions(gridEl);
    }

    const filteredSecCount = filteredPools.reduce((a, p) => a + p.items.length, 0) + filteredHidden.length;
    if (filteredSecCount === 0) {
      secondaryEl.style.display = 'none';
      secondaryEl.innerHTML = '';
      return;
    }

    const openDrawer = secondaryExpanded || q.length > 0;
    const parts = [];
    if (filteredPools.length > 0) parts.push(filteredPools.length + (filteredPools.length === 1 ? ' ephemeral pool' : ' ephemeral pools'));
    if (filteredHidden.length > 0) parts.push(filteredHidden.length + ' moved');

    let bodyHTML = '';
    if (openDrawer) {
      const poolBlocks = filteredPools.map(p => {
        const isOpen = expandedPools.has(p.key) || q.length > 0;
        return '<div class="pool-box">' +
          '<button class="pool-header" data-pool="' + esc(p.key) + '">' +
            '<div class="pool-left">' +
              '<span class="pool-name">' + esc(p.baseSlug) + '</span>' +
              '<span class="pool-count">' + p.items.length + ' instances</span>' +
              '<span class="badge">' + esc(p.hostTag) + '</span>' +
            '</div>' +
            '<span style="font-size:12px;color:var(--muted)">' + (isOpen ? 'Hide &#9652;' : 'Expand &#9662;') + '</span>' +
          '</button>' +
          (isOpen ? '<div class="pool-items">' + p.items.map(s => cardHTML(s, { secondary: true })).join('') + '</div>' : '') +
        '</div>';
      }).join('');

      const hiddenBlock = filteredHidden.length > 0
        ? '<div class="grid">' + filteredHidden.map(s => cardHTML(s, { secondary: true })).join('') + '</div>'
        : '';

      bodyHTML = '<div class="secondary-body">' + poolBlocks + hiddenBlock + '</div>';
    }

    secondaryEl.style.display = 'block';
    secondaryEl.innerHTML =
      '<button class="secondary-toggle" id="secToggle">' +
        '<span>Background &amp; Ephemeral (' + esc(parts.join(' \u00b7 ')) + ' &mdash; ' + filteredSecCount + ' total)</span>' +
        '<span>' + (openDrawer ? 'Hide &#9652;' : 'Show &#9662;') + '</span>' +
      '</button>' +
      bodyHTML;

    document.getElementById('secToggle').addEventListener('click', () => {
      secondaryExpanded = !secondaryExpanded;
      render();
    });
    secondaryEl.querySelectorAll('.pool-header').forEach(btn => {
      btn.addEventListener('click', () => {
        const k = btn.dataset.pool;
        if (expandedPools.has(k)) expandedPools.delete(k);
        else expandedPools.add(k);
        render();
      });
    });
    bindCardActions(secondaryEl);
  }

  searchEl.addEventListener('input', render);
  window.addEventListener('keydown', (e) => {
    if (e.key === '/' && document.activeElement !== searchEl) {
      e.preventDefault();
      searchEl.focus();
    } else if (e.key === 'Escape' && document.activeElement === searchEl) {
      searchEl.value = '';
      searchEl.blur();
      render();
    }
  });

  async function refresh() {
    try {
      const res = await fetch('/__lanias/api/services', { cache: 'no-store' });
      if (res.ok) {
        state = await res.json();
        render();
      }
    } catch (_) {}
  }

  render();
  setInterval(refresh, 3000);
</script>
</body>
</html>
`))

func (s *Server) serveHubHTML(w http.ResponseWriter, plan peer.ClusterPlan, unknownHost string) {
	payload := struct {
		HubLeaderHostTag string                `json:"hub_leader_host_tag"`
		HubLeaderIP      string                `json:"hub_leader_ip"`
		Nodes            []peer.NodeSummary    `json:"nodes"`
		Services         []peer.DirectoryEntry `json:"services"`
	}{
		HubLeaderHostTag: plan.HubLeaderHostTag,
		HubLeaderIP:      plan.HubLeaderIP,
		Nodes:            plan.Nodes,
		Services:         plan.Directory,
	}
	rawJSON, _ := json.Marshal(payload)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = hubTmpl.Execute(w, struct {
		UnknownHost string
		InitialJSON template.JS
	}{
		UnknownHost: unknownHost,
		InitialJSON: template.JS(rawJSON),
	})
}
