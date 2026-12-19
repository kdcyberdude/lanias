//go:build darwin

package scanner

import (
	"bufio"
	"bytes"
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// listOSListeners parses `lsof -iTCP -sTCP:LISTEN -P -n -F pcn` on macOS,
// resolving each PID's CWD via `lsof -a -p <pid> -d cwd -Fn` and command line
// via `ps -p <pid> -o args=`.
func listOSListeners(ctx context.Context) ([]RawListener, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, "lsof", "-iTCP", "-sTCP:LISTEN", "-P", "-n", "-F", "pcn").Output()
	if err != nil && len(out) == 0 {
		// lsof returns exit code 1 when there are zero listening sockets.
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return nil, nil
		}
		return nil, err
	}

	listeners := parseLsofOutput(out)

	// Collect unique PIDs to enrich with CWD and cmdline.
	pidSet := make(map[int]struct{}, len(listeners))
	for _, l := range listeners {
		pidSet[l.PID] = struct{}{}
	}

	cwds := make(map[int]string, len(pidSet))
	cmdlines := make(map[int]string, len(pidSet))
	for pid := range pidSet {
		cwds[pid] = resolveDarwinCWD(ctx, pid)
		cmdlines[pid] = resolveDarwinCmdline(ctx, pid)
	}

	for i := range listeners {
		listeners[i].CWD = cwds[listeners[i].PID]
		listeners[i].Cmdline = cmdlines[listeners[i].PID]
	}
	return listeners, nil
}

func parseLsofOutput(out []byte) []RawListener {
	var result []RawListener
	var curPID int
	var curProc string

	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if len(line) < 2 {
			continue
		}
		tag := line[0]
		val := line[1:]
		switch tag {
		case 'p':
			if pid, err := strconv.Atoi(val); err == nil {
				curPID = pid
				curProc = ""
			}
		case 'c':
			curProc = val
		case 'n':
			if curPID <= 0 {
				continue
			}
			bindIP, port, ok := parseHostPortField(val)
			if !ok {
				continue
			}
			result = append(result, RawListener{
				PID:         curPID,
				Port:        port,
				BindIP:      bindIP,
				ProcessName: curProc,
			})
		}
	}
	return result
}

func parseHostPortField(s string) (string, int, bool) {
	// Formats: "127.0.0.1:3000", "*:8080", "[::1]:5173", "[::]:8000"
	s = strings.TrimSpace(s)
	// Strip trailing " (LISTEN)" if present
	if idx := strings.IndexByte(s, ' '); idx >= 0 {
		s = s[:idx]
	}
	colon := strings.LastIndexByte(s, ':')
	if colon < 0 || colon == len(s)-1 {
		return "", 0, false
	}
	host := strings.Trim(s[:colon], "[]")
	port, err := strconv.Atoi(s[colon+1:])
	if err != nil || port <= 0 || port > 65535 {
		return "", 0, false
	}
	return host, port, true
}

func resolveDarwinCWD(ctx context.Context, pid int) string {
	cmdCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, "lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn").Output()
	if err != nil && len(out) == 0 {
		return ""
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "n/") {
			return line[1:]
		}
	}
	return ""
}

func resolveDarwinCmdline(ctx context.Context, pid int) string {
	cmdCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, "ps", "-p", strconv.Itoa(pid), "-o", "args=").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
