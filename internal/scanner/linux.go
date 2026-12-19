//go:build linux

package scanner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type procSocket struct {
	bindIP string
	port   int
	inode  string
}

// listOSListeners parses /proc/net/tcp and /proc/net/tcp6, maps socket inodes to PIDs
// via /proc/<pid>/fd, and resolves /proc/<pid>/comm, /proc/<pid>/cwd, and /proc/<pid>/cmdline.
// Falls back to `ss -tlnp` if /proc socket-to-PID mapping returns nothing.
func listOSListeners(ctx context.Context) ([]RawListener, error) {
	sockets := parseProcNetTCP("/proc/net/tcp", false)
	sockets = append(sockets, parseProcNetTCP("/proc/net/tcp6", true)...)

	if len(sockets) > 0 {
		inodeToPID := mapSocketInodesToPIDs()
		var out []RawListener
		for _, sock := range sockets {
			pid, ok := inodeToPID[sock.inode]
			if !ok || pid <= 0 {
				continue
			}
			out = append(out, enrichLinuxPID(pid, sock.bindIP, sock.port))
		}
		if len(out) > 0 {
			return out, nil
		}
	}

	return listViaSS(ctx)
}

func parseProcNetTCP(path string, ipv6 bool) []procSocket {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []procSocket
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(sc.Text())
		if len(fields) < 10 {
			continue
		}
		// State 0A = TCP_LISTEN
		if fields[3] != "0A" {
			continue
		}
		localAddr := fields[1]
		colon := strings.IndexByte(localAddr, ':')
		if colon < 0 {
			continue
		}
		port64, err := strconv.ParseInt(localAddr[colon+1:], 16, 32)
		if err != nil || port64 <= 0 || port64 > 65535 {
			continue
		}
		bindIP := parseProcHexIP(localAddr[:colon], ipv6)
		out = append(out, procSocket{
			bindIP: bindIP,
			port:   int(port64),
			inode:  fields[9],
		})
	}
	return out
}

func parseProcHexIP(hexStr string, ipv6 bool) string {
	b, err := hex.DecodeString(hexStr)
	if err != nil {
		return "0.0.0.0"
	}
	if !ipv6 && len(b) == 4 {
		// /proc/net/tcp stores IPv4 in little-endian 32-bit word on x86/arm64 Linux.
		ip := net.IPv4(b[3], b[2], b[1], b[0])
		return ip.String()
	}
	if ipv6 && len(b) == 16 {
		// /proc/net/tcp6 stores 4 little-endian 32-bit words.
		var ip [16]byte
		for w := 0; w < 4; w++ {
			ip[w*4+0] = b[w*4+3]
			ip[w*4+1] = b[w*4+2]
			ip[w*4+2] = b[w*4+1]
			ip[w*4+3] = b[w*4+0]
		}
		netIP := net.IP(ip[:])
		if v4 := netIP.To4(); v4 != nil {
			return v4.String()
		}
		return netIP.String()
	}
	return "0.0.0.0"
}

func mapSocketInodesToPIDs() map[string]int {
	inodeToPID := make(map[string]int)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return inodeToPID
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		fdDir := filepath.Join("/proc", entry.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			if strings.HasPrefix(target, "socket:[") && strings.HasSuffix(target, "]") {
				inode := target[len("socket:[") : len(target)-1]
				if _, exists := inodeToPID[inode]; !exists {
					inodeToPID[inode] = pid
				}
			}
		}
	}
	return inodeToPID
}

func enrichLinuxPID(pid int, bindIP string, port int) RawListener {
	pidStr := strconv.Itoa(pid)
	commBytes, _ := os.ReadFile(filepath.Join("/proc", pidStr, "comm"))
	procName := strings.TrimSpace(string(commBytes))

	cwd, _ := os.Readlink(filepath.Join("/proc", pidStr, "cwd"))

	cmdBytes, _ := os.ReadFile(filepath.Join("/proc", pidStr, "cmdline"))
	cmdline := strings.TrimSpace(strings.ReplaceAll(string(cmdBytes), "\x00", " "))

	return RawListener{
		PID:         pid,
		Port:        port,
		BindIP:      bindIP,
		ProcessName: procName,
		Cmdline:     cmdline,
		CWD:         cwd,
	}
}

var ssPIDRe = regexp.MustCompile(`pid=(\d+)`)

func listViaSS(ctx context.Context) ([]RawListener, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, "ss", "-tlnpH").Output()
	if err != nil {
		return nil, err
	}

	var result []RawListener
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 {
			continue
		}
		local := fields[3]
		colon := strings.LastIndexByte(local, ':')
		if colon < 0 {
			continue
		}
		bindIP := strings.Trim(local[:colon], "[]")
		if bindIP == "*" {
			bindIP = "0.0.0.0"
		}
		port, err := strconv.Atoi(local[colon+1:])
		if err != nil || port <= 0 {
			continue
		}
		m := ssPIDRe.FindStringSubmatch(sc.Text())
		if len(m) < 2 {
			continue
		}
		pid, err := strconv.Atoi(m[1])
		if err != nil || pid <= 0 {
			continue
		}
		result = append(result, enrichLinuxPID(pid, bindIP, port))
	}
	return result, nil
}
