package main

// catalog.go – every page of the interface, in the order of the lists.

func catalog() []entry {
	return []entry{
		// Cluster
		{section: secCluster, group: "Set up", title: "Install the cluster", desc: "VMs and Kubernetes, in about 15 minutes", action: "install", also: "create new setup", needsCfg: true, open: openInstall},
		{section: secCluster, group: "Set up", title: "Check before the setup", desc: "Proxmox, storage, addresses, DNS", action: "doctor", also: "doctor preflight", needsCfg: true, looks: true, open: openDoctor},
		{section: secCluster, group: "Set up", title: "New cluster", desc: "Connects with Proxmox and suggests sizes", action: "setup", also: "wizard playground first configuration", open: openSetup},
		{section: secCluster, group: "Set up", title: "Production template", desc: "Hardened, monitored and backed up, in one step", action: "production", also: "security hardening secure cis best practice template", needsCfg: true, looks: true, open: openProduction},
		{section: secCluster, group: "Set up", title: "Spread over several servers", desc: "Goes on when a server fails", action: "ha-plan", also: "high availability discover suggest", needsCfg: true, looks: true, open: openHAPlan},
		{section: secCluster, group: "Nodes and versions", title: "Nodes", desc: "Add, empty, resize or remove", action: "nodes", also: "worker scale drain cordon raspberry prune vm-resize memory cores", needsCfg: true, looks: true, open: openNodes},
		{section: secCluster, group: "Nodes and versions", title: "Kubernetes version", desc: "Upgrade node by node", action: "upgrade", also: "update kubernetes", needsCfg: true, looks: true, open: openUpgrade},
		{section: secCluster, group: "Nodes and versions", title: "Update the system", desc: "Newest packages on all nodes", action: "os-upgrade", also: "ubuntu apt linux reboot", needsCfg: true, open: openOSUpdate},
		{section: secCluster, group: "Nodes and versions", title: "Certificates", desc: "How long they are valid, renew them", action: "certs", also: "tls cert-rotate expired", needsCfg: true, looks: true, open: openCerts},
		{section: secCluster, group: "Nodes and versions", title: "Maintenance", desc: "Backup, test and updates, once a week", action: "maintenance", also: "weekly cron now", needsCfg: true, looks: true, open: openMaintenance},
		{section: secCluster, group: "Look at it", title: "Picture of the cluster", desc: "Servers, nodes and what runs on them", action: "diagram", also: "architecture", needsCfg: true, looks: true, open: openDiagram},
		{section: secCluster, group: "Look at it", title: "Nodes and system pods", desc: "VMs, versions and addresses", action: "status", also: "status", needsCfg: true, looks: true, open: openStatus},
		{section: secCluster, group: "Look at it", title: "How full the VMs are", desc: "CPU, memory and disk", action: "load", also: "cost usage", needsCfg: true, looks: true, open: openLoad},
		{section: secCluster, group: "Look at it", title: "Clusters", desc: "Change to another one", action: "clusters", also: "switch list", looks: true, open: openClusters},
		{section: secCluster, group: "Rented servers", title: "Servers and costs", desc: "What runs at Hetzner, and cancelling it", action: "hetzner", also: "hetzner cancel price robot", needsCfg: true, looks: true, open: openHetzner},
		{section: secCluster, group: "Rented servers", title: "Set up rented servers", desc: "From the empty server to the cluster", action: "hetzner-setup", also: "hetzner dedicated proxmox", open: openHetznerSetup},
		{section: secCluster, group: "Rented servers", title: "Offers", desc: "Find a server and order it", action: "hetzner-offers", also: "hetzner auction order buy", needsCfg: true, looks: true, open: offersForm},
		{section: secCluster, group: "Rented servers", title: "Orders", desc: "What was ordered from here", action: "hetzner-orders", also: "hetzner", needsCfg: true, looks: true, open: openOrders},
		{section: secCluster, group: "Delete", title: "Install from scratch", desc: "Deletes the cluster and sets it up again", action: "reinstall", needsCfg: true, danger: true, open: openReinstall},
		{section: secCluster, group: "Delete", title: "Delete the cluster", desc: "All VMs with all their data", action: "destroy", also: "destroy remove", needsCfg: true, danger: true, open: openDestroy},

		// Apps
		{section: secApps, group: "Apps", title: "Apps", desc: "Jellyfin, Immich, Paperless and more", action: "apps", also: "catalog install homelab", needsCfg: true, looks: true, open: openApps},
		{section: secApps, group: "Apps", title: "Bundles", desc: "Several apps at once", action: "bundles", also: "homelab wizard stack", needsCfg: true, looks: true, open: openBundles},
		{section: secApps, group: "Apps", title: "Own container", desc: "An image or a docker-compose file", action: "own", also: "docker compose deploy", needsCfg: true, open: openOwnApp},
		{section: secApps, group: "Apps", title: "Add-ons", desc: "Storage, network, monitoring, login", action: "addons", also: "helm longhorn traefik grafana authentik values expose", needsCfg: true, looks: true, open: openAddons},
		{section: secApps, group: "Apps", title: "What still fits?", desc: "Adds up the memory before you install", action: "fits", also: "calculator memory ram capacity", needsCfg: true, looks: true, open: openFits},
		{section: secApps, group: "Apps", title: "What needs what", desc: "Before you remove an add-on", action: "needs", also: "dependencies", needsCfg: true, looks: true, open: openNeeds},
		{section: secApps, group: "Use them", title: "Logins", desc: "Addresses, users and passwords", action: "secrets", also: "password secrets access", needsCfg: true, looks: true, open: openLogins},
		{section: secApps, group: "Use them", title: "Addresses", desc: "And whether their certificates are valid", action: "ingress", also: "ingress domain url tls", needsCfg: true, looks: true, open: openIngress},
		{section: secApps, group: "Use them", title: "Volumes", desc: "Where the data is, and how many copies", action: "volumes", also: "pvc storage longhorn disk", needsCfg: true, looks: true, open: openVolumes},
		{section: secApps, group: "From Git", title: "Apps from Git", desc: "Compare, go back, pause", action: "gitops", also: "argocd gitops sync rollback", needsCfg: true, looks: true, open: openGitops},
		{section: secApps, group: "From Git", title: "Set up Git", desc: "Gitea and Argo CD take care of the add-ons", action: "gitops-setup", also: "gitops gitea argocd", needsCfg: true, open: openGitSetup},
		{section: secApps, group: "From Git", title: "Git rules", desc: "Whether changes go through Git only", action: "gitops-rules", also: "enforce", needsCfg: true, open: openGitRules},

		// Health
		{section: secHealth, group: "Check", title: "Check everything", desc: "Nodes, add-ons, certificates, security", action: "health", also: "health diagnose", needsCfg: true, looks: true, open: openHealth},
		{section: secHealth, group: "Check", title: "Problems and solutions", desc: "What is wrong, why, and what helps", action: "problems", also: "advice help fix oom crash", needsCfg: true, looks: true, open: openProblems},
		{section: secHealth, group: "Check", title: "Programs with problems", desc: "Why they do not run, and start them again", action: "pods", also: "pods crash restart describe", needsCfg: true, looks: true, open: openPods},
		{section: secHealth, group: "Check", title: "Security", desc: "What protects the cluster", action: "security", also: "psa kyverno tls", needsCfg: true, looks: true, open: openSecurity},
		{section: secHealth, group: "Check", title: "Known security holes", desc: "In all images, with Trivy", action: "scan", also: "cve trivy vulnerabilities", needsCfg: true, looks: true, open: openScan},
		{section: secHealth, group: "Keep it running", title: "Updates", desc: "New versions of apps and add-ons", action: "updates", also: "outdated upgrade", needsCfg: true, looks: true, open: openUpdates},
		{section: secHealth, group: "Keep it running", title: "If a server fails", desc: "What goes on, and what does not", action: "ha", also: "high availability quorum", needsCfg: true, looks: true, open: openHA},
		{section: secHealth, group: "Keep it running", title: "Act out failures", desc: "Switches VMs off and watches", action: "ha-test", also: "chaos failure test", needsCfg: true, danger: true, open: openHATest},
		{section: secHealth, group: "Keep it running", title: "Monitors in Uptime Kuma", desc: "One for each address", action: "kuma", also: "uptime notifications", needsCfg: true, open: openKuma},

		// Backups
		{section: secBackups, group: "Apps", title: "Backup of the apps", desc: "Photos, documents, databases, every night", action: "app-backup", also: "restic nas nfs usb disk s3 data", needsCfg: true, looks: true, open: openAppBackup},
		{section: secBackups, group: "Apps", title: "Bring an app back", desc: "To an earlier state, or after it was deleted", action: "app-restore", also: "restore undo", needsCfg: true, looks: true, open: restorePage("")},
		{section: secBackups, group: "Cluster", title: "Cluster backups", desc: "Make, test, copy away, go back", action: "etcd", also: "etcd snapshot restore", needsCfg: true, looks: true, open: openEtcd},
		{section: secBackups, group: "Cluster", title: "VM snapshots", desc: "All VMs as they were", action: "vm-snaps", also: "rollback proxmox", needsCfg: true, looks: true, open: openVMSnaps},
		{section: secBackups, group: "Cluster", title: "Back up automatically", desc: "On the days you choose", action: "schedule", also: "cron", needsCfg: true, looks: true, open: openSchedule},
		{section: secBackups, group: "More", title: "Test a Velero backup", desc: "Brings an app back next to the running one", action: "velero", also: "velero restore", needsCfg: true, open: veleroForm},
		{section: secBackups, group: "More", title: "Vault", desc: "Open it, save its keys", action: "vault", also: "unseal hashicorp", needsCfg: true, looks: true, open: openVault},

		// Logs
		{section: secLogs, group: "Logs", title: "Programs", desc: "What they write, live", action: "logs", also: "pods follow tail", needsCfg: true, looks: true, open: openPrograms},
		{section: secLogs, group: "Logs", title: "What happened", desc: "The last hour in Kubernetes", action: "events", also: "events warnings", needsCfg: true, looks: true, open: openEvents},
		{section: secLogs, group: "Logs", title: "What was done", desc: "From here, with all output", action: "history", also: "actions output", looks: true, open: openHistory},
		{section: secLogs, group: "Logs", title: "The last installation", desc: "Every line of it", action: "install-log", also: "install", looks: true, open: openLastInstall},

		// Settings
		{section: secSettings, group: "Settings", title: "Configuration", desc: "Everything that can be set", action: "config", also: "env edit password domain", open: openConfig},
		{section: secSettings, group: "Settings", title: "Earlier configurations", desc: "Compare, and go back to one", action: "versions", also: "history undo restore config", needsCfg: true, looks: true, open: openVersions},
		{section: secSettings, group: "Settings", title: "Domain at Cloudflare", desc: "Checks the token, you choose the domain", action: "cloudflare", also: "dns zone token tls", needsCfg: true, looks: true, open: openCloudflare},
		{section: secSettings, group: "Settings", title: "Log in with Authentik", desc: "An account for everyone who uses kubectl", action: "oidc", also: "oidc sso kubectl", needsCfg: true, looks: true, open: openOIDC},
		{section: secSettings, group: "Settings", title: "Language", desc: "German or English", action: "language", also: "deutsch sprache german english", looks: true, open: openLanguage},
		{section: secSettings, group: "Connect", title: "iPhone app", desc: "Address, code and how to add it", action: "mobile", also: "phone qr", needsCfg: true, looks: true, open: openMobile},
		{section: secSettings, group: "Connect", title: "Claude", desc: "Let it look after the cluster", action: "claude", also: "mcp ai assistant", needsCfg: true, looks: true, open: openClaude},
		{section: secSettings, group: "Connect", title: "Nautik", desc: "Another app, with full access", action: "nautik", also: "phone", needsCfg: true, danger: true, open: openNautik},
		{section: secSettings, group: "proxkube", title: "Move to another computer", desc: "All settings in one encrypted file", action: "transfer", also: "export import backup password", open: openTransfer},
		{section: secSettings, group: "proxkube", title: "Update proxkube", desc: "Load the newest version", action: "self-update", also: "version", open: openSelfUpdate},
		{section: secSettings, group: "proxkube", title: "Report", desc: "To look through, or to ask for help", action: "audit", also: "audit support", needsCfg: true, looks: true, open: openAudit},
		{section: secSettings, group: "proxkube", title: "About proxkube", desc: "Version and where the files are", action: "about", also: "version", looks: true, open: openAbout},
	}
}
