# lanias

> **Zero-config automatic `.local` URLs for every web app and dashboard running across your LAN—even localhost-only ones.**

`lanias` is a lightweight, single-binary Go daemon for macOS and Linux that watches your local web servers and automatically publishes ultra-short, human-typable `.local` hostnames (`http://tb.local`, `http://jup.local`, `http://portal.local`, `http://hub.local`) on port `80` across your entire LAN/Wi-Fi.

Start TensorBoard, Jupyter, Streamlit, Gradio, Vite, Next.js, or any `127.0.0.1:<random-port>` app on your MacBook or Linux GPU server—and open it immediately from your laptop, phone, or tablet without typing IP addresses, ports, or SSH tunnels.

---

## One-Click Install

Install on each macOS or Linux machine on your LAN:

```bash
curl -fsSL https://raw.githubusercontent.com/kdcyberdude/lanias/main/install.sh | bash
```

That's it. The installer detects your OS/architecture, installs mDNS dependencies on Linux (`avahi-daemon`, `avahi-utils`, `libnss-mdns`) if needed, installs `/usr/local/bin/lanias`, and registers a boot daemon (`launchd` on macOS, `systemd` on Linux).

Then open **`http://hub.local`** from any device on your network or run `lanias ls`.

---

## Why `lanias`?

- **Zero per-project setup** — No config files, no Caddy/Nginx rules, no `/etc/hosts` edits, no `--host 0.0.0.0` flags.
- **Bridges `127.0.0.1`-only apps safely to your LAN** — Rewrites `Host` and `Origin` headers to `localhost:<port>` so Vite, Next.js, Webpack, Django, and Jupyter never reject requests with `Invalid Host header`.
- **Full multi-page app & realtime support** — Root `/` belongs cleanly to each app; rewrites `Location` redirects and `Set-Cookie` localhost domains; natively tunnels **WebSockets** and **Server-Sent Events (SSE)** with zero buffering.
- **Zero log spam & websites-only filtering** — Performs **one** fast HTTP `GET /` probe (450ms timeout) per newly seen `(PID, Port)` pair, surfacing only browser-accessible HTML web interfaces (and web login/Basic-Auth redirects) while automatically ignoring raw JSON/404 APIs, worker RPC sockets, browser DevTools ports, VPN daemons, and IDE sidecars.
- **Automatic multi-machine sync & collision handling** — Machines auto-discover each other over `_lanias._tcp`, elect a deterministic leader for `http://hub.local`, and never fight over mDNS names.
- **Strict two-label `.local` compliance** — Always publishes `<slug>.local` or `<slug>-<host>.local` (never three-label names), ensuring compatibility with Linux `nss-mdns` (`mdns4_minimal`), macOS, iOS, Android, and Windows.
- **Single static binary, zero external Go dependencies** — Pure Go standard library.

---

## Architecture

```mermaid
flowchart LR
    subgraph Mac["MacBook Pro (tag: mac, 192.168.1.10)"]
        M1["App on 127.0.0.1:6006 (TensorBoard)"]
        M2["App on 127.0.0.1:3000 (Next.js)"]
        MD["lanias daemon (:80 proxy, :7319 peer API)"]
        MB["macOS Bonjour (dns-sd)"]
        M1 --> MD
        M2 --> MD
        MD --> MB
    end

    subgraph Linux["Linux GPU Server (tag: gpu, 192.168.1.20)"]
        L1["App on 127.0.0.1:6006 (TensorBoard)"]
        L2["App on 127.0.0.1:8888 (JupyterLab)"]
        LD["lanias daemon (:80 proxy, :7319 peer API)"]
        LA["Avahi / Pure-Go mDNS"]
        L1 --> LD
        L2 --> LD
        LD --> LA
    end

    MD <-->|"Peer Sync (_lanias._tcp + :7319)"| LD

    Client["Browser / Phone / Tablet on LAN"]
    Client -->|"http://hub.local (leader: mac)"| MD
    Client -->|"http://tb.local (disambiguator)"| MD
    Client -->|"http://tb-gpu.local / http://jup.local"| LD
    Client -->|"http://portal.local"| MD
```

---

## Real-World Examples

### 1. Single-App Magic (Zero Collisions)
You start JupyterLab on your Linux GPU server (`127.0.0.1:8888`) and a Next.js project in `~/code/analytics-portal` on your MacBook (`127.0.0.1:3000`):

- Open **`http://jup.local`** (or `http://jup-gpu.local`) -> routes straight to JupyterLab on the GPU box.
- Open **`http://portal.local`** (or `http://portal-mac.local`) -> routes straight to your Next.js app on your MacBook, including `/api/...`, redirects, cookies, and HMR WebSockets.

### 2. Dual TensorBoards Across Two Machines (Cross-Machine Collision)
You run TensorBoard on **both** your MacBook (`192.168.1.10`) and your Linux GPU server (`192.168.1.20`):

- **`http://tb-mac.local`** -> directly opens MacBook's TensorBoard.
- **`http://tb-gpu.local`** -> directly opens GPU server's TensorBoard.
- **`http://tb.local`** -> published exclusively by the deterministic leader (lowest IP) and serves an instant dark-mode disambiguation screen with clickable cards and **`1` / `2`** keyboard shortcuts!

### 3. Two TensorBoards on One Machine (Same-Machine Collision)
You start two TensorBoards on the same GPU box:
```bash
tensorboard --logdir /runs/run1 --port 6006
tensorboard --logdir /runs/akshar --port 6007
```
`lanias` inspects `--logdir` automatically and publishes:
- **`http://tb-run1.local`** (`http://tb-run1-gpu.local`)
- **`http://tb-akshar.local`** (`http://tb-akshar-gpu.local`)
- **`http://tb.local`** -> quick chooser listing both runs.

If two instances have no distinguishing `--logdir` or working directory, `lanias` falls back cleanly to `tb1-gpu.local` and `tb2-gpu.local`.

### 4. Unified Live LAN Hub (`http://hub.local`)
Open **`http://hub.local`** from any browser on your LAN for a live-updating dark-mode directory of every web app running on every machine, complete with:
- One-click **`Open ↗`** and **`Copy`** buttons on every card
- Instant search (`/`), machine filter pills, and target port info
- **Automatic Ephemeral Pool Segregation:** Whenever 3+ anonymous replica web apps spin up on a machine (e.g., parallel RL/benchmark environments or worker swarms), `lanias` automatically collapses them into a single expandable **Background & Ephemeral** group so your primary apps stay uncluttered
- **1-Click Pin (`★`) & Move to Background (`↓`)** controls on every card to customize your hub layout for any app

---

## Built-In Auto-Slug Dictionary

| Tool / Framework | Auto-Slug | Example URL |
|---|---|---|
| TensorBoard | `tb` | `http://tb.local` |
| Jupyter / JupyterLab / Notebook | `jup` | `http://jup.local` |
| Streamlit | `st` | `http://st.local` |
| Gradio | `gr` | `http://gr.local` |
| Grafana | `graf` | `http://graf.local` |
| Prometheus | `prom` | `http://prom.local` |
| MLflow | `mlf` | `http://mlf.local` |
| ComfyUI | `comfy` | `http://comfy.local` |
| Open WebUI | `webui` | `http://webui.local` |
| Storybook | `sb` | `http://sb.local` |
| Prisma / Drizzle Studio | `db` | `http://db.local` |
| Ray Dashboard | `ray` | `http://ray.local` |
| Weights & Biases (`wandb`) | `wandb` | `http://wandb.local` |

For custom apps (`node`, `next`, `vite`, `bun`, `uvicorn`, `gunicorn`, `python`, `go`, `cargo`, `ruby`, `php`), `lanias` derives a clean 2–8 character slug from:
1. `package.json` `"name"` in CWD
2. `--logdir` / script folder name
3. CWD directory basename
4. HTML `<title>`

Noisy affixes (`my-`, `app-`, `-app`, `-web`, `-frontend`, `-ui`, `-dashboard`, `-server`, `-dev`) are stripped automatically.

---

## CLI Reference

```bash
lanias ls                    # Table of primary .local web apps (summarizes ephemeral pools)
lanias ls --all              # Expand all ephemeral/replica pool instances too
lanias ls --json             # Raw JSON cluster snapshot
lanias status                # Alias for `lanias ls`
sudo lanias daemon           # Run daemon in foreground (supports --proxy-port, --host-tag, --config)
sudo lanias service install  # Install & start launchd (macOS) / systemd (Linux) daemon
sudo lanias service uninstall # Stop & remove startup daemon
lanias version               # Show binary version
```

---

## Optional Configuration

`lanias` works with zero configuration, but you can customize machine tags, custom port aliases, or ignored ports in `/etc/lanias/config.json`:

```json
{
  "host_tag": "gpu",
  "ignore_ports": [9091],
  "ignore_processes": ["custom-agent"],
  "include_all_http": false,
  "port_aliases": {
    "8080": "api"
  }
}
```

Restart the service after editing:
- **macOS:** `sudo launchctl kickstart -k system/com.lanias.daemon`
- **Linux:** `sudo systemctl restart lanias`

---

## Troubleshooting

- **Port 80 already in use?**
  Check what owns port 80 (`sudo lsof -iTCP:80 -sTCP:LISTEN` on macOS or `sudo ss -tlnp 'sport = :80'` on Linux). Stop conflicting Nginx/Apache/Caddy instances or set `"proxy_port"` in `/etc/lanias/config.json`.
- **`.local` URLs not resolving on Linux?**
  Ensure `avahi-daemon` is running (`systemctl status avahi-daemon`) and `/etc/nsswitch.conf` contains `mdns4_minimal [NOTFOUND=return]` on the `hosts:` line.
- **UFW firewall blocking LAN clients?**
  Allow mDNS and `lanias`:
  ```bash
  sudo ufw allow 5353/udp && sudo ufw allow 80/tcp && sudo ufw allow 7319/tcp
  ```
- **Viewing daemon logs:**
  - **macOS:** `tail -f /var/log/lanias.log`
  - **Linux:** `journalctl -u lanias -f`

---

## Uninstall

Remove the daemon and binary in one line:

```bash
curl -fsSL https://raw.githubusercontent.com/kdcyberdude/lanias/main/uninstall.sh | bash
```

Pass `--purge` to also remove `/etc/lanias` and `/var/log/lanias.log`.

---

## License

[MIT](LICENSE)
