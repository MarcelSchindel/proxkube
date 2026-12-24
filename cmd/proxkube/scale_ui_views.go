package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// ── view ──────────────────────────────────────────────────────────────────────

func (m scaleUIModel) view() string {
	w := m.width
	if w < 80 {
		w = 80
	}

	title := scTitle.Render("  ⚖  Node Scaling — " + m.cfg.ClusterName)
	border := scDim.Render("  " + strings.Repeat("─", w-4))

	var lines []string
	lines = append(lines, "", title, border, "")

	switch m.sub {
	case scaleLoading:
		spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
			spinnerFrames[m.spinFrame%len(spinnerFrames)])
		lines = append(lines, "  "+spin+"  "+scMuted.Render("Loading cluster state…"))

	case scaleMenu:
		lines = append(lines, m.viewMenu()...)

	case scaleAddInput:
		lines = append(lines, m.viewAddInput()...)

	case scaleRemoveList:
		lines = append(lines, m.viewRemoveList()...)

	case scaleConfirmRemove:
		lines = append(lines, m.viewConfirmRemove()...)

	case scaleReplaceList:
		lines = append(lines, m.viewReplaceList()...)

	case scaleConfirmReplace:
		lines = append(lines, m.viewConfirmReplace()...)

	case scaleNodeList:
		lines = append(lines, m.viewNodeList()...)

	case scaleNodeActions:
		lines = append(lines, m.viewNodeActions()...)

	case scaleNodeConfirmDrain:
		lines = append(lines, m.viewNodeConfirmDrain()...)

	case scalePruneList:
		lines = append(lines, m.viewPruneList()...)

	case scaleRunning:
		lines = append(lines, m.viewScaleRunning()...)

	case scaleOutput:
		if m.outErr != nil {
			lines = append(lines, "  "+scRed.Render("✗  "+m.outTitle))
			for _, wl := range wrapToWidth(m.outErr.Error(), w-4) {
				lines = append(lines, "  "+scDim.Render(wl))
			}
		} else {
			lines = append(lines, "  "+scGreen.Render("✓  "+m.outTitle))
		}
		lines = append(lines, "", "  "+scDim.Render("Press enter or esc to refresh."))
	}

	hint := ""
	switch m.sub {
	case scaleMenu:
		hint = "↑↓ navigate    enter select    esc back"
	case scaleAddInput:
		hint = "type count    enter confirm    esc back"
	case scaleRemoveList:
		hint = "↑↓ select worker    enter remove    esc back"
	case scaleConfirmRemove:
		hint = "y confirm    n / esc cancel"
	case scaleReplaceList:
		hint = "↑↓ select worker    enter replace    esc back"
	case scaleConfirmReplace:
		hint = "y confirm    n / esc cancel"
	case scaleNodeList:
		hint = "↑↓ / j k  navigate    enter  actions    r  refresh    esc  back"
	case scaleNodeActions:
		hint = "↑↓ navigate    enter select    esc back"
	case scaleNodeConfirmDrain:
		hint = "y confirm drain    n / esc cancel"
	case scalePruneList:
		if len(m.orphans) > 0 {
			hint = "y destroy orphans    n / esc cancel"
		} else {
			hint = "enter / esc back to menu"
		}
	}
	if hint != "" {
		for len(lines) < m.height-3 {
			lines = append(lines, "")
		}
		lines = append(lines, border, "  "+scDim.Render(hint))
	}

	return strings.Join(lines, "\n")
}

// viewScaleRunning renders the live-streaming output for an in-progress scale operation.
func (m scaleUIModel) viewScaleRunning() []string {
	spin := lipgloss.NewStyle().Foreground(clrAccent).Bold(true).Render(
		spinnerFrames[m.spinFrame%len(spinnerFrames)])
	vis := m.height - 8
	if vis < 1 {
		vis = 1
	}
	start := 0
	if len(m.liveLines) > vis {
		start = len(m.liveLines) - vis
	}
	lines := make([]string, 0, 2+(len(m.liveLines)-start))
	lines = append(lines,
		"  "+spin+"  "+scAccent.Render("Scaling cluster…"),
		"",
	)
	for _, l := range m.liveLines[start:] {
		lines = append(lines, "  "+scMuted.Render(l))
	}
	return lines
}

func (m scaleUIModel) viewMenu() []string {
	options := []struct {
		label string
		desc  string
	}{
		{"  ➕  Add Workers", "Clone template VMs, configure and join to cluster"},
		{"  ➖  Remove Workers", "Drain, delete from cluster, and destroy VM"},
		{"  🔄  Replace Worker", "Rebuild a defective node: drain → destroy → clone → rejoin"},
		{"  🔧  Node Maintenance", "Cordon, uncordon or drain individual nodes"},
		{"  🧹  Prune Orphan VMs", "Destroy Proxmox VMs that aren't joined to Kubernetes"},
	}

	lines := make([]string, 0, 2+len(options))
	lines = append(lines,
		"  "+scAccent.Render(fmt.Sprintf("Current workers: %d", len(m.data.Workers))),
		"")

	for i, opt := range options {
		isCursor := i == m.menuCursor
		cursor := " "
		lbl := scMuted.Render(opt.label)
		desc := scDim.Render(opt.desc)
		if isCursor {
			cursor = scAccent.Render("▶")
			lbl = scSelected.Render(opt.label)
			desc = scMuted.Render(opt.desc)
		}
		lines = append(lines, "  "+cursor+"  "+lbl+"   "+desc)
	}
	return lines
}

func (m scaleUIModel) viewNodeList() []string {
	var lines []string
	lines = append(lines,
		"  "+scAccent.Render("NODE MAINTENANCE"),
		"",
		"  "+scDim.Render(fmt.Sprintf("%-30s %-14s %-12s %s", "NAME", "ROLE", "STATUS", "VERSION")),
		"  "+scDim.Render(strings.Repeat("─", 72)),
	)
	for i, n := range m.allNodes {
		isCursor := i == m.nodeCursor
		cursor := "   "
		st := scMuted
		if isCursor {
			cursor = scAccent.Render("▶  ")
			st = scSelected
		}
		roleStr := scDim.Render(fmt.Sprintf("%-14s", n.Role))
		if isCursor {
			roleStr = scMuted.Render(fmt.Sprintf("%-14s", n.Role))
		}
		statusStr := scGreen.Render("● Ready")
		if n.Cordoned {
			statusStr = scAmber.Render("⏸ Cordoned")
		}
		_ = st
		lines = append(lines, fmt.Sprintf("  %s%s%s  %-12s  %s",
			cursor,
			st.Render(fmt.Sprintf("%-30s", strTrunc(n.Name, 28))),
			roleStr,
			statusStr,
			scDim.Render(n.Version),
		))
	}
	if len(m.allNodes) == 0 {
		lines = append(lines, "  "+scMuted.Render("No nodes found."))
	}
	return lines
}

func (m scaleUIModel) viewNodeActions() []string {
	if m.nodeCursor >= len(m.allNodes) {
		return nil
	}
	n := m.allNodes[m.nodeCursor]
	actions := []struct{ label, desc string }{
		{"  Cordon", "Mark node unschedulable (no new pods)"},
		{"  Uncordon", "Re-enable scheduling on the node"},
		{"  Drain", "Evict all pods and cordon the node"},
	}
	var lines []string
	lines = append(lines,
		"  "+scAccent.Render("Node: "+n.Name),
		"  "+scDim.Render("Role: "+n.Role+"   Version: "+n.Version),
		"",
		"  "+scAccent.Render("Select action:"),
		"",
	)
	for i, a := range actions {
		isCursor := i == m.nodeActionCur
		cursor := " "
		lbl := scMuted.Render(a.label)
		desc := scDim.Render(a.desc)
		if isCursor {
			cursor = scAccent.Render("▶")
			lbl = scSelected.Render(a.label)
			desc = scMuted.Render(a.desc)
			if i == 2 {
				lbl = scRed.Render(a.label)
			}
		}
		lines = append(lines, "  "+cursor+"  "+lbl+"   "+desc)
	}
	return lines
}

func (m scaleUIModel) viewNodeConfirmDrain() []string {
	if m.nodeCursor >= len(m.allNodes) {
		return nil
	}
	n := m.allNodes[m.nodeCursor]
	return []string{
		"  " + scRed.Render("⚠  Drain node from cluster?"),
		"",
		"  " + scMuted.Render("Node:  "+n.Name),
		"  " + scMuted.Render("Role:  "+n.Role),
		"",
		"  " + scRed.Render("All running pods will be evicted and rescheduled."),
		"  " + scRed.Render("The node will be cordoned (unschedulable) afterwards."),
		"",
		"  " + scAmber.Render("Press y to confirm, n or esc to cancel."),
	}
}

func (m scaleUIModel) viewAddInput() []string {
	count := 0
	_, _ = fmt.Sscanf(m.addInput, "%d", &count)
	preview := ""
	if count > 0 {
		startIdx := m.data.MaxIdx + 1
		var names []string
		for i := 0; i < count; i++ {
			names = append(names, fmt.Sprintf("%s-worker-%d", m.cfg.ClusterName, startIdx+i+1))
		}
		preview = scDim.Render("  New: " + strings.Join(names, ", "))
	}

	return []string{
		"  " + scAccent.Render("Add Worker Nodes"),
		"",
		"  " + scMuted.Render("How many workers to add?"),
		"  " + scInput.Render(m.addInput+"_"),
		"",
		preview,
		"",
		"  " + scDim.Render(fmt.Sprintf("Existing workers: %d  →  Total after: %d", len(m.data.Workers), len(m.data.Workers)+count)),
	}
}

func (m scaleUIModel) viewRemoveList() []string {
	lines := make([]string, 0, 4+len(m.data.Workers))
	lines = append(lines,
		"  "+scAccent.Render("Select worker to remove:"),
		"",
		"  "+scDim.Render(fmt.Sprintf("%-28s %-8s %s", "NAME", "STATUS", "VMID")),
		"  "+scDim.Render(strings.Repeat("─", 48)),
	)
	for i, w := range m.data.Workers {
		isCursor := i == m.rmCursor
		cursor := "   "
		nameStyle := scMuted
		statusStyle := scDim
		if isCursor {
			cursor = scAccent.Render("▶  ")
			nameStyle = scSelected
		}
		var statusStr string
		switch w.Status {
		case "Ready":
			statusStr = scGreen.Render("● Ready")
		case "NotReady":
			statusStr = scAmber.Render("○ NotReady")
		default:
			statusStr = scDim.Render("? Unknown")
		}
		_ = statusStyle
		lines = append(lines,
			"  "+cursor+
				nameStyle.Render(fmt.Sprintf("%-28s", strTrunc(w.Name, 26)))+
				fmt.Sprintf("%-12s", statusStr)+
				scDim.Render(fmt.Sprintf("%d", w.VMID)),
		)
	}
	return lines
}

func (m scaleUIModel) viewPruneList() []string {
	var lines []string
	lines = append(lines,
		"  "+scAccent.Render("PRUNE ORPHAN VMs"),
		"  "+scDim.Render("Proxmox VMs with cluster-name prefix that are NOT joined to Kubernetes."),
		"",
	)
	if len(m.orphans) == 0 {
		lines = append(lines,
			"  "+scGreen.Render("✓  No orphan VMs found — cluster is clean."),
			"",
			"  "+scDim.Render("Press enter or esc to return."),
		)
		return lines
	}

	lines = append(lines,
		"  "+scDim.Render(fmt.Sprintf("%-10s %s", "VMID", "NAME")),
		"  "+scDim.Render(strings.Repeat("─", 48)),
	)
	for _, o := range m.orphans {
		lines = append(lines, fmt.Sprintf("  %s %s",
			scAmber.Render(fmt.Sprintf("%-10d", o.VMID)),
			scMuted.Render(o.Name),
		))
	}
	lines = append(lines,
		"",
		"  "+scRed.Render(fmt.Sprintf("⚠  %d VM(s) will be stopped and destroyed on Proxmox.", len(m.orphans))),
		"  "+scAmber.Render("Press y to confirm, n or esc to cancel."),
	)
	return lines
}

func (m scaleUIModel) viewConfirmRemove() []string {
	if m.rmCursor >= len(m.data.Workers) {
		return nil
	}
	w := m.data.Workers[m.rmCursor]
	return []string{
		"  " + scRed.Render("⚠  Remove worker from cluster?"),
		"",
		"  " + scMuted.Render("Node:  "+w.Name),
		"  " + scMuted.Render(fmt.Sprintf("VMID:  %d", w.VMID)),
		"  " + scMuted.Render("IP:    "+w.IP),
		"",
		"  " + scRed.Render("The VM will be drained, deleted and destroyed."),
		"  " + scRed.Render("Workloads will be rescheduled to other nodes."),
		"",
		"  " + scAmber.Render("Press y to confirm, n or esc to cancel."),
	}
}

func (m scaleUIModel) viewReplaceList() []string {
	var lines []string
	lines = append(lines,
		"  "+scAccent.Render("REPLACE WORKER"),
		"  "+scDim.Render("Select the defective worker to rebuild:"),
		"",
	)
	for i, w := range m.data.Workers {
		isCursor := i == m.replaceCursor
		cursor := "   "
		name := scMuted.Render(fmt.Sprintf("%-30s", strTrunc(w.Name, 28)))
		info := scDim.Render(fmt.Sprintf("VMID %-6d  %s", w.VMID, w.IP))
		if isCursor {
			cursor = scAccent.Render("▶  ")
			name = scSelected.Render(fmt.Sprintf("%-30s", strTrunc(w.Name, 28)))
			info = scMuted.Render(fmt.Sprintf("VMID %-6d  %s", w.VMID, w.IP))
		}
		lines = append(lines, fmt.Sprintf("  %s%s  %s", cursor, name, info))
	}
	if len(m.data.Workers) == 0 {
		lines = append(lines, "  "+scMuted.Render("No workers found."))
	}
	return lines
}

func (m scaleUIModel) viewConfirmReplace() []string {
	if m.replaceCursor >= len(m.data.Workers) {
		return nil
	}
	w := m.data.Workers[m.replaceCursor]
	return []string{
		"  " + scRed.Render("⚠  Replace worker node?"),
		"",
		"  " + scMuted.Render("Node:  "+w.Name),
		"  " + scMuted.Render(fmt.Sprintf("VMID:  %d", w.VMID)),
		"  " + scMuted.Render("IP:    "+w.IP),
		"",
		"  " + scDim.Render("Steps: drain → delete k8s node → destroy VM"),
		"  " + scDim.Render("       clone fresh VM → prepare → rejoin → approve CSR"),
		"",
		"  " + scRed.Render("Workloads will be rescheduled during drain."),
		"  " + scAmber.Render("The node will be fully rebuilt from the current template."),
		"",
		"  " + scAmber.Render("Press y to confirm, n or esc to cancel."),
	}
}
