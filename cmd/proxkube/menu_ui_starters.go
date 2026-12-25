package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/MarcelSchindel/proxkube/internal/core"
	tea "github.com/charmbracelet/bubbletea"
)

func (m menuModel) startAddon() (menuModel, tea.Cmd) {
	m.addon = newAddonUIModel(m.cfg, m.cfgPath)
	m.addon.width = m.width
	m.addon.height = m.height
	m.addon.spinFrame = m.spinFrame
	m.state = stateAddon
	return m, m.addon.loadCmd()
}

func (m menuModel) startConfig() (menuModel, tea.Cmd) {
	if !m.cfgLoaded {
		// fresh install: create the config from the embedded example, then edit it
		path := m.cfgPath
		if path == "" {
			path = core.DefaultConfigPath()
		}
		if _, err := os.Stat(path); err != nil {
			if err := core.CreateConfigFromExample(path, false); err != nil {
				return m, nil
			}
		}
		if cfg, err := loadRuntimeConfig(path); err == nil {
			m.cfg, m.cfgPath, m.cfgLoaded = cfg, path, true
			setValuesConfigPath(path)
		}
	}
	m.cfgEditor = newConfigUIModel(m.cfg, m.cfgPath)
	m.cfgEditor.width = m.width
	m.cfgEditor.height = m.height
	m.state = stateConfig
	return m, nil
}

func (m menuModel) startHomeLab() (menuModel, tea.Cmd) {
	m.homelab = newHomelabUIModel(m.cfg, m.cfgPath)
	m.homelab.width = m.width
	m.homelab.height = m.height
	m.homelab.spinFrame = m.spinFrame
	m.state = stateHomeLab
	return m, m.homelab.checkCmd()
}

func (m menuModel) startDestroy() (menuModel, tea.Cmd) {
	m.destroyUI = newDestroyUIModel(m.cfg, m.cfgPath)
	m.destroyUI.width = m.width
	m.destroyUI.height = m.height
	m.destroyUI.spinFrame = m.spinFrame
	m.state = stateDestroy
	return m, nil
}

func (m menuModel) startLog() (menuModel, tea.Cmd) {
	m.logsUI = newLogsUIModel(m.cfg)
	m.logsUI.width = m.width
	m.logsUI.height = m.height
	m.logsUI.spinFrame = m.spinFrame
	m.state = stateLog
	return m, m.logsUI.loadCmd()
}

func (m menuModel) startStatus() (menuModel, tea.Cmd) {
	m.statusUI = newStatusUIModel(m.cfg)
	m.statusUI.width = m.width
	m.statusUI.height = m.height
	m.statusUI.spinFrame = m.spinFrame
	m.state = stateStatus
	return m, m.statusUI.loadCmd()
}

func (m menuModel) startList() (menuModel, tea.Cmd) {
	m.listUI = newListUIModel(m.cfg)
	m.listUI.width = m.width
	m.listUI.height = m.height
	m.listUI.spinFrame = m.spinFrame
	m.state = stateList
	return m, m.listUI.loadCmd()
}

func (m menuModel) startSecrets() (menuModel, tea.Cmd) {
	m.secretsUI = newSecretsUIModel(m.cfg)
	m.secretsUI.width = m.width
	m.secretsUI.height = m.height
	m.secretsUI.spinFrame = m.spinFrame
	m.state = stateSecrets
	return m, m.secretsUI.loadCmd()
}

func (m menuModel) startHealth() (menuModel, tea.Cmd) {
	m.healthUI = newHealthUIModel(m.cfg)
	m.healthUI.width = m.width
	m.healthUI.height = m.height
	m.healthUI.spinFrame = m.spinFrame
	m.state = stateHealth
	return m, m.healthUI.loadCmd()
}

func (m menuModel) startGitopsStatus() (menuModel, tea.Cmd) {
	m.gitopsUI = newGitopsUIModel(m.cfg, m.cfgPath, gitopsViewStatus)
	m.gitopsUI.width = m.width
	m.gitopsUI.height = m.height
	m.gitopsUI.spinFrame = m.spinFrame
	m.gitopsUI.statusLoading = true
	m.state = stateGitops
	return m, m.gitopsUI.loadStatusCmd()
}

func (m menuModel) startGitopsSetup() (menuModel, tea.Cmd) {
	m.gitopsUI = newGitopsUIModel(m.cfg, m.cfgPath, gitopsViewSetup)
	m.gitopsUI.width = m.width
	m.gitopsUI.height = m.height
	m.gitopsUI.spinFrame = m.spinFrame
	m.state = stateGitops
	reader := gitopsStreamSetup(m.cfg, m.cfgPath)
	m.gitopsUI.streamReader = reader
	return m, reader
}

func (m menuModel) startGitopsEnforce() (menuModel, tea.Cmd) {
	m.gitopsUI = newGitopsUIModel(m.cfg, m.cfgPath, gitopsViewEnforce)
	m.gitopsUI.width = m.width
	m.gitopsUI.height = m.height
	m.gitopsUI.spinFrame = m.spinFrame
	m.gitopsUI.enforceLoading = true
	m.state = stateGitops
	return m, m.gitopsUI.checkEnforcePrereqCmd()
}

func (m menuModel) startCost() (menuModel, tea.Cmd) {
	m.costUI = newCostUIModel(m.cfg)
	m.costUI.width = m.width
	m.costUI.height = m.height
	m.costUI.spinFrame = m.spinFrame
	m.state = stateCost
	return m, m.costUI.loadCmd()
}

func (m menuModel) startEtcdSnap() (menuModel, tea.Cmd) {
	m.etcdSnapUI = newEtcdSnapUIModel(m.cfg)
	m.etcdSnapUI.width = m.width
	m.etcdSnapUI.height = m.height
	m.etcdSnapUI.spinFrame = m.spinFrame
	m.state = stateEtcdSnap
	return m, m.etcdSnapUI.loadCmd()
}

func (m menuModel) startVMSnap() (menuModel, tea.Cmd) {
	m.vmSnapUI = newVMSnapUIModel(m.cfg)
	m.vmSnapUI.width = m.width
	m.vmSnapUI.height = m.height
	m.vmSnapUI.spinFrame = m.spinFrame
	m.state = stateVMSnap
	return m, m.vmSnapUI.loadCmd()
}

func (m menuModel) startUpgrade() (menuModel, tea.Cmd) {
	m.upgradeUI = newUpgradeUIModel(m.cfg)
	m.upgradeUI.width = m.width
	m.upgradeUI.height = m.height
	m.upgradeUI.spinFrame = m.spinFrame
	m.state = stateUpgrade
	return m, m.upgradeUI.loadCmd()
}

func (m menuModel) startDiagram() (menuModel, tea.Cmd) {
	m.diagramUI = newClusterDiagramUIModel(m.cfg)
	m.diagramUI.width = m.width
	m.diagramUI.height = m.height
	m.diagramUI.spinFrame = m.spinFrame
	m.state = stateDiagram
	return m, m.diagramUI.loadCmd()
}

func (m menuModel) startIngress() (menuModel, tea.Cmd) {
	m.ingressUI = newIngressUIModel(m.cfg)
	m.ingressUI.width = m.width
	m.ingressUI.height = m.height
	m.ingressUI.spinFrame = m.spinFrame
	m.state = stateIngress
	return m, m.ingressUI.loadCmd()
}

func (m menuModel) startPodHealth() (menuModel, tea.Cmd) {
	m.podHealthUI = newPodHealthUIModel(m.cfg)
	m.podHealthUI.width = m.width
	m.podHealthUI.height = m.height
	m.podHealthUI.spinFrame = m.spinFrame
	m.state = statePodHealth
	return m, m.podHealthUI.loadCmd()
}

func (m menuModel) startPodLogs() (menuModel, tea.Cmd) {
	m.podLogsUI = newPodLogsUIModel(m.cfg)
	m.podLogsUI.width = m.width
	m.podLogsUI.height = m.height
	m.podLogsUI.spinFrame = m.spinFrame
	m.state = statePodLogs
	return m, m.podLogsUI.fetchNsCmd()
}

func (m menuModel) startPVC() (menuModel, tea.Cmd) {
	m.pvcUI = newPVCUIModel(m.cfg)
	m.pvcUI.width = m.width
	m.pvcUI.height = m.height
	m.pvcUI.spinFrame = m.spinFrame
	m.state = statePVC
	return m, m.pvcUI.loadCmd()
}

func (m menuModel) startSecurity() (menuModel, tea.Cmd) {
	m.securityUI = newSecurityUIModel(m.cfg)
	m.securityUI.width = m.width
	m.securityUI.height = m.height
	m.securityUI.spinFrame = m.spinFrame
	m.state = stateSecurity
	return m, m.securityUI.loadCmd()
}

func (m menuModel) startDoctor() (menuModel, tea.Cmd) {
	m.doctorUI = newDoctorUIModel(m.cfg)
	m.doctorUI.width = m.width
	m.doctorUI.height = m.height
	m.doctorUI.spinFrame = m.spinFrame
	m.state = stateDoctor
	return m, m.doctorUI.loadCmd()
}

func (m menuModel) startNautikQR() (menuModel, tea.Cmd) {
	m.nautikQRUI = newNautikQRUIModel(m.cfg)
	m.nautikQRUI.width = m.width
	m.nautikQRUI.height = m.height
	m.nautikQRUI.spinFrame = m.spinFrame
	m.state = stateNautikQR
	return m, m.nautikQRUI.loadCmd()
}

func (m menuModel) startCertRot() (menuModel, tea.Cmd) {
	m.certRotUI = newCertRotUIModel(m.cfg)
	m.certRotUI.width = m.width
	m.certRotUI.height = m.height
	m.certRotUI.spinFrame = m.spinFrame
	m.state = stateCertRot
	return m, m.certRotUI.loadCmd()
}

func (m menuModel) startBackupSched() (menuModel, tea.Cmd) {
	m.backupSchedUI = newBackupSchedUIModel(m.cfg)
	m.backupSchedUI.width = m.width
	m.backupSchedUI.height = m.height
	m.backupSchedUI.spinFrame = m.spinFrame
	m.state = stateBackupSched
	return m, m.backupSchedUI.loadCmd()
}

func (m menuModel) startUpgPre() (menuModel, tea.Cmd) {
	m.upgPreUI = newUpgPreflightUIModel(m.cfg)
	m.upgPreUI.width = m.width
	m.upgPreUI.height = m.height
	m.upgPreUI.spinFrame = m.spinFrame
	m.state = stateUpgradePreflight
	return m, m.upgPreUI.loadCmd()
}

func (m menuModel) startScale() (menuModel, tea.Cmd) {
	m.scaleUI = newScaleUIModel(m.cfg)
	m.scaleUI.width = m.width
	m.scaleUI.height = m.height
	m.scaleUI.spinFrame = m.spinFrame
	m.state = stateScale
	return m, m.scaleUI.loadCmd()
}

func (m menuModel) startOSUpgrade() (menuModel, tea.Cmd) {
	m.osUpgradeUI = newOSUpgradeUIModel(m.cfg)
	m.osUpgradeUI.width = m.width
	m.osUpgradeUI.height = m.height
	m.osUpgradeUI.spinFrame = m.spinFrame
	m.state = stateOSUpgrade
	return m, m.osUpgradeUI.loadCmd()
}

func (m menuModel) startVMResize() (menuModel, tea.Cmd) {
	m.vmResizeUI = newVMResizeUIModel(m.cfg)
	m.vmResizeUI.width = m.width
	m.vmResizeUI.height = m.height
	m.vmResizeUI.spinFrame = m.spinFrame
	m.state = stateVMResize
	return m, m.vmResizeUI.loadCmd()
}

func (m menuModel) startClusterMigrate() (menuModel, tea.Cmd) {
	m.clusterMigrateUI = newClusterMigrateUIModel(m.cfg)
	m.clusterMigrateUI.width = m.width
	m.clusterMigrateUI.height = m.height
	m.clusterMigrateUI.spinFrame = m.spinFrame
	m.state = stateClusterMigrate
	return m, nil
}

func (m menuModel) startOIDC() (menuModel, tea.Cmd) {
	m.oidcUI = newOIDCUIModel(m.cfg)
	m.oidcUI.width = m.width
	m.oidcUI.height = m.height
	m.oidcUI.spinFrame = m.spinFrame
	m.state = stateOIDC
	return m, m.oidcUI.loadCmd()
}

func (m menuModel) startInline(e menuEntry) (menuModel, tea.Cmd) {
	m.state = stateRunning
	m.runningLabel = e.label
	cfg := m.cfg
	return m, runCaptured(e.label, func() error {
		switch e.action {
		case "status":
			return runStatus(cfg, false)
		case "list":
			return runList(cfg)
		case "addon":
			return runAddonList(cfg, false)
		case "gitops":
			return runGitopsStatus(cfg, false)
		}
		return fmt.Errorf("not implemented: %s", e.action)
	})
}

// runCaptured executes fn() in a goroutine, captures its stdout, and returns
// the output as an outputResultMsg when done.
func runCaptured(title string, fn func() error) tea.Cmd {
	return func() tea.Msg {
		r, w, pipeErr := os.Pipe()
		if pipeErr != nil {
			return outputResultMsg{title: title, lines: []string{"(pipe error: " + pipeErr.Error() + ")"}}
		}
		oldOut := os.Stdout
		os.Stdout = w

		fnErr := fn()

		w.Close()
		os.Stdout = oldOut

		var buf strings.Builder
		_, _ = io.Copy(&buf, r)
		r.Close()

		raw := strings.TrimRight(buf.String(), "\n\r")
		var lines []string
		if raw == "" {
			lines = []string{"(no output)"}
		} else {
			// normalise \r\n → \n
			lines = strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
		}
		return outputResultMsg{title: title, lines: lines, err: fnErr}
	}
}

// outputVisLines returns how many content lines fit in the output panel.
func (m menuModel) outputVisLines() int {
	h := m.height
	if h < 10 {
		h = 10
	}
	// 3 rows header + 2 rows footer
	v := h - 5
	if v < 1 {
		v = 1
	}
	return v
}
