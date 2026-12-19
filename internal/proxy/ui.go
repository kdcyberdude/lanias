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
    --green: #3fb950;
    --amber: #d29922;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    min-height: 100vh;
    background: radial-gradient(ellipse at top, #121c30 0%, var(--bg) 55%);
    color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Inter, sans-serif;
  }
  .container { max-width: 980px; margin: 0 auto; padding: 32px 20px 64px; }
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
  .search-box {
    flex: 1; min-width: 220px; position: relative;
  }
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
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(290px, 1fr));
    gap: 14px;
  }
  .card {
    background: var(--surface); border: 1px solid var(--border); border-radius: 12px;
    padding: 16px; display: flex; flex-direction: column; gap: 10px;
    transition: border-color .12s ease, background .12s ease, transform .12s ease;
  }
  .card:hover { background: var(--surface-hover); border-color: #354768; transform: translateY(-1px); }
  .card-top { display: flex; align-items: flex-start; justify-content: space-between; gap: 10px; }
  .svc-link {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 15.5px; font-weight: 700; color: var(--accent);
    text-decoration: none; word-break: break-all;
  }
  .svc-link:hover { text-decoration: underline; }
  .badge {
    font-size: 11px; font-weight: 700; text-transform: uppercase; letter-spacing: .04em;
    padding: 3px 8px; border-radius: 999px; flex-shrink: 0;
    background: #1c283d; color: #9ecbff; border: 1px solid #2b3f61;
  }
  .title { font-size: 13.5px; color: var(--text); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .meta {
    font-size: 12px; color: var(--muted);
    display: flex; align-items: center; gap: 8px; flex-wrap: wrap;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  }
  .card-actions {
    margin-top: auto; padding-top: 6px; border-top: 1px solid #1b2333;
    display: flex; justify-content: space-between; align-items: center; gap: 8px;
  }
  .alias { font-size: 11.5px; color: var(--muted); font-family: ui-monospace, monospace; }
  .btn-copy {
    cursor: pointer; background: #192233; border: 1px solid var(--border);
    color: var(--text); font-size: 12px; padding: 5px 10px; border-radius: 7px;
  }
  .btn-copy:hover { border-color: var(--accent); color: var(--accent); }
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
        <p>Zero-config <code>.local</code> directory across every machine on your network</p>
      </div>
    </div>
    <div class="live-pill">
      <span class="dot"></span>
      <span id="summary">Connecting...</span>
    </div>
  </div>
  {{- if .UnknownHost}}
  <div class="notice">
    No active service matched <strong>{{.UnknownHost}}</strong>. Browse live services across your LAN below.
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
    <h2>No web apps detected yet</h2>
    <p>Start any dev server or dashboard (TensorBoard, Jupyter, Vite, Next.js, Streamlit, Gradio...) and it will appear here within 3 seconds.</p>
  </div>
</div>
<script>
  let state = {{.InitialJSON}};
  let activeHost = 'all';

  const searchEl = document.getElementById('search');
  const filtersEl = document.getElementById('filters');
  const gridEl = document.getElementById('grid');
  const emptyEl = document.getElementById('empty');
  const summaryEl = document.getElementById('summary');

  function esc(s) {
    return String(s || '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  }

  function renderFilters() {
    const nodes = state.nodes || [];
    const tags = ['all', ...Array.from(new Set(nodes.map(n => n.host_tag))).sort()];
    if (!tags.includes(activeHost)) activeHost = 'all';
    filtersEl.innerHTML = tags.map(t => {
      const count = t === 'all'
        ? (state.services || []).length
        : (state.services || []).filter(s => s.host_tag === t).length;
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

  function render() {
    const nodes = state.nodes || [];
    const services = state.services || [];
    summaryEl.textContent = services.length + (services.length === 1 ? ' app' : ' apps') +
      ' \u00b7 ' + nodes.length + (nodes.length === 1 ? ' machine' : ' machines');

    renderFilters();

    const q = (searchEl.value || '').trim().toLowerCase();
    const filtered = services.filter(s => {
      if (activeHost !== 'all' && s.host_tag !== activeHost) return false;
      if (!q) return true;
      const hay = [s.primary_fqdn, s.host_fqdn, s.html_title, s.process_name, s.host_tag, s.hostname, String(s.port), s.cwd].join(' ').toLowerCase();
      return hay.includes(q);
    });

    if (filtered.length === 0) {
      gridEl.style.display = 'none';
      emptyEl.style.display = 'block';
      return;
    }
    emptyEl.style.display = 'none';
    gridEl.style.display = 'grid';

    gridEl.innerHTML = filtered.map(s => {
      const subtitle = s.html_title ? esc(s.html_title) : esc(s.process_name || 'http service');
      const altAlias = s.primary_fqdn !== s.host_fqdn ? esc(s.host_fqdn) : esc(s.node_ip + ':' + s.port);
      return '<div class="card">' +
        '<div class="card-top">' +
          '<a class="svc-link" href="' + esc(s.primary_url) + '" target="_blank" rel="noopener">' + esc(s.primary_fqdn) + '</a>' +
          '<span class="badge">' + esc(s.host_tag) + '</span>' +
        '</div>' +
        '<div class="title" title="' + subtitle + '">' + subtitle + '</div>' +
        '<div class="meta">' +
          '<span>' + esc(s.process_name || 'http') + '</span>' +
          '<span>:' + esc(s.port) + '</span>' +
          '<span>' + esc(s.hostname || s.node_ip) + '</span>' +
        '</div>' +
        '<div class="card-actions">' +
          '<span class="alias">' + altAlias + '</span>' +
          '<button class="btn-copy" data-url="' + esc(s.primary_url) + '">Copy URL</button>' +
        '</div>' +
      '</div>';
    }).join('');

    gridEl.querySelectorAll('.btn-copy').forEach(btn => {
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
