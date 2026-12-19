package peer

import (
	"encoding/binary"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kdcyberdude/lanias/internal/slug"
)

// LocalServiceInput is the raw discovered service info passed into AssignLocalSlugs.
type LocalServiceInput struct {
	PID         int
	Port        int
	TargetAddr  string
	ProcessName string
	Cmdline     string
	CWD         string
	HTMLTitle   string
	PackageName string
	FirstSeen   time.Time
}

// AssignLocalSlugs assigns deterministic BaseSlug, EffectiveSlug, and HostAlias values
// for all services on a single machine, resolving same-machine collisions cleanly.
func AssignLocalSlugs(hostTag string, inputs []LocalServiceInput, portAliases map[int]string) []ServiceRecord {
	hostTag = sanitizeLabel(hostTag)
	if hostTag == "" {
		hostTag = "box"
	}

	type pending struct {
		in       LocalServiceInput
		baseSlug string
	}

	// Deterministic input ordering by (Port, PID).
	sorted := make([]LocalServiceInput, len(inputs))
	copy(sorted, inputs)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Port != sorted[j].Port {
			return sorted[i].Port < sorted[j].Port
		}
		return sorted[i].PID < sorted[j].PID
	})

	byBase := make(map[string][]pending)
	var baseOrder []string

	for _, in := range sorted {
		var base string
		if portAliases != nil {
			if custom, ok := portAliases[in.Port]; ok {
				base = slug.Shorten(custom, 12)
			}
		}
		if base == "" {
			base = slug.Generate(slug.Input{
				ProcessName: in.ProcessName,
				Cmdline:     in.Cmdline,
				CWD:         in.CWD,
				HTMLTitle:   in.HTMLTitle,
				Port:        in.Port,
				PackageName: in.PackageName,
			})
		}
		base = sanitizeLabel(base)
		if base == "" {
			base = "app"
		}
		// Reserve "hub" for the central LAN dashboard.
		if base == "hub" {
			base = "hubapp"
		}
		if _, exists := byBase[base]; !exists {
			baseOrder = append(baseOrder, base)
		}
		byBase[base] = append(byBase[base], pending{in: in, baseSlug: base})
	}

	usedEff := make(map[string]bool)
	records := make([]ServiceRecord, 0, len(sorted))

	for _, base := range baseOrder {
		group := byBase[base]
		if len(group) == 1 {
			eff := uniqueLabel(base, usedEff)
			in := group[0].in
			records = append(records, ServiceRecord{
				PID:           in.PID,
				Port:          in.Port,
				TargetAddr:    in.TargetAddr,
				BaseSlug:      base,
				EffectiveSlug: eff,
				HostAlias:     makeHostAlias(eff, hostTag),
				ProcessName:   in.ProcessName,
				Cmdline:       in.Cmdline,
				CWD:           in.CWD,
				HTMLTitle:     in.HTMLTitle,
				FirstSeen:     in.FirstSeen,
			})
			continue
		}

		// Same-machine collision: inspect --logdir / script dir / CWD first.
		diffs := make([]string, len(group))
		diffCounts := make(map[string]int, len(group))
		for i, item := range group {
			d := slug.Differentiator(slug.Input{
				ProcessName: item.in.ProcessName,
				Cmdline:     item.in.Cmdline,
				CWD:         item.in.CWD,
				HTMLTitle:   item.in.HTMLTitle,
				Port:        item.in.Port,
				PackageName: item.in.PackageName,
			})
			d = sanitizeLabel(d)
			if d == base || d == hostTag {
				d = ""
			}
			diffs[i] = d
			if d != "" {
				diffCounts[d]++
			}
		}

		numIdx := 1
		for i, item := range group {
			var eff string
			if d := diffs[i]; d != "" && diffCounts[d] == 1 {
				cand := sanitizeLabel(base + "-" + d)
				if cand != "" && !usedEff[cand] {
					eff = cand
				}
			}
			if eff == "" {
				for {
					cand := fmt.Sprintf("%s%d", base, numIdx)
					numIdx++
					if !usedEff[cand] {
						eff = cand
						break
					}
				}
			}
			usedEff[eff] = true
			in := item.in
			records = append(records, ServiceRecord{
				PID:           in.PID,
				Port:          in.Port,
				TargetAddr:    in.TargetAddr,
				BaseSlug:      base,
				EffectiveSlug: eff,
				HostAlias:     makeHostAlias(eff, hostTag),
				ProcessName:   in.ProcessName,
				Cmdline:       in.Cmdline,
				CWD:           in.CWD,
				HTMLTitle:     in.HTMLTitle,
				FirstSeen:     in.FirstSeen,
			})
		}
	}

	sort.Slice(records, func(i, j int) bool {
		if records[i].Port != records[j].Port {
			return records[i].Port < records[j].Port
		}
		return records[i].PID < records[j].PID
	})
	return records
}

type nodeService struct {
	node    NodeSnapshot
	isLocal bool
	svc     ServiceRecord
}

// ResolveCluster computes the deterministic routing table, mDNS hostname list,
// collision disambiguation pages, and unified hub directory for this node.
func ResolveCluster(self NodeSnapshot, peers []NodeSnapshot) ClusterPlan {
	// Deduplicate nodes by IP (self always wins for its own IP).
	nodeMap := make(map[string]NodeSnapshot, len(peers)+1)
	isLocalIP := func(n NodeSnapshot) bool {
		return n.IP == self.IP && n.HostTag == self.HostTag
	}
	for _, p := range peers {
		if p.IP == "" || (p.IP == self.IP && p.HostTag == self.HostTag) {
			continue
		}
		nodeMap[nodeKey(p)] = p
	}
	nodeMap[nodeKey(self)] = self

	allNodes := make([]NodeSnapshot, 0, len(nodeMap))
	for _, n := range nodeMap {
		allNodes = append(allNodes, n)
	}
	sort.Slice(allNodes, func(i, j int) bool {
		return compareNodes(allNodes[i], allNodes[j]) < 0
	})

	hubLeader := allNodes[0]
	isHubLeader := isLocalIP(hubLeader)

	routes := make(map[string]Route)
	publishSet := make(map[string]bool)

	addPublish := func(fqdn string) {
		if IsValidTwoLabelLocal(fqdn) {
			publishSet[fqdn] = true
		}
	}

	// Hub route: always answer Host: hub.local on the proxy (and leader publishes via mDNS).
	routes["hub.local"] = Route{
		Kind: RouteKindHub,
		FQDN: "hub.local",
		Slug: "hub",
	}
	if isHubLeader {
		addPublish("hub.local")
	}

	// Flatten all services across all active nodes.
	var allServices []nodeService
	byEff := make(map[string][]nodeService)
	byBase := make(map[string][]nodeService)

	for _, node := range allNodes {
		local := isLocalIP(node)
		for _, svc := range node.Services {
			ns := nodeService{node: node, isLocal: local, svc: svc}
			allServices = append(allServices, ns)
			byEff[svc.EffectiveSlug] = append(byEff[svc.EffectiveSlug], ns)
			byBase[svc.BaseSlug] = append(byBase[svc.BaseSlug], ns)
		}
	}

	// 1. Every local service ALWAYS gets its deterministic host-qualified alias (<slug>-<host>.local).
	for _, svc := range self.Services {
		hostFQDN := twoLabelLocal(svc.HostAlias)
		if hostFQDN == "" {
			continue
		}
		svcCopy := svc
		routes[hostFQDN] = Route{
			Kind:       RouteKindProxy,
			FQDN:       hostFQDN,
			Slug:       svc.EffectiveSlug,
			TargetAddr: svc.TargetAddr,
			TargetPort: svc.Port,
			Service:    &svcCopy,
		}
		addPublish(hostFQDN)
	}

	// Helper to determine the best direct URL for any service instance (used in disambiguation & directory).
	directFQDNFor := func(ns nodeService) string {
		eff := ns.svc.EffectiveSlug
		base := ns.svc.BaseSlug
		if eff != base {
			// e.g. tb-run1 / tb-akshar on a single machine: if unique across LAN,
			// prefer tb-run1.local for nice UX when it has a descriptive differentiator,
			// whereas numbered fallbacks like tb1 prefer tb1-srv.local per spec.
			effGroup := byEff[eff]
			if len(effGroup) == 1 && strings.Contains(eff, "-") {
				return twoLabelLocal(eff)
			}
		} else {
			if len(byBase[base]) == 1 {
				return twoLabelLocal(base)
			}
		}
		return twoLabelLocal(ns.svc.HostAlias)
	}

	// 2. Publish EffectiveSlug bare aliases when EffectiveSlug != BaseSlug (e.g., tb-run1.local, tb-akshar.local, tb1.local).
	for eff, group := range byEff {
		if eff == "" || eff == "hub" {
			continue
		}
		// BaseSlug groups are handled in step 3 below.
		if len(group) > 0 && group[0].svc.BaseSlug == eff && len(byBase[eff]) > 0 {
			continue
		}
		sortNodeServices(group)
		fqdn := twoLabelLocal(eff)
		if fqdn == "" {
			continue
		}
		if len(group) == 1 {
			if group[0].isLocal {
				svcCopy := group[0].svc
				routes[fqdn] = Route{
					Kind:       RouteKindProxy,
					FQDN:       fqdn,
					Slug:       eff,
					TargetAddr: svcCopy.TargetAddr,
					TargetPort: svcCopy.Port,
					Service:    &svcCopy,
				}
				addPublish(fqdn)
			}
		} else {
			// Cross-machine collision on an already-differentiated effective slug (e.g. both machines have tb-run1).
			if group[0].isLocal {
				choices := buildChoices(group, func(ns nodeService) string {
					return twoLabelLocal(ns.svc.HostAlias)
				})
				routes[fqdn] = Route{
					Kind:    RouteKindDisambiguate,
					FQDN:    fqdn,
					Slug:    eff,
					Choices: choices,
				}
				addPublish(fqdn)
			}
		}
	}

	// 3. Publish BaseSlug bare aliases (<slug>.local) — direct if unique across LAN,
	//    or disambiguation page on the lowest-IP leader if multiple services share BaseSlug.
	for base, group := range byBase {
		if base == "" || base == "hub" {
			continue
		}
		sortNodeServices(group)
		fqdn := twoLabelLocal(base)
		if fqdn == "" {
			continue
		}

		if len(group) == 1 {
			if group[0].isLocal {
				svcCopy := group[0].svc
				routes[fqdn] = Route{
					Kind:       RouteKindProxy,
					FQDN:       fqdn,
					Slug:       base,
					TargetAddr: svcCopy.TargetAddr,
					TargetPort: svcCopy.Port,
					Service:    &svcCopy,
				}
				addPublish(fqdn)
			}
			continue
		}

		// Multiple services share BaseSlug (cross-machine or same-machine multi-instance).
		// Deterministic leader = lowest LAN IPv4 among participating hosts.
		if group[0].isLocal {
			choices := buildChoices(group, directFQDNFor)
			routes[fqdn] = Route{
				Kind:    RouteKindDisambiguate,
				FQDN:    fqdn,
				Slug:    base,
				Choices: choices,
			}
			addPublish(fqdn)
		}
	}

	// Build sorted PublishHostnames list.
	publishList := make([]string, 0, len(publishSet))
	for fqdn := range publishSet {
		publishList = append(publishList, fqdn)
	}
	sort.Strings(publishList)

	// Build NodeSummaries.
	nodeSummaries := make([]NodeSummary, 0, len(allNodes))
	for _, n := range allNodes {
		nodeSummaries = append(nodeSummaries, NodeSummary{
			HostTag:       n.HostTag,
			Hostname:      n.Hostname,
			IP:            n.IP,
			ServiceCount:  len(n.Services),
			UptimeSeconds: n.UptimeSeconds,
			IsLocal:       isLocalIP(n),
			IsHubLeader:   n.IP == hubLeader.IP && n.HostTag == hubLeader.HostTag,
		})
	}

	// Detect multi-instance auto-numbered pools on the same machine (>=3 replicas
	// sharing BaseSlug on the same HostTag, e.g. parallel RL/eval environments or
	// worker swarms) so the Hub UI and CLI can segregate them cleanly by default.
	autoNumCounts := make(map[string]int)
	for _, ns := range allServices {
		if isAutoNumberedReplica(ns.svc.BaseSlug, ns.svc.EffectiveSlug) {
			gk := ns.svc.BaseSlug + "@" + ns.node.HostTag
			autoNumCounts[gk]++
		}
	}

	// Build unified Directory entries.
	directory := make([]DirectoryEntry, 0, len(allServices))
	for _, ns := range allServices {
		hostFQDN := twoLabelLocal(ns.svc.HostAlias)
		primaryFQDN := directFQDNFor(ns)
		colliding := len(byBase[ns.svc.BaseSlug]) > 1
		category := "app"
		groupKey := ""
		if isAutoNumberedReplica(ns.svc.BaseSlug, ns.svc.EffectiveSlug) {
			gk := ns.svc.BaseSlug + "@" + ns.node.HostTag
			if autoNumCounts[gk] >= 3 {
				category = "pool"
				groupKey = gk
			}
		}
		directory = append(directory, DirectoryEntry{
			BaseSlug:      ns.svc.BaseSlug,
			EffectiveSlug: ns.svc.EffectiveSlug,
			PrimaryFQDN:   primaryFQDN,
			PrimaryURL:    formatURL(primaryFQDN, ns.node.ProxyPort),
			HostFQDN:      hostFQDN,
			HostURL:       formatURL(hostFQDN, ns.node.ProxyPort),
			Colliding:     colliding,
			Category:      category,
			GroupKey:      groupKey,
			HostTag:       ns.node.HostTag,
			Hostname:      ns.node.Hostname,
			NodeIP:        ns.node.IP,
			Port:          ns.svc.Port,
			ProcessName:   ns.svc.ProcessName,
			HTMLTitle:     ns.svc.HTMLTitle,
			CWD:           ns.svc.CWD,
			IsLocal:       ns.isLocal,
			FirstSeen:     ns.svc.FirstSeen,
		})
	}
	sort.Slice(directory, func(i, j int) bool {
		if directory[i].PrimaryFQDN != directory[j].PrimaryFQDN {
			return directory[i].PrimaryFQDN < directory[j].PrimaryFQDN
		}
		if directory[i].HostTag != directory[j].HostTag {
			return directory[i].HostTag < directory[j].HostTag
		}
		return directory[i].Port < directory[j].Port
	})

	return ClusterPlan{
		Self:             self,
		Nodes:            nodeSummaries,
		IsHubLeader:      isHubLeader,
		HubLeaderIP:      hubLeader.IP,
		HubLeaderHostTag: hubLeader.HostTag,
		PublishHostnames: publishList,
		Routes:           routes,
		Directory:        directory,
	}
}

func buildChoices(group []nodeService, fqdnPicker func(nodeService) string) []DisambigItem {
	choices := make([]DisambigItem, 0, len(group))
	for _, ns := range group {
		fqdn := fqdnPicker(ns)
		choices = append(choices, DisambigItem{
			HostTag:     ns.node.HostTag,
			Hostname:    ns.node.Hostname,
			NodeIP:      ns.node.IP,
			Port:        ns.svc.Port,
			FQDN:        fqdn,
			URL:         formatURL(fqdn, ns.node.ProxyPort),
			ProcessName: ns.svc.ProcessName,
			HTMLTitle:   ns.svc.HTMLTitle,
			CWD:         ns.svc.CWD,
		})
	}
	return choices
}

func formatURL(fqdn string, proxyPort int) string {
	if proxyPort <= 0 || proxyPort == 80 {
		return "http://" + fqdn
	}
	return fmt.Sprintf("http://%s:%d", fqdn, proxyPort)
}

func sortNodeServices(group []nodeService) {
	sort.Slice(group, func(i, j int) bool {
		if cmp := compareNodes(group[i].node, group[j].node); cmp != 0 {
			return cmp < 0
		}
		if group[i].svc.Port != group[j].svc.Port {
			return group[i].svc.Port < group[j].svc.Port
		}
		return group[i].svc.EffectiveSlug < group[j].svc.EffectiveSlug
	})
}

func compareNodes(a, b NodeSnapshot) int {
	ai, aOK := ipv4ToUint32(a.IP)
	bi, bOK := ipv4ToUint32(b.IP)
	if aOK && bOK && ai != bi {
		if ai < bi {
			return -1
		}
		return 1
	}
	if a.IP != b.IP {
		if a.IP < b.IP {
			return -1
		}
		return 1
	}
	if a.HostTag != b.HostTag {
		if a.HostTag < b.HostTag {
			return -1
		}
		return 1
	}
	if a.Hostname < b.Hostname {
		return -1
	}
	if a.Hostname > b.Hostname {
		return 1
	}
	return 0
}

func ipv4ToUint32(s string) (uint32, bool) {
	ip := net.ParseIP(strings.TrimSpace(s))
	if ip == nil {
		return 0, false
	}
	v4 := ip.To4()
	if v4 == nil {
		return 0, false
	}
	return binary.BigEndian.Uint32(v4), true
}

func nodeKey(n NodeSnapshot) string {
	if n.IP != "" {
		return n.IP
	}
	return n.HostTag + ":" + n.Hostname
}

// isAutoNumberedReplica reports whether effSlug is baseSlug followed solely by digits
// (e.g. "hard250" -> "hard2501", "hard25012"), indicating anonymous replica instances.
func isAutoNumberedReplica(baseSlug, effSlug string) bool {
	if baseSlug == "" || len(effSlug) <= len(baseSlug) || !strings.HasPrefix(effSlug, baseSlug) {
		return false
	}
	suffix := effSlug[len(baseSlug):]
	for i := 0; i < len(suffix); i++ {
		if suffix[i] < '0' || suffix[i] > '9' {
			return false
		}
	}
	return true
}

func makeHostAlias(effSlug, hostTag string) string {
	if strings.HasSuffix(effSlug, "-"+hostTag) {
		return effSlug
	}
	return sanitizeLabel(effSlug + "-" + hostTag)
}

func uniqueLabel(base string, used map[string]bool) string {
	if !used[base] {
		used[base] = true
		return base
	}
	for i := 2; ; i++ {
		cand := base + strconv.Itoa(i)
		if !used[cand] {
			used[cand] = true
			return cand
		}
	}
}

func sanitizeLabel(s string) string {
	s = slug.Normalize(s)
	if len(s) > 63 {
		s = strings.TrimRight(s[:63], "-")
	}
	return s
}

func twoLabelLocal(label string) string {
	label = sanitizeLabel(label)
	if label == "" {
		return ""
	}
	return label + ".local"
}

// IsValidTwoLabelLocal enforces the strict two-label .local rule
// (e.g. "tb-mac.local" is valid; "tb.mac.local" is rejected).
func IsValidTwoLabelLocal(fqdn string) bool {
	if !strings.HasSuffix(fqdn, ".local") {
		return false
	}
	label := strings.TrimSuffix(fqdn, ".local")
	if len(label) == 0 || len(label) > 63 {
		return false
	}
	if strings.ContainsRune(label, '.') {
		return false
	}
	if label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-'
		if !ok {
			return false
		}
	}
	return true
}
