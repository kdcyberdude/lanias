package slug

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateBuiltInDictionary(t *testing.T) {
	tests := []struct {
		name string
		in   Input
		want string
	}{
		{"tensorboard", Input{ProcessName: "python3", Cmdline: "python3 /usr/bin/tensorboard --logdir ./runs"}, "tb"},
		{"jupyter-lab", Input{ProcessName: "python3", Cmdline: "jupyter-lab --no-browser --port 8888"}, "jup"},
		{"notebook title", Input{ProcessName: "python", HTMLTitle: "Jupyter Notebook"}, "jup"},
		{"streamlit", Input{ProcessName: "python3", Cmdline: "streamlit run app.py"}, "st"},
		{"gradio", Input{ProcessName: "python", Cmdline: "python demo.py", HTMLTitle: "Gradio"}, "gr"},
		{"grafana", Input{ProcessName: "grafana-server", Cmdline: "/usr/sbin/grafana-server"}, "graf"},
		{"prometheus", Input{ProcessName: "prometheus", Cmdline: "prometheus --config.file=prom.yml"}, "prom"},
		{"mlflow", Input{ProcessName: "gunicorn", Cmdline: "gunicorn mlflow.server:app"}, "mlf"},
		{"comfyui", Input{ProcessName: "python", Cmdline: "python ComfyUI/main.py"}, "comfy"},
		{"open-webui", Input{ProcessName: "uvicorn", Cmdline: "uvicorn open_webui.main:app", HTMLTitle: "Open WebUI"}, "webui"},
		{"storybook", Input{ProcessName: "node", Cmdline: "node node_modules/.bin/storybook dev -p 6006"}, "sb"},
		{"prisma", Input{ProcessName: "node", Cmdline: "node prisma studio"}, "db"},
		{"drizzle", Input{ProcessName: "node", Cmdline: "drizzle-kit studio"}, "db"},
		{"ray dashboard", Input{ProcessName: "python", Cmdline: "python ray/dashboard/dashboard.py"}, "ray"},
		{"ray false positive avoided (array)", Input{ProcessName: "node", Cmdline: "node array.js", CWD: "/proj/array"}, "array"},
		{"ray false positive avoided (xray-viewer)", Input{ProcessName: "node", CWD: "/proj/xray-viewer"}, "viewer"},
		{"wandb", Input{ProcessName: "python", HTMLTitle: "Weights & Biases"}, "wandb"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Generate(tc.in)
			if got != tc.want {
				t.Fatalf("Generate(%+v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestShortenAndNoisyAffixStripping(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"my-billing-app", "billing"},
		{"app-orders-web", "orders"},
		{"metrics-frontend", "metrics"},
		{"admin-dashboard", "admin"},
		{"checkout-ui", "checkout"},
		{"auth-server", "auth"},
		{"payments-dev", "payments"},
		{"analytics-portal", "portal"},
		{"supercalifragilistic", "supercal"},
		{"ml-ops", "ml-ops"},
		{"My_Cool_API_App", "cool-api"},
	}

	for _, tc := range tests {
		t.Run(tc.raw, func(t *testing.T) {
			got := Shorten(tc.raw, 8)
			if got != tc.want {
				t.Fatalf("Shorten(%q, 8) = %q, want %q", tc.raw, got, tc.want)
			}
			if len(got) < 2 || len(got) > 8 {
				t.Fatalf("Shorten(%q, 8) = %q has length %d outside [2,8]", tc.raw, got, len(got))
			}
		})
	}
}

func TestGenerateFromPackageJSONAndDirs(t *testing.T) {
	tmp := t.TempDir()
	pkgDir := filepath.Join(tmp, "web")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"@acme/my-analytics-dashboard"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	got := Generate(Input{
		ProcessName: "node",
		Cmdline:     "node next dev",
		CWD:         pkgDir,
	})
	if got != "analytic" {
		t.Fatalf("expected package.json derived slug 'analytic', got %q", got)
	}

	// Generic leaf dir falls back to parent dir name
	gotParent := Generate(Input{
		ProcessName: "uvicorn",
		Cmdline:     "uvicorn main:app",
		CWD:         "/home/kd/projects/finance/frontend",
	})
	if gotParent != "finance" {
		t.Fatalf("expected parent dir slug 'finance', got %q", gotParent)
	}

	// Fallback to HTML title when CWD is generic or bare $HOME
	gotTitle := Generate(Input{
		ProcessName: "python3",
		CWD:         "/tmp",
		HTMLTitle:   "Invoice Tracker - Home",
	})
	if gotTitle != "tracker" && gotTitle != "invoice" {
		t.Fatalf("unexpected title slug: %q", gotTitle)
	}

	gotHome := Generate(Input{
		ProcessName: "opencode",
		CWD:         "/Users/kd",
		HTMLTitle:   "OpenCode",
	})
	if gotHome != "opencode" {
		t.Fatalf("expected bare $HOME CWD to fall through to title/process 'opencode', got %q", gotHome)
	}
}

func TestHostTag(t *testing.T) {
	tests := []struct {
		hostname string
		want     string
	}{
		{"MacBook-Pro.local", "mac"},
		{"kds-imac", "mac"},
		{"ubuntu-server", "srv"},
		{"linux-gpu-01", "gpu"},
		{"dgx-station", "gpu"},
		{"raspberrypi.local", "pi"},
		{"synology-nas", "nas"},
		{"workstation-01", "work"},
	}
	for _, tc := range tests {
		if got := HostTag(tc.hostname); got != tc.want {
			t.Errorf("HostTag(%q) = %q, want %q", tc.hostname, got, tc.want)
		}
	}
}

func TestExtractLogdir(t *testing.T) {
	cases := []struct {
		cmd  string
		want string
	}{
		{"tensorboard --logdir /runs/exp1 --port 6006", "/runs/exp1"},
		{"tensorboard --logdir=/data/tb/akshar", "/data/tb/akshar"},
		{`tensorboard --logdir "/var/logs/my run"`, "/var/logs/my run"},
		{"tensorboard --logdir_spec=baseline:/runs/b,new:/runs/n", "baseline"},
	}
	for _, tc := range cases {
		if got := ExtractLogdir(tc.cmd); got != tc.want {
			t.Errorf("ExtractLogdir(%q) = %q, want %q", tc.cmd, got, tc.want)
		}
	}
}
