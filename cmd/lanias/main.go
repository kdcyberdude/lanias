package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/kdcyberdude/lanias/internal/config"
	"github.com/kdcyberdude/lanias/internal/daemon"
	"github.com/kdcyberdude/lanias/internal/peer"
	"github.com/kdcyberdude/lanias/internal/service"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "daemon":
		err = runDaemon(args)
	case "ls", "status":
		err = runStatus(args)
	case "service":
		err = runService(args)
	case "version", "-v", "--version":
		fmt.Printf("lanias %s\n", version)
		return
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %q\n\n", cmd)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`lanias %s — Zero-config automatic .local URLs for every web app across your LAN.

Usage:
  lanias <command> [flags]

Commands:
  ls, status          List all active .local URLs across discovered LAN machines
  daemon              Run the lanias daemon in the foreground (used by launchd/systemd)
  service install     Install and start lanias as a system startup daemon
  service uninstall   Stop and remove the lanias system startup daemon
  version             Print the lanias version
  help                Show this help message

Examples:
  lanias ls
  lanias ls --json
  sudo lanias service install
  sudo lanias daemon

Hub Dashboard:
  http://hub.local
`, version)
}

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	cfgPath := fs.String("config", config.DefaultConfigPath, "Path to config.json")
	proxyPort := fs.Int("proxy-port", 0, "Override HTTP reverse proxy port (default 80)")
	peerPort := fs.Int("peer-port", 0, "Override peer sync API port (default 7319)")
	hostTag := fs.String("host-tag", "", "Override short machine host tag (e.g., mac, gpu, srv)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return fmt.Errorf("failed to load config %s: %w", *cfgPath, err)
	}
	if *proxyPort > 0 {
		cfg.ProxyPort = *proxyPort
	}
	if *peerPort > 0 {
		cfg.PeerPort = *peerPort
	}
	if *hostTag != "" {
		cfg.HostTag = *hostTag
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	d := daemon.New(cfg, version, log.New(os.Stdout, "[lanias] ", log.LstdFlags))
	return d.Run(ctx)
}

func runStatus(args []string) error {
	fs := flag.NewFlagSet("ls", flag.ExitOnError)
	cfgPath := fs.String("config", config.DefaultConfigPath, "Path to config.json")
	peerPort := fs.Int("peer-port", 0, "Override daemon peer API port")
	asJSON := fs.Bool("json", false, "Output raw JSON")
	showAll := fs.Bool("all", false, "Include collapsed multi-instance ephemeral pools")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, _ := config.Load(*cfgPath)
	port := cfg.PeerPort
	if *peerPort > 0 {
		port = *peerPort
	}

	client := &http.Client{Timeout: 2 * time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d/__lanias/status", port)
	resp, err := client.Get(url)
	if err != nil {
		fmt.Fprintln(os.Stderr, "lanias daemon is not running on this machine.")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Start it as a boot daemon:")
		fmt.Fprintln(os.Stderr, "  sudo lanias service install")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Or run in the foreground:")
		fmt.Fprintln(os.Stderr, "  sudo lanias daemon")
		os.Exit(1)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("daemon returned HTTP %d", resp.StatusCode)
	}

	var plan peer.ClusterPlan
	if err := json.NewDecoder(resp.Body).Decode(&plan); err != nil {
		return fmt.Errorf("failed to decode daemon status: %w", err)
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(plan)
	}

	hubURL := "http://hub.local"
	if plan.Self.ProxyPort > 0 && plan.Self.ProxyPort != 80 {
		hubURL = fmt.Sprintf("http://hub.local:%d", plan.Self.ProxyPort)
	}

	fmt.Printf("LAN Hub:  %s  (leader: %s / %s, %d %s online)\n\n",
		hubURL,
		plan.HubLeaderHostTag,
		plan.HubLeaderIP,
		len(plan.Nodes),
		plural(len(plan.Nodes), "machine", "machines"),
	)

	if len(plan.Directory) == 0 {
		fmt.Println("No web apps detected yet. Start any dev server or dashboard and run `lanias ls` again.")
		return nil
	}

	var primary []peer.DirectoryEntry
	poolCounts := make(map[string]int)
	var poolOrder []string
	for _, e := range plan.Directory {
		if !*showAll && e.Category == "pool" {
			label := fmt.Sprintf("%s (%s)", e.BaseSlug, e.HostTag)
			if _, ok := poolCounts[label]; !ok {
				poolOrder = append(poolOrder, label)
			}
			poolCounts[label]++
			continue
		}
		primary = append(primary, e)
	}

	if len(primary) > 0 {
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 3, ' ', 0)
		fmt.Fprintln(tw, "URL\tHOST ALIAS\tMACHINE\tTARGET\tAPP")
		for _, e := range primary {
			app := e.HTMLTitle
			if app == "" {
				app = e.ProcessName
			} else if e.ProcessName != "" {
				app = fmt.Sprintf("%s (%s)", app, e.ProcessName)
			}
			if len(app) > 48 {
				app = app[:45] + "..."
			}
			machine := e.HostTag
			if e.IsLocal {
				machine += "*"
			}
			alias := "-"
			if e.HostFQDN != e.PrimaryFQDN {
				alias = "http://" + e.HostFQDN
			}
			target := fmt.Sprintf("%s:%d", e.NodeIP, e.Port)
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.PrimaryURL, alias, machine, target, app)
		}
		_ = tw.Flush()
	}

	if len(poolOrder) > 0 {
		var parts []string
		for _, label := range poolOrder {
			parts = append(parts, fmt.Sprintf("%s: %d instances", label, poolCounts[label]))
		}
		fmt.Printf("\nBackground pools (hidden — run `lanias ls --all` to expand): %s\n", strings.Join(parts, ", "))
	}

	if hasLocal(primary) {
		fmt.Println("\n* local machine")
	}
	return nil
}

func runService(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: lanias service <install|uninstall>")
	}
	switch strings.ToLower(args[0]) {
	case "install":
		fs := flag.NewFlagSet("service install", flag.ExitOnError)
		binPath := fs.String("binary", "", "Path to lanias binary (defaults to current executable)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if err := service.Install(*binPath); err != nil {
			return err
		}
		fmt.Println("lanias daemon installed and started! Visit http://hub.local or run `lanias ls`.")
		return nil
	case "uninstall":
		if err := service.Uninstall(); err != nil {
			return err
		}
		fmt.Println("lanias daemon stopped and removed.")
		return nil
	default:
		return fmt.Errorf("unknown service action %q (expected install or uninstall)", args[0])
	}
}

func plural(n int, singular, pluralWord string) string {
	if n == 1 {
		return singular
	}
	return pluralWord
}

func hasLocal(entries []peer.DirectoryEntry) bool {
	for _, e := range entries {
		if e.IsLocal {
			return true
		}
	}
	return false
}
