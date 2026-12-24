package main

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// ─── constants ────────────────────────────────────────────────────────────────

const (
	menuTickInterval = 80 * time.Millisecond
	maxLogoReveal    = 6 + 2 // logo lines + breathing room
)

// ─── size / spinFrame propagation ────────────────────────────────────────────

// withSize propagates terminal dimensions to all sub-UIs.
// When adding a new screen, add its two lines here.
func (m menuModel) withSize(w, h int) menuModel {
	m.width = w
	m.height = h
	m.addon.width, m.addon.height = w, h
	m.cfgEditor.width, m.cfgEditor.height = w, h
	m.logsUI.width, m.logsUI.height = w, h
	m.homelab.width, m.homelab.height = w, h
	m.destroyUI.width, m.destroyUI.height = w, h
	m.healthUI.width, m.healthUI.height = w, h
	m.statusUI.width, m.statusUI.height = w, h
	m.listUI.width, m.listUI.height = w, h
	m.secretsUI.width, m.secretsUI.height = w, h
	m.gitopsUI.width, m.gitopsUI.height = w, h
	m.costUI.width, m.costUI.height = w, h
	m.etcdSnapUI.width, m.etcdSnapUI.height = w, h
	m.vmSnapUI.width, m.vmSnapUI.height = w, h
	m.upgradeUI.width, m.upgradeUI.height = w, h
	m.scaleUI.width, m.scaleUI.height = w, h
	m.ingressUI.width, m.ingressUI.height = w, h
	m.podHealthUI.width, m.podHealthUI.height = w, h
	m.podLogsUI.width, m.podLogsUI.height = w, h
	m.pvcUI.width, m.pvcUI.height = w, h
	m.diagramUI.width, m.diagramUI.height = w, h
	m.securityUI.width, m.securityUI.height = w, h
	m.doctorUI.width, m.doctorUI.height = w, h
	m.certRotUI.width, m.certRotUI.height = w, h
	m.backupSchedUI.width, m.backupSchedUI.height = w, h
	m.upgPreUI.width, m.upgPreUI.height = w, h
	m.nautikQRUI.width, m.nautikQRUI.height = w, h
	m.osUpgradeUI.width, m.osUpgradeUI.height = w, h
	m.vmResizeUI.width, m.vmResizeUI.height = w, h
	m.clusterMigrateUI.width, m.clusterMigrateUI.height = w, h
	m.oidcUI.width, m.oidcUI.height = w, h
	return m
}

// withSpinFrame propagates the animation tick counter to all sub-UIs.
// When adding a new screen, add its line here.
func (m menuModel) withSpinFrame(f int) menuModel {
	m.addon.spinFrame = f
	m.logsUI.spinFrame = f
	m.homelab.spinFrame = f
	m.homelab.oidcUI.spinFrame = f
	m.destroyUI.spinFrame = f
	m.healthUI.spinFrame = f
	m.statusUI.spinFrame = f
	m.listUI.spinFrame = f
	m.secretsUI.spinFrame = f
	m.gitopsUI.spinFrame = f
	m.costUI.spinFrame = f
	m.etcdSnapUI.spinFrame = f
	m.vmSnapUI.spinFrame = f
	m.upgradeUI.spinFrame = f
	m.scaleUI.spinFrame = f
	m.ingressUI.spinFrame = f
	m.podHealthUI.spinFrame = f
	m.podLogsUI.spinFrame = f
	m.pvcUI.spinFrame = f
	m.diagramUI.spinFrame = f
	m.securityUI.spinFrame = f
	m.doctorUI.spinFrame = f
	m.certRotUI.spinFrame = f
	m.backupSchedUI.spinFrame = f
	m.upgPreUI.spinFrame = f
	m.nautikQRUI.spinFrame = f
	m.osUpgradeUI.spinFrame = f
	m.vmResizeUI.spinFrame = f
	m.clusterMigrateUI.spinFrame = f
	m.oidcUI.spinFrame = f
	return m
}

// ─── key routing ──────────────────────────────────────────────────────────────

// routeKeyToState routes a key message to the currently active sub-UI.
// Returns handled=false for stateMenu, stateRunning, and stateOutput,
// which Update handles directly. When adding a new screen, add its case here.
func (m menuModel) routeKeyToState(msg tea.KeyMsg) (menuModel, tea.Cmd, bool) {
	if newM, cmd, ok := m.routeKeyGroupA(msg); ok {
		return newM, cmd, true
	}
	if newM, cmd, ok := m.routeKeyGroupB(msg); ok {
		return newM, cmd, true
	}
	if newM, cmd, ok := m.routeKeyGroupC(msg); ok {
		return newM, cmd, true
	}
	return m, nil, false
}

// routeKeyGroupA handles key routing for addon/config/log/homelab/destroy/health/status/list/secrets/gitops/cost.
func (m menuModel) routeKeyGroupA(msg tea.KeyMsg) (menuModel, tea.Cmd, bool) {
	if newM, cmd, ok := m.routeKeyGroupA1(msg); ok {
		return newM, cmd, true
	}
	return m.routeKeyGroupA2(msg)
}

// routeKeyGroupA1 handles addon/config/log/homelab/destroy/health.
func (m menuModel) routeKeyGroupA1(msg tea.KeyMsg) (menuModel, tea.Cmd, bool) {
	switch m.state {
	case stateAddon:
		newAddon, cmd := m.addon.update(msg)
		m.addon = newAddon
		if m.addon.backToMenu {
			m.state = stateMenu
			m.addon.backToMenu = false
		}
		return m, cmd, true
	case stateConfig:
		newCfg, cmd := m.cfgEditor.update(msg)
		m.cfgEditor = newCfg
		if m.cfgEditor.backToMenu {
			m.state = stateMenu
			m.cfgEditor.backToMenu = false
		}
		return m, cmd, true
	case stateLog:
		newLogs, cmd := m.logsUI.update(msg)
		m.logsUI = newLogs
		if m.logsUI.backToMenu {
			m.state = stateMenu
			m.logsUI.backToMenu = false
		}
		return m, cmd, true
	case stateHomeLab:
		newHL, cmd := m.homelab.update(msg)
		m.homelab = newHL
		if m.homelab.backToMenu {
			m.state = stateMenu
			m.homelab.backToMenu = false
		}
		return m, cmd, true
	case stateDestroy:
		newD, cmd := m.destroyUI.update(msg)
		m.destroyUI = newD
		if m.destroyUI.backToMenu {
			m.state = stateMenu
			m.destroyUI.backToMenu = false
		}
		return m, cmd, true
	case stateHealth:
		newH, cmd := m.healthUI.update(msg)
		m.healthUI = newH
		if m.healthUI.backToMenu {
			m.state = stateMenu
			m.healthUI.backToMenu = false
		}
		return m, cmd, true
	}
	return m, nil, false
}

// routeKeyGroupA2 handles status/list/secrets/gitops/cost.
func (m menuModel) routeKeyGroupA2(msg tea.KeyMsg) (menuModel, tea.Cmd, bool) {
	switch m.state {
	case stateStatus:
		newS, cmd := m.statusUI.update(msg)
		m.statusUI = newS
		if m.statusUI.backToMenu {
			m.state = stateMenu
			m.statusUI.backToMenu = false
		}
		return m, cmd, true
	case stateList:
		newL, cmd := m.listUI.update(msg)
		m.listUI = newL
		if m.listUI.backToMenu {
			m.state = stateMenu
			m.listUI.backToMenu = false
		}
		return m, cmd, true
	case stateSecrets:
		newS, cmd := m.secretsUI.update(msg)
		m.secretsUI = newS
		if m.secretsUI.backToMenu {
			m.state = stateMenu
			m.secretsUI.backToMenu = false
		}
		return m, cmd, true
	case stateGitops:
		newG, cmd := m.gitopsUI.update(msg)
		m.gitopsUI = newG
		if m.gitopsUI.backToMenu {
			m.state = stateMenu
			m.gitopsUI.backToMenu = false
		}
		return m, cmd, true
	case stateCost:
		newC, cmd := m.costUI.update(msg)
		m.costUI = newC
		if m.costUI.backToMenu {
			m.state = stateMenu
			m.costUI.backToMenu = false
		}
		return m, cmd, true
	}
	return m, nil, false
}

// routeKeyGroupB handles key routing for etcdSnap/vmSnap/upgrade/scale/ingress/podHealth/podLogs/pvc/diagram/security/doctor.
func (m menuModel) routeKeyGroupB(msg tea.KeyMsg) (menuModel, tea.Cmd, bool) {
	if newM, cmd, ok := m.routeKeyGroupB1(msg); ok {
		return newM, cmd, true
	}
	return m.routeKeyGroupB2(msg)
}

// routeKeyGroupB1 handles etcdSnap/vmSnap/upgrade/scale/ingress/podHealth.
func (m menuModel) routeKeyGroupB1(msg tea.KeyMsg) (menuModel, tea.Cmd, bool) {
	switch m.state {
	case stateEtcdSnap:
		newE, cmd := m.etcdSnapUI.update(msg)
		m.etcdSnapUI = newE
		if m.etcdSnapUI.backToMenu {
			m.state = stateMenu
			m.etcdSnapUI.backToMenu = false
		}
		return m, cmd, true
	case stateVMSnap:
		newV, cmd := m.vmSnapUI.update(msg)
		m.vmSnapUI = newV
		if m.vmSnapUI.backToMenu {
			m.state = stateMenu
			m.vmSnapUI.backToMenu = false
		}
		return m, cmd, true
	case stateUpgrade:
		newU, cmd := m.upgradeUI.update(msg)
		m.upgradeUI = newU
		if m.upgradeUI.backToMenu {
			m.state = stateMenu
			m.upgradeUI.backToMenu = false
		}
		return m, cmd, true
	case stateScale:
		newS, cmd := m.scaleUI.update(msg)
		m.scaleUI = newS
		if m.scaleUI.backToMenu {
			m.state = stateMenu
			m.scaleUI.backToMenu = false
		}
		return m, cmd, true
	case stateIngress:
		newI, cmd := m.ingressUI.update(msg)
		m.ingressUI = newI
		if m.ingressUI.backToMenu {
			m.state = stateMenu
			m.ingressUI.backToMenu = false
		}
		return m, cmd, true
	case statePodHealth:
		newP, cmd := m.podHealthUI.update(msg)
		m.podHealthUI = newP
		if m.podHealthUI.backToMenu {
			m.state = stateMenu
			m.podHealthUI.backToMenu = false
		}
		return m, cmd, true
	}
	return m, nil, false
}

// routeKeyGroupB2 handles podLogs/pvc/diagram/security/doctor.
func (m menuModel) routeKeyGroupB2(msg tea.KeyMsg) (menuModel, tea.Cmd, bool) {
	switch m.state {
	case statePodLogs:
		newL, cmd := m.podLogsUI.update(msg)
		m.podLogsUI = newL
		if m.podLogsUI.backToMenu {
			stopActivePodLog()
			m.state = stateMenu
			m.podLogsUI.backToMenu = false
		}
		return m, cmd, true
	case statePVC:
		newPVC, cmd := m.pvcUI.update(msg)
		m.pvcUI = newPVC
		if m.pvcUI.backToMenu {
			m.state = stateMenu
			m.pvcUI.backToMenu = false
		}
		return m, cmd, true
	case stateDiagram:
		newD, cmd := m.diagramUI.update(msg)
		m.diagramUI = newD
		if m.diagramUI.backToMenu {
			m.state = stateMenu
			m.diagramUI.backToMenu = false
		}
		return m, cmd, true
	case stateSecurity:
		newS, cmd := m.securityUI.update(msg)
		m.securityUI = newS
		if m.securityUI.backToMenu {
			m.state = stateMenu
			m.securityUI.backToMenu = false
		}
		return m, cmd, true
	case stateDoctor:
		newD, cmd := m.doctorUI.update(msg)
		m.doctorUI = newD
		if m.doctorUI.backToMenu {
			m.state = stateMenu
			m.doctorUI.backToMenu = false
		}
		return m, cmd, true
	}
	return m, nil, false
}

// routeKeyGroupC handles key routing for certRot/backupSched/upgPre/nautikQR/osUpgrade/vmResize/clusterMigrate/oidc.
func (m menuModel) routeKeyGroupC(msg tea.KeyMsg) (menuModel, tea.Cmd, bool) {
	switch m.state {
	case stateCertRot:
		newC, cmd := m.certRotUI.update(msg)
		m.certRotUI = newC
		if m.certRotUI.backToMenu {
			m.state = stateMenu
			m.certRotUI.backToMenu = false
		}
		return m, cmd, true
	case stateBackupSched:
		newB, cmd := m.backupSchedUI.update(msg)
		m.backupSchedUI = newB
		if m.backupSchedUI.backToMenu {
			m.state = stateMenu
			m.backupSchedUI.backToMenu = false
		}
		return m, cmd, true
	case stateUpgradePreflight:
		newU, cmd := m.upgPreUI.update(msg)
		m.upgPreUI = newU
		if m.upgPreUI.backToMenu {
			m.state = stateMenu
			m.upgPreUI.backToMenu = false
		}
		return m, cmd, true
	case stateNautikQR:
		newN, cmd := m.nautikQRUI.update(msg)
		m.nautikQRUI = newN
		if m.nautikQRUI.backToMenu {
			m.state = stateMenu
			m.nautikQRUI.backToMenu = false
		}
		return m, cmd, true
	case stateOSUpgrade:
		newO, cmd := m.osUpgradeUI.update(msg)
		m.osUpgradeUI = newO
		if m.osUpgradeUI.backToMenu {
			m.state = stateMenu
			m.osUpgradeUI.backToMenu = false
		}
		return m, cmd, true
	case stateVMResize:
		newV, cmd := m.vmResizeUI.update(msg)
		m.vmResizeUI = newV
		if m.vmResizeUI.backToMenu {
			m.state = stateMenu
			m.vmResizeUI.backToMenu = false
		}
		return m, cmd, true
	case stateClusterMigrate:
		newM, cmd := m.clusterMigrateUI.update(msg)
		m.clusterMigrateUI = newM
		if m.clusterMigrateUI.backToMenu {
			m.state = stateMenu
			m.clusterMigrateUI.backToMenu = false
		}
		return m, cmd, true
	case stateOIDC:
		newOIDC, cmd := m.oidcUI.update(msg)
		m.oidcUI = newOIDC
		if m.oidcUI.backToMenu {
			m.state = stateMenu
			m.oidcUI.backToMenu = false
		}
		return m, cmd, true
	}
	return m, nil, false
}

// ─── init / update ────────────────────────────────────────────────────────────

func (m menuModel) Init() tea.Cmd {
	return tea.Tick(menuTickInterval, func(t time.Time) tea.Msg { return menuTickMsg(t) })
}

func (m menuModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m.withSize(msg.Width, msg.Height), nil

	case menuTickMsg:
		m.spinFrame++
		m = m.withSpinFrame(m.spinFrame)
		if m.logoReveal < maxLogoReveal {
			m.logoReveal++
		}
		return m, tea.Tick(menuTickInterval, func(t time.Time) tea.Msg { return menuTickMsg(t) })

	case outputResultMsg:
		m.state = stateOutput
		m.outTitle = msg.title
		m.outLines = msg.lines
		m.outScroll = 0
		m.outErr = msg.err
		return m, nil

	case addonListResultMsg, addonVersionsMsg, addonOpResultMsg, addonLiveLineMsg, addonStreamDoneMsg:
		newAddon, cmd := m.addon.update(msg)
		m.addon = newAddon
		return m, cmd

	case logsListReadyMsg, logsFetchedMsg:
		newLogs, cmd := m.logsUI.update(msg)
		m.logsUI = newLogs
		return m, cmd

	case hlCheckMsg, hlPreflightMsg, hlLineMsg, hlDoneMsg, hlCSRApproveMsg:
		newHL, cmd := m.homelab.update(msg)
		m.homelab = newHL
		return m, cmd

	case dLineMsg, dPhaseDoneMsg:
		newD, cmd := m.destroyUI.update(msg)
		m.destroyUI = newD
		return m, cmd

	case healthDataMsg:
		newH, cmd := m.healthUI.update(msg)
		m.healthUI = newH
		return m, cmd

	case statusDataMsg:
		newS, cmd := m.statusUI.update(msg)
		m.statusUI = newS
		return m, cmd

	case listDataMsg:
		newL, cmd := m.listUI.update(msg)
		m.listUI = newL
		return m, cmd

	case secretsDataMsg:
		newS, cmd := m.secretsUI.update(msg)
		m.secretsUI = newS
		return m, cmd

	case gitopsStatusLoadedMsg, gitopsLineMsg, gitopsDoneMsg, gitopsEnforcePrereqMsg, gitopsEnforceSavedMsg,
		gitopsSyncRowDoneMsg, gitopsSyncAllDoneMsg,
		gitopsHistoryLoadedMsg, gitopsRollbackDoneMsg,
		gitopsValuesFetchedMsg, gitopsEditorReturnMsg, gitopsValuesSavedMsg:
		newG, cmd := m.gitopsUI.update(msg)
		m.gitopsUI = newG
		return m, cmd

	case costDataMsg:
		newC, cmd := m.costUI.update(msg)
		m.costUI = newC
		return m, cmd

	case etcdSnapLoadedMsg, etcdSnapLiveLineMsg, etcdSnapDoneMsg:
		newE, cmd := m.etcdSnapUI.update(msg)
		m.etcdSnapUI = newE
		return m, cmd

	case vmSnapLoadedMsg, vmSnapLiveLineMsg, vmSnapDoneMsg:
		newV, cmd := m.vmSnapUI.update(msg)
		m.vmSnapUI = newV
		return m, cmd

	case upgDataMsg, upgLiveLineMsg, upgDoneMsg:
		newU, cmd := m.upgradeUI.update(msg)
		m.upgradeUI = newU
		return m, cmd

	case scaleDataMsg, scaleDoneMsg, scaleNodesLoadedMsg:
		newS, cmd := m.scaleUI.update(msg)
		m.scaleUI = newS
		return m, cmd

	case ingressDataMsg:
		newI, cmd := m.ingressUI.update(msg)
		m.ingressUI = newI
		return m, cmd

	case podHealthDataMsg, podHealthDescribeMsg, podHealthRestartDoneMsg:
		newP, cmd := m.podHealthUI.update(msg)
		m.podHealthUI = newP
		return m, cmd

	case podLogsNsMsg, podLogsPodMsg, podLogLine, podLogDoneMsg:
		newL, cmd := m.podLogsUI.update(msg)
		m.podLogsUI = newL
		return m, cmd

	case pvcDataMsg:
		newPVC, cmd := m.pvcUI.update(msg)
		m.pvcUI = newPVC
		return m, cmd

	case clusterDiagramMsg:
		newD, cmd := m.diagramUI.update(msg)
		m.diagramUI = newD
		return m, cmd

	case securityDataMsg:
		newS, cmd := m.securityUI.update(msg)
		m.securityUI = newS
		return m, cmd

	case doctorDataMsg:
		newD, cmd := m.doctorUI.update(msg)
		m.doctorUI = newD
		return m, cmd

	case certRotSnapsMsg, certRotLiveLineMsg, certRotDoneMsg:
		newC, cmd := m.certRotUI.update(msg)
		m.certRotUI = newC
		return m, cmd

	case backupSchedLoadedMsg, backupSchedDoneMsg:
		newB, cmd := m.backupSchedUI.update(msg)
		m.backupSchedUI = newB
		return m, cmd

	case upgPreflightDataMsg:
		newU, cmd := m.upgPreUI.update(msg)
		m.upgPreUI = newU
		return m, cmd

	case nautikQRLoadedMsg, nautikQRRenderedMsg:
		newN, cmd := m.nautikQRUI.update(msg)
		m.nautikQRUI = newN
		return m, cmd

	case osUpgradeNodesMsg, osUpgradeLiveLineMsg, osUpgradeDoneMsg:
		newO, cmd := m.osUpgradeUI.update(msg)
		m.osUpgradeUI = newO
		return m, cmd

	case vmResizeDataMsg, vmResizeLiveLineMsg, vmResizeDoneMsg:
		newV, cmd := m.vmResizeUI.update(msg)
		m.vmResizeUI = newV
		return m, cmd

	case migLiveLineMsg, migDoneMsg:
		newM, cmd := m.clusterMigrateUI.update(msg)
		m.clusterMigrateUI = newM
		return m, cmd

	case oidcPrereqMsg, oidcLiveLineMsg, oidcDoneMsg:
		if m.state == stateHomeLab {
			newHL, cmd := m.homelab.update(msg)
			m.homelab = newHL
			return m, cmd
		}
		newOIDC, cmd := m.oidcUI.update(msg)
		m.oidcUI = newOIDC
		return m, cmd

	case tea.KeyMsg:
		switch m.state {
		case stateMenu:
			return m.updateMenu(msg)
		case stateRunning:
			if msg.String() == "ctrl+c" {
				m.selected = "exit"
				return m, tea.Quit
			}
		case stateOutput:
			return m.updateOutput(msg)
		default:
			if newM, cmd, handled := m.routeKeyToState(msg); handled {
				return newM, cmd
			}
		}
	}
	return m, nil
}

func (m menuModel) updateMenu(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	cats := buildMenuCategories()
	switch m.navLevel {
	case menuNavTop:
		return m.updateMenuTop(msg, cats)
	case menuNavSub:
		return m.updateMenuSub(msg, cats)
	}
	return m, nil
}

func (m menuModel) updateMenuTop(msg tea.KeyMsg, cats []menuCategory) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q", "esc":
		m.selected = "exit"
		return m, tea.Quit
	case "up", "k":
		if m.catCursor > 0 {
			m.catCursor--
		} else {
			m.catCursor = len(cats) - 1
		}
	case "down", "j":
		if m.catCursor < len(cats)-1 {
			m.catCursor++
		} else {
			m.catCursor = 0
		}
	case "enter", " ":
		return m.handleMenuTopEnter(cats)
	}
	return m, nil
}

// handleMenuTopEnter processes the enter/space key at the top menu level.
func (m menuModel) handleMenuTopEnter(cats []menuCategory) (tea.Model, tea.Cmd) {
	if m.catCursor >= len(cats) {
		return m, nil
	}
	cat := cats[m.catCursor]
	if cat.label == "" {
		// standalone entry (Exit)
		if len(cat.entries) > 0 {
			e := cat.entries[0]
			if e.needsCfg && !m.cfgLoaded {
				return m, nil
			}
			m.selected = e.action
			return m, tea.Quit
		}
	} else {
		m.activeCat = m.catCursor
		m.subCursor = 0
		// skip disabled entries at start
		for m.subCursor < len(cat.entries) && cat.entries[m.subCursor].needsCfg && !m.cfgLoaded {
			m.subCursor++
		}
		m.navLevel = menuNavSub
	}
	return m, nil
}

func (m menuModel) updateMenuSub(msg tea.KeyMsg, cats []menuCategory) (tea.Model, tea.Cmd) {
	if m.activeCat >= len(cats) {
		return m, nil
	}
	cat := cats[m.activeCat]
	switch msg.String() {
	case "ctrl+c", "q":
		m.selected = "exit"
		return m, tea.Quit
	case "esc", "backspace":
		m.navLevel = menuNavTop
	case "up", "k":
		m.moveSubCursor(-1, cat)
	case "down", "j":
		m.moveSubCursor(1, cat)
	case "enter", " ":
		if m.subCursor >= len(cat.entries) {
			break
		}
		e := cat.entries[m.subCursor]
		if e.needsCfg && !m.cfgLoaded {
			break
		}
		return m.dispatchEntry(e)
	}
	return m, nil
}

func (m *menuModel) moveSubCursor(dir int, cat menuCategory) {
	n := len(cat.entries)
	if n == 0 {
		return
	}
	next := (m.subCursor + dir + n) % n
	for i := 0; i < n; i++ {
		if !(cat.entries[next].needsCfg && !m.cfgLoaded) {
			m.subCursor = next
			return
		}
		next = (next + dir + n) % n
	}
}

func (m menuModel) dispatchEntry(e menuEntry) (menuModel, tea.Cmd) {
	switch e.action {
	case "addon":
		return m.startAddon()
	case "health":
		return m.startHealth()
	case "status":
		return m.startStatus()
	case "list":
		return m.startList()
	case "config":
		return m.startConfig()
	case "logs":
		return m.startLog()
	case "homelab":
		return m.startHomeLab()
	case "destroy":
		return m.startDestroy()
	case "secrets":
		return m.startSecrets()
	case "gitops-status":
		return m.startGitopsStatus()
	case "gitops-setup":
		return m.startGitopsSetup()
	case "gitops-enforce":
		return m.startGitopsEnforce()
	case "cost":
		return m.startCost()
	case "etcd-snap":
		return m.startEtcdSnap()
	case "vm-snap":
		return m.startVMSnap()
	case "upgrade":
		return m.startUpgrade()
	case "scale":
		return m.startScale()
	case "ingress":
		return m.startIngress()
	case "pod-health":
		return m.startPodHealth()
	case "pod-logs":
		return m.startPodLogs()
	case "pvc":
		return m.startPVC()
	case "diagram":
		return m.startDiagram()
	case "security":
		return m.startSecurity()
	case "doctor":
		return m.startDoctor()
	case "cert-rotate":
		return m.startCertRot()
	case "backup-schedule":
		return m.startBackupSched()
	case "upgrade-preflight":
		return m.startUpgPre()
	case "nautik-qr":
		return m.startNautikQR()
	case "os-upgrade":
		return m.startOSUpgrade()
	case "vm-resize":
		return m.startVMResize()
	case "cluster-migrate":
		return m.startClusterMigrate()
	case "oidc":
		return m.startOIDC()
	}
	if e.inline {
		return m.startInline(e)
	}
	m.selected = e.action
	return m, tea.Quit
}

func (m menuModel) updateOutput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	vis := m.outputVisLines()
	maxScroll := len(m.outLines) - vis
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch msg.String() {
	case "ctrl+c", "q", "esc", "backspace":
		m.state = stateMenu
		m.outLines = nil
	case "up", "k":
		if m.outScroll > 0 {
			m.outScroll--
		}
	case "down", "j":
		if m.outScroll < maxScroll {
			m.outScroll++
		}
	case "g", "home":
		m.outScroll = 0
	case "G", "end":
		m.outScroll = maxScroll
	case "pgup":
		m.outScroll -= vis
		if m.outScroll < 0 {
			m.outScroll = 0
		}
	case "pgdown":
		m.outScroll += vis
		if m.outScroll > maxScroll {
			m.outScroll = maxScroll
		}
	}
	return m, nil
}
