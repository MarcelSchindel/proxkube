<#
.SYNOPSIS
    Legt in VMware Workstation eine Ubuntu-VM als Linux-Runner für proxkube an – vollautomatisch, ohne Installation.

.DESCRIPTION
    1. lädt das offizielle Ubuntu-24.04-Cloud-Image (VMDK, mit SHA256-Prüfung) und wandelt es für Workstation um
    2. baut eine cloud-init-CD (NoCloud, Label „cidata“): Benutzer, Pakete (Go-Tests mit -race brauchen gcc),
       gh-CLI, Actions-Runner als systemd-Dienst – registriert mit einem frischen Token
    3. startet die VM, wartet bis der Runner „online“ ist, entfernt die cloud-init-CD (enthält das Token)
    4. setzt die Repo-Variable LINUX_RUNNER – Tests, Lint und Releases laufen danach auf dieser VM

    Voraussetzungen: VMware Workstation 17, gh-CLI (angemeldet). Kein ISO nötig.
    In „Windows PowerShell“ (5.1) ausführen.

.EXAMPLE
    .\New-LinuxRunnerVM.ps1
#>
#Requires -Version 5.1
param(
    [string]$Repo = "MarcelSchindel/proxkube",
    [string]$Name = "proxkube-linux-runner",
    [string]$VmDir = (Join-Path ([Environment]::GetFolderPath("MyDocuments")) "Virtual Machines\proxkube-linux-runner"),
    [int]$Cpus = 4,
    [int]$MemoryMB = 6144,
    [int]$DiskGB = 60,
    [string]$Label = "proxkube-linux",
    # VMware-Netz für NAT (Standard: aus vmnetnat.conf, meist vmnet8)
    [string]$VNet = "",
    [string]$ImageUrl = "https://cloud-images.ubuntu.com/noble/current",
    [switch]$NoSwitch
)
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
if ($PSVersionTable.PSVersion.Major -ne 5) { throw "Bitte in 'Windows PowerShell' starten (powershell.exe, nicht pwsh)." }
. (Join-Path $PSScriptRoot "common.ps1")

Step "Voraussetzungen prüfen"
$ws = Find-VMware
$vmrun = Join-Path $ws "vmrun.exe"
$vdisk = Join-Path $ws "vmware-vdiskmanager.exe"
Assert-Gh $Repo
$vmx = Join-Path $VmDir "$Name.vmx"
Remove-StaleVm $vmrun $VmDir $vmx
New-Item -ItemType Directory -Force $VmDir | Out-Null
Write-Host "VMware: $ws"

# ── Ubuntu-Cloud-Image ────────────────────────────────────────────────────────────────────────
Step "Ubuntu 24.04 Cloud-Image laden (ca. 600 MB)"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$imgName = "noble-server-cloudimg-amd64.vmdk"
$download = Join-Path $VmDir $imgName
Invoke-WebRequest "$ImageUrl/$imgName" -OutFile $download -UseBasicParsing
$sumsFile = Join-Path $VmDir "SHA256SUMS"
Invoke-WebRequest "$ImageUrl/SHA256SUMS" -OutFile $sumsFile -UseBasicParsing
$want = (Get-Content $sumsFile | Where-Object { $_ -match [regex]::Escape($imgName) + '$' } | Select-Object -First 1) -replace '\s.*$', ''
$have = (Get-FileHash $download -Algorithm SHA256).Hash
Remove-Item $sumsFile -Force
if (-not $want -or $have -ne $want.ToUpper()) { throw "SHA256 des Images stimmt nicht ($have vs. $want)." }
Write-Host "SHA256 ok"

Step "Platte für Workstation umwandeln und auf $DiskGB GB vergrößern"
$disk = Join-Path $VmDir "$Name.vmdk"
# das Cloud-Image ist „streamOptimized“ – Workstation braucht eine normale, wachsende Platte
& $vdisk -r $download -t 0 $disk | Out-Null
if ($LASTEXITCODE -ne 0) { throw "vmware-vdiskmanager -r fehlgeschlagen" }
& $vdisk -x "${DiskGB}GB" $disk | Out-Null
if ($LASTEXITCODE -ne 0) { throw "vmware-vdiskmanager -x fehlgeschlagen" }
Remove-Item $download -Force

# ── cloud-init ────────────────────────────────────────────────────────────────────────────────
Step "cloud-init-CD bauen"
$token = Get-RunnerToken $Repo
$sshKey = ""
foreach ($k in "$HOME\.ssh\id_ed25519.pub", "$HOME\.ssh\id_rsa.pub") {
    if (Test-Path $k) { $sshKey = (Get-Content $k -Raw).Trim(); break }
}
$sshBlock = ""
if ($sshKey) { $sshBlock = "    ssh_authorized_keys:`n      - $sshKey`n" }

$setup = @'
#!/bin/bash
# Richtet den GitHub-Actions-Runner ein (läuft einmal per cloud-init)
set -euo pipefail
exec > >(tee -a /var/log/proxkube-runner-setup.log) 2>&1
# gh-CLI (Dependabot-Merge-Workflow)
install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg -o /etc/apt/keyrings/githubcli-archive-keyring.gpg
echo "deb [arch=amd64 signed-by=/etc/apt/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" > /etc/apt/sources.list.d/github-cli.list
apt-get update -qq && apt-get install -y -qq gh
# Runner
ver=$(curl -fsSL https://api.github.com/repos/actions/runner/releases/latest | jq -r .tag_name | sed 's/^v//')
install -d -o runner -g runner /home/runner/actions-runner
cd /home/runner/actions-runner
curl -fsSL "https://github.com/actions/runner/releases/download/v${ver}/actions-runner-linux-x64-${ver}.tar.gz" | sudo -u runner tar xz
./bin/installdependencies.sh
sudo -u runner ./config.sh --unattended --replace --url "https://github.com/__REPO__" --token "__TOKEN__" \
  --name "__NAME__" --labels "__LABEL__" --work _work
./svc.sh install runner
./svc.sh start
# das (einmalige) Token nicht auf der Platte lassen
rm -f /var/lib/cloud/instance/user-data.txt* /var/lib/cloud/instance/scripts/runcmd "$0"
echo ok > /var/lib/proxkube-runner-ready
'@
$setup = $setup.Replace("__REPO__", $Repo).Replace("__TOKEN__", $token).Replace("__NAME__", $Name).Replace("__LABEL__", $Label)
$setupIndented = ($setup -split "`r?`n" | ForEach-Object { "      $_" }) -join "`n"

$userData = @"
#cloud-config
hostname: $Name
users:
  - name: runner
    shell: /bin/bash
    groups: [sudo]
    sudo: "ALL=(ALL) NOPASSWD:ALL"
    lock_passwd: true
$sshBlock
package_update: true
package_upgrade: true
packages: [open-vm-tools, build-essential, git, curl, jq, zip, unzip, ca-certificates]
write_files:
  # Platten-Timeout 180 s für alle Platten (Host kann unter Last kurz langsam sein)
  - path: /etc/udev/rules.d/99-proxkube-disk-timeout.rules
    content: |
      ACTION=="add|change", SUBSYSTEM=="block", KERNEL=="sd[a-z]", RUN+="/bin/sh -c 'echo 180 > /sys/block/%k/device/timeout'"
  - path: /opt/proxkube-runner-setup.sh
    permissions: "0700"
    content: |
$setupIndented
runcmd:
  - [sh, -c, "for t in /sys/block/sd*/device/timeout; do echo 180 > `$t; done"]
  - [bash, /opt/proxkube-runner-setup.sh]
"@

$stage = Join-Path $env:TEMP "proxkube-linux-cidata"
Remove-Item $stage -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory $stage | Out-Null
$utf8 = New-Object System.Text.UTF8Encoding($false)   # ohne BOM, mit LF – cloud-init/bash vertragen kein CRLF
[IO.File]::WriteAllText((Join-Path $stage "user-data"), ($userData -replace "`r`n", "`n"), $utf8)
[IO.File]::WriteAllText((Join-Path $stage "meta-data"), "instance-id: $Name-$(Get-Date -Format yyyyMMddHHmmss)`nlocal-hostname: $Name`n", $utf8)
$seedIso = Join-Path $VmDir "cidata.iso"
New-IsoFromFolder $stage $seedIso "cidata"
Remove-Item $stage -Recurse -Force
$token = $null

# ── VM ────────────────────────────────────────────────────────────────────────────────────────
Step "VM anlegen und starten ($Cpus vCPU, $MemoryMB MB RAM)"
$lines = @(
    '.encoding = "UTF-8"', 'config.version = "8"', 'virtualHW.version = "19"',
    "displayName = `"$Name`"", 'guestOS = "ubuntu-64"', 'firmware = "bios"',
    "numvcpus = `"$Cpus`"", "memsize = `"$MemoryMB`"",
    # Platte am paravirtuellen SCSI-Controller: dafür setzt open-vm-tools in Linux 180 s Timeout statt 30 s –
    # unter Last auf dem Host (z. B. eine Windows-Installation daneben) gab es mit SATA sonst I/O-Fehler
    'scsi0.present = "TRUE"', 'scsi0.virtualDev = "pvscsi"',
    'scsi0:0.present = "TRUE"', "scsi0:0.fileName = `"$Name.vmdk`"",
    'sata0.present = "TRUE"',
    'sata0:1.present = "TRUE"', 'sata0:1.deviceType = "cdrom-image"', "sata0:1.fileName = `"$seedIso`"",
    'tools.syncTime = "TRUE"', 'serial0.present = "FALSE"'
)
$lines += Get-VmxBaseLines
$lines += Get-NatNicLines "vmxnet3" $VNet
Write-Vmx $vmx $lines
& $vmrun -T ws start $vmx nogui
if ($LASTEXITCODE -ne 0) { throw "vmrun start fehlgeschlagen" }

Step "Warten, bis cloud-init den Runner registriert hat (5–15 Minuten)"
if (-not (Wait-RunnerOnline $Repo $Name 30)) {
    throw "Runner nach 30 Minuten nicht online. In der VM /var/log/proxkube-runner-setup.log und /var/log/cloud-init-output.log ansehen."
}
Write-Host "Runner '$Name' ist online."

Step "cloud-init-CD entfernen (sie enthält das Token) und neu starten"
Restart-WithoutCd $vmrun $vmx "sata0:1" $seedIso
if (-not (Wait-RunnerOnline $Repo $Name 10)) { throw "Runner kommt nach dem Neustart nicht wieder online." }

if (-not $NoSwitch) {
    Step "Linux-Jobs auf die VM umstellen (Repo-Variable LINUX_RUNNER=$Label)"
    & gh variable set LINUX_RUNNER --body $Label -R $Repo
    if ($LASTEXITCODE -ne 0) { throw "Repo-Variable konnte nicht gesetzt werden." }
}

Write-Host ""
Write-Host "Fertig." -ForegroundColor Green
Write-Host "  VM:     $vmx (läuft ohne Fenster)"
if ($sshKey) { Write-Host "  SSH:    in VMware die IP ablesen, dann ssh runner@<IP>" }
Write-Host "  Zurück auf GitHub-Runner: gh variable delete LINUX_RUNNER -R $Repo"
