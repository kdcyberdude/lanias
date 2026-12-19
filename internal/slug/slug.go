package slug

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Input holds metadata extracted from a discovered web process.
type Input struct {
	ProcessName string
	Cmdline     string
	CWD         string
	HTMLTitle   string
	Port        int
	// PackageName can be pre-populated in tests; if empty and CWD is set,
	// package.json in CWD is read automatically.
	PackageName string
}

type dictRule struct {
	slug     string
	keywords []string
	// requiresAny, if non-empty, requires at least one of these tokens in addition
	// to a keyword match (used to prevent false positives on short words like "ray").
	requiresAny []string
}

var builtInDict = []dictRule{
	{slug: "tb", keywords: []string{"tensorboard"}},
	{slug: "jup", keywords: []string{"jupyter", "jupyter-lab", "jupyterlab", "jupyter-notebook", "notebook"}},
	{slug: "st", keywords: []string{"streamlit"}},
	{slug: "gr", keywords: []string{"gradio"}},
	{slug: "graf", keywords: []string{"grafana"}},
	{slug: "prom", keywords: []string{"prometheus"}},
	{slug: "mlf", keywords: []string{"mlflow"}},
	{slug: "comfy", keywords: []string{"comfyui", "comfy-ui"}},
	{slug: "webui", keywords: []string{"open-webui", "openwebui", "open webui"}},
	{slug: "sb", keywords: []string{"storybook"}},
	{slug: "db", keywords: []string{"prisma", "drizzle"}},
	{slug: "ray", keywords: []string{"ray"}, requiresAny: []string{"dashboard", "ray/dashboard", "ray_dashboard"}},
	{slug: "wandb", keywords: []string{"wandb", "weights & biases", "weights and biases"}},
}

var noisyPrefixes = []string{
	"my-",
	"app-",
	"the-",
	"dev-",
	"web-",
}

var noisySuffixes = []string{
	"-dashboard",
	"-frontend",
	"-backend",
	"-server",
	"-client",
	"-app",
	"-web",
	"-ui",
	"-dev",
}

var genericDirs = map[string]bool{
	"":          true,
	"/":         true,
	".":         true,
	"src":       true,
	"app":       true,
	"web":       true,
	"ui":        true,
	"frontend":  true,
	"backend":   true,
	"client":    true,
	"server":    true,
	"dist":      true,
	"build":     true,
	"public":    true,
	"www":       true,
	"html":      true,
	"dashboard": true,
	"home":      true,
	"users":     true,
	"root":      true,
	"tmp":       true,
	"var":       true,
	"opt":       true,
	"workspace": true,
	"projects":  true,
	"proj":      true,
	"code":      true,
	"dev":       true,
}

var genericProcesses = map[string]bool{
	"node":      true,
	"nodejs":    true,
	"next":      true,
	"vite":      true,
	"bun":       true,
	"deno":      true,
	"npm":       true,
	"pnpm":      true,
	"yarn":      true,
	"python":    true,
	"python3":   true,
	"uvicorn":   true,
	"gunicorn":  true,
	"hypercorn": true,
	"flask":     true,
	"fastapi":   true,
	"go":        true,
	"cargo":     true,
	"ruby":      true,
	"puma":      true,
	"rails":     true,
	"php":       true,
	"java":      true,
	"dotnet":    true,
	"beam.smp":  true,
	"elixir":    true,
	"sh":        true,
	"bash":      true,
	"zsh":       true,
	"env":       true,
	"main":      true,
	"server":    true,
	"app":       true,
}

var (
	nonAlphaNumRe = regexp.MustCompile(`[^a-z0-9]+`)
	versionPartRe = regexp.MustCompile(`^v[0-9]+$`)
)

// Generate derives an ultra-short (2-8 char) human-typable slug for a service.
func Generate(in Input) string {
	if s, ok := matchBuiltIn(in); ok {
		return s
	}

	// 1. package.json "name" in CWD
	pkgName := strings.TrimSpace(in.PackageName)
	if pkgName == "" && in.CWD != "" {
		pkgName = readPackageJSONName(in.CWD)
	}
	if pkgName != "" {
		if idx := strings.LastIndex(pkgName, "/"); idx >= 0 {
			// Strip npm scope like @org/name
			pkgName = pkgName[idx+1:]
		}
		if s := Shorten(pkgName, 8); s != "" {
			return s
		}
	}

	// 2. --logdir or script folder name
	if dir := ExtractLogdir(in.Cmdline); dir != "" {
		if base := meaningfulDirBase(dir); base != "" {
			if s := Shorten(base, 8); s != "" {
				return s
			}
		}
	}
	if dir := ExtractScriptDir(in.Cmdline); dir != "" {
		if base := meaningfulDirBase(dir); base != "" {
			if s := Shorten(base, 8); s != "" {
				return s
			}
		}
	}

	// 3. CWD directory basename
	if in.CWD != "" {
		if base := meaningfulDirBase(in.CWD); base != "" {
			if s := Shorten(base, 8); s != "" {
				return s
			}
		}
	}

	// 4. HTML <title>
	if title := cleanHTMLTitle(in.HTMLTitle); title != "" {
		if s := Shorten(title, 8); s != "" {
			return s
		}
	}

	// 5. Non-generic process name
	proc := strings.ToLower(filepath.Base(strings.TrimSpace(in.ProcessName)))
	if proc != "" && !isGenericProcess(proc) {
		if s := Shorten(proc, 8); s != "" {
			return s
		}
	}

	return "app"
}

// Differentiator extracts a short meaningful qualifier (such as a --logdir folder
// or project directory) used to distinguish same-machine colliding instances.
func Differentiator(in Input) string {
	// Priority 1: --logdir basename (crucial for multiple TensorBoard/MLflow runs)
	if dir := ExtractLogdir(in.Cmdline); dir != "" {
		base := lastPathSegment(dir)
		if s := Shorten(base, 8); s != "" {
			return s
		}
	}

	// Priority 2: explicit script parent directory
	if dir := ExtractScriptDir(in.Cmdline); dir != "" {
		if base := meaningfulDirBase(dir); base != "" {
			if s := Shorten(base, 8); s != "" {
				return s
			}
		}
	}

	// Priority 3: package.json name or CWD basename
	pkgName := strings.TrimSpace(in.PackageName)
	if pkgName == "" && in.CWD != "" {
		pkgName = readPackageJSONName(in.CWD)
	}
	if pkgName != "" {
		if idx := strings.LastIndex(pkgName, "/"); idx >= 0 {
			pkgName = pkgName[idx+1:]
		}
		if s := Shorten(pkgName, 8); s != "" {
			return s
		}
	}
	if in.CWD != "" {
		if base := meaningfulDirBase(in.CWD); base != "" {
			if s := Shorten(base, 8); s != "" {
				return s
			}
		}
	}

	// Priority 4: HTML title (skip if it's just the generic tool name)
	if title := cleanHTMLTitle(in.HTMLTitle); title != "" {
		if s := Shorten(title, 8); s != "" {
			return s
		}
	}

	return ""
}

// Shorten normalizes a raw name to lowercase [a-z0-9-], strips noisy affixes,
// and shortens cleanly to at most maxLen characters (minimum 2).
func Shorten(raw string, maxLen int) string {
	if maxLen < 2 {
		maxLen = 8
	}
	s := Normalize(raw)
	if s == "" {
		return ""
	}

	// Iteratively strip noisy prefixes & suffixes while keeping non-empty core.
	for changed := true; changed; {
		changed = false
		for _, p := range noisyPrefixes {
			if strings.HasPrefix(s, p) && len(s) > len(p) {
				cand := strings.TrimPrefix(s, p)
				cand = strings.Trim(cand, "-")
				if len(cand) >= 2 {
					s = cand
					changed = true
				}
			}
		}
		for _, suf := range noisySuffixes {
			if strings.HasSuffix(s, suf) && len(s) > len(suf) {
				cand := strings.TrimSuffix(s, suf)
				cand = strings.Trim(cand, "-")
				if len(cand) >= 2 {
					s = cand
					changed = true
				}
			}
		}
	}

	if len(s) <= maxLen {
		if len(s) < 2 {
			return ""
		}
		return s
	}

	parts := splitNonEmpty(s, "-")
	if len(parts) == 1 {
		out := strings.TrimRight(parts[0][:maxLen], "-")
		if len(out) < 2 {
			return ""
		}
		return out
	}

	// Multiple hyphenated parts:
	// 1. Check if first two parts fit together.
	if len(parts) >= 2 {
		joined := parts[0] + "-" + parts[1]
		if len(joined) <= maxLen && len(joined) >= 2 {
			return joined
		}
	}

	// 2. Prefer a clean distinctive last token (e.g., analytics-portal -> portal)
	//    if it is 3..maxLen chars and not just a version tag like "v2".
	last := parts[len(parts)-1]
	if len(last) >= 3 && len(last) <= maxLen && !versionPartRe.MatchString(last) {
		return last
	}

	// 3. Otherwise prefer the first token if it is 3..maxLen chars.
	first := parts[0]
	if len(first) >= 3 && len(first) <= maxLen {
		return first
	}

	// 4. Otherwise pick the longest token that fits in 3..maxLen.
	best := ""
	for _, p := range parts {
		if len(p) >= 3 && len(p) <= maxLen && len(p) > len(best) {
			best = p
		}
	}
	if best != "" {
		return best
	}

	// 5. Fallback: truncate first token to maxLen.
	if len(first) > maxLen {
		return strings.TrimRight(first[:maxLen], "-")
	}
	out := strings.TrimRight(s[:maxLen], "-")
	if len(out) < 2 {
		return ""
	}
	return out
}

// Normalize converts s to a DNS-safe lowercase label fragment ([a-z0-9-]).
func Normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = nonAlphaNumRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	return s
}

// HostTag derives a short 2-4 char machine tag from a hostname.
func HostTag(hostname string) string {
	h := strings.TrimSpace(strings.ToLower(hostname))
	if idx := strings.IndexByte(h, '.'); idx >= 0 {
		h = h[:idx]
	}
	if h == "" {
		return "box"
	}

	switch {
	case strings.Contains(h, "gpu") || strings.Contains(h, "cuda") ||
		strings.Contains(h, "dgx") || strings.Contains(h, "h100") ||
		strings.Contains(h, "a100") || strings.Contains(h, "rtx"):
		return "gpu"
	case strings.Contains(h, "macbook") || strings.Contains(h, "imac") ||
		strings.Contains(h, "mac-mini") || strings.Contains(h, "macmini") ||
		strings.Contains(h, "mac-studio") || strings.Contains(h, "macpro") ||
		strings.HasPrefix(h, "mac"):
		return "mac"
	case strings.Contains(h, "raspi") || strings.Contains(h, "raspberry") ||
		h == "pi" || strings.HasPrefix(h, "pi-") || strings.HasSuffix(h, "-pi"):
		return "pi"
	case strings.Contains(h, "nas") || strings.Contains(h, "synology") ||
		strings.Contains(h, "truenas"):
		return "nas"
	case strings.Contains(h, "server") || strings.Contains(h, "srv") ||
		strings.Contains(h, "ubuntu") || strings.Contains(h, "debian") ||
		strings.Contains(h, "fedora") || strings.Contains(h, "centos") ||
		strings.Contains(h, "linux") || strings.Contains(h, "arch"):
		return "srv"
	}

	// Sanitize to alphanumeric and take up to 4 chars.
	var b strings.Builder
	for _, r := range h {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() == 4 {
				break
			}
		}
	}
	tag := b.String()
	if len(tag) < 2 {
		return "box"
	}
	return tag
}

// ExtractLogdir parses --logdir / --logdir_spec / --backend-store-uri paths from cmdline.
func ExtractLogdir(cmdline string) string {
	args := splitShellArgs(cmdline)
	flags := []string{"--logdir", "-logdir", "--logdir_spec", "--log-dir"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		for _, fl := range flags {
			if arg == fl && i+1 < len(args) {
				return cleanLogdirValue(args[i+1])
			}
			if strings.HasPrefix(arg, fl+"=") {
				return cleanLogdirValue(strings.TrimPrefix(arg, fl+"="))
			}
		}
	}
	return ""
}

func cleanLogdirValue(val string) string {
	val = strings.Trim(val, `"'`)
	// Handle logdir_spec like "exp1:/path/to/logs,exp2:/other"
	if comma := strings.IndexByte(val, ','); comma >= 0 {
		val = val[:comma]
	}
	if colon := strings.IndexByte(val, ':'); colon > 1 && !strings.Contains(val[:colon], "/") {
		// Named spec: prefer the explicit name!
		return val[:colon]
	}
	return val
}

// ExtractScriptDir extracts the containing directory of a script argument (e.g. python /proj/billing/app.py).
func ExtractScriptDir(cmdline string) string {
	args := splitShellArgs(cmdline)
	for i, arg := range args {
		if i == 0 {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		lower := strings.ToLower(arg)
		if strings.HasSuffix(lower, ".py") || strings.HasSuffix(lower, ".js") ||
			strings.HasSuffix(lower, ".ts") || strings.HasSuffix(lower, ".mjs") ||
			strings.HasSuffix(lower, ".rb") || strings.HasSuffix(lower, ".php") {
			dir := filepath.Dir(arg)
			if dir != "." && dir != "/" && dir != "" {
				return dir
			}
			// If just "billing.py", use script stem if not generic
			stem := strings.TrimSuffix(filepath.Base(arg), filepath.Ext(arg))
			stemLower := strings.ToLower(stem)
			if stem != "" && !genericProcesses[stemLower] && !genericDirs[stemLower] &&
				stemLower != "index" && stemLower != "manage" && stemLower != "run" {
				return stem
			}
		}
	}
	return ""
}

func matchBuiltIn(in Input) (string, bool) {
	haystack := strings.ToLower(strings.Join([]string{in.ProcessName, in.Cmdline, in.HTMLTitle}, " "))
	for _, rule := range builtInDict {
		matched := false
		for _, kw := range rule.keywords {
			if containsToken(haystack, kw) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if len(rule.requiresAny) > 0 {
			ok := false
			for _, req := range rule.requiresAny {
				if containsToken(haystack, req) {
					ok = true
					break
				}
			}
			if !ok {
				continue
			}
		}
		return rule.slug, true
	}
	return "", false
}

// containsToken checks if kw appears in s bounded by non-alphanumeric characters
// (so "ray" matches "ray dashboard" or "/bin/ray" but not "array" or "tray").
func containsToken(s, kw string) bool {
	if kw == "" || len(s) < len(kw) {
		return false
	}
	start := 0
	for {
		idx := strings.Index(s[start:], kw)
		if idx < 0 {
			return false
		}
		pos := start + idx
		beforeOK := pos == 0 || !isAlphaNum(s[pos-1])
		afterPos := pos + len(kw)
		afterOK := afterPos == len(s) || !isAlphaNum(s[afterPos])
		if beforeOK && afterOK {
			return true
		}
		start = pos + 1
	}
}

func isAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func readPackageJSONName(cwd string) string {
	data, err := os.ReadFile(filepath.Join(cwd, "package.json"))
	if err != nil {
		return ""
	}
	var pkg struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return ""
	}
	return strings.TrimSpace(pkg.Name)
}

func isGenericProcess(proc string) bool {
	if genericProcesses[proc] {
		return true
	}
	if strings.HasPrefix(proc, "python3.") || strings.HasPrefix(proc, "python2.") {
		return true
	}
	return false
}

func meaningfulDirBase(dir string) string {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." || clean == "/" {
		return ""
	}
	parentDir := filepath.Dir(clean)
	// Do not turn a user's bare $HOME directory (/Users/alice or /home/alice) into a slug.
	if parentDir == "/Users" || parentDir == "/home" {
		return ""
	}
	base := filepath.Base(clean)
	if !genericDirs[strings.ToLower(base)] {
		return base
	}
	parent := filepath.Base(parentDir)
	if parent != "" && parent != "." && parent != "/" &&
		filepath.Dir(parentDir) != "/Users" && filepath.Dir(parentDir) != "/home" &&
		!genericDirs[strings.ToLower(parent)] {
		return parent
	}
	return ""
}

func lastPathSegment(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." || clean == "/" {
		return ""
	}
	return filepath.Base(clean)
}

func cleanHTMLTitle(title string) string {
	t := strings.TrimSpace(title)
	if t == "" {
		return ""
	}
	// Trim common "App | Home" or "App - Dashboard" trailing segments.
	for _, sep := range []string{" | ", " - ", " — ", " :: ", " · "} {
		if idx := strings.Index(t, sep); idx > 0 {
			left := strings.TrimSpace(t[:idx])
			if len(left) >= 2 {
				t = left
				break
			}
		}
	}
	return t
}

func splitNonEmpty(s, sep string) []string {
	raw := strings.Split(s, sep)
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func splitShellArgs(s string) []string {
	var args []string
	var cur strings.Builder
	inQuote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == inQuote {
				inQuote = 0
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuote = c
			continue
		}
		if c == ' ' || c == '\t' || c == '\n' {
			if cur.Len() > 0 {
				args = append(args, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if cur.Len() > 0 {
		args = append(args, cur.String())
	}
	return args
}
