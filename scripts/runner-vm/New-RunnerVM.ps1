<#
.SYNOPSIS
    Legt in VMware Workstation eine Windows-VM als eigenen GitHub-Actions-Runner für proxkube an – vollautomatisch.

.DESCRIPTION
    1. erzeugt eine leere VM (SATA-Platte, NAT, BIOS) und eine Setup-CD mit autounattend.xml
    2. Windows installiert sich unbeaufsichtigt, danach richtet guest\setup.ps1 Werkzeuge ein
       (VMware Tools, PowerShell 7, Git, Inno Setup, Actions-Runner, dauerhafte Anmeldung)
    3. holt per gh-CLI ein Registrierungs-Token, registriert den Runner in der VM und startet ihn
    4. setzt die Repo-Variable WINDOWS_RUNNER – desktop.yml baut danach auf dieser VM statt auf GitHub

    Voraussetzungen auf diesem PC: VMware Workstation 17, gh-CLI (angemeldet: gh auth login),
    ein Windows-Server-2025-ISO (Evaluation reicht: https://www.microsoft.com/evalcenter/evaluate-windows-server-2025).
    In „Windows PowerShell“ (5.1) ausführen – nicht in PowerShell 7 (die ISO-Erzeugung braucht COM-Interop von 5.1).

.EXAMPLE
    .\New-RunnerVM.ps1 -IsoPath C:\ISO\WindowsServer2025.iso
#>
#Requires -Version 5.1
param(
    # Pfad zum Windows-Server-ISO (nicht nötig mit -Resume)
    [string]$IsoPath = "",
    [string]$Repo = "MarcelSchindel/proxkube",
    [string]$Name = "proxkube-runner",
    [string]$VmDir = (Join-Path ([Environment]::GetFolderPath("MyDocuments")) "Virtual Machines\proxkube-runner"),
    [int]$Cpus = 4,
    [int]$MemoryMB = 8192,
    [int]$DiskGB = 120,
    # Index im install.wim des ISOs: bei Server 2025 ist 4 = „Datacenter Evaluation (Desktopdarstellung)“
    [int]$ImageIndex = 4,
    [string]$Label = "proxkube-win",
    # VMware-Netz für NAT (Standard: aus vmnetnat.conf, meist vmnet8)
    [string]$VNet = "",
    [string]$TimeZone = "W. Europe Standard Time",
    [string]$Keyboard = "de-DE",
    # Repo-Variable nicht setzen (Workflows bleiben auf GitHub-Runnern)
    [switch]$NoSwitch,
    # Abgebrochenen Lauf fortsetzen (z. B. nach einem Neustart des PCs): VM nicht neu anlegen, sondern
    # starten, auf das Ende des Setups in der VM warten, Runner registrieren
    [switch]$Resume,
    # Runner ist schon registriert (z. B. von Hand) – nur noch Setup-CD entfernen, neu starten, Variable setzen
    [switch]$SkipRegister
)
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
if ($PSVersionTable.PSVersion.Major -ne 5) { throw "Bitte in Windows PowerShell starten (powershell.exe, nicht pwsh)." }

. (Join-Path $PSScriptRoot "common.ps1")

# ── Voraussetzungen ───────────────────────────────────────────────────────────────────────────
Step "Voraussetzungen prüfen"
$ws = Find-VMware
$vmrun = Join-Path $ws "vmrun.exe"
$vdisk = Join-Path $ws "vmware-vdiskmanager.exe"
$toolsIso = Join-Path $ws "windows.iso"
if (-not (Test-Path $toolsIso)) { Write-Warning "VMware-Tools-ISO fehlt ($toolsIso) – die Registrierung muss dann per Hand erfolgen." }
if (-not $Resume) {
    if (-not $IsoPath) { throw "Bitte -IsoPath angeben (oder -Resume, um einen abgebrochenen Lauf fortzusetzen)." }
    if (-not (Test-Path $IsoPath)) { throw "Windows-ISO nicht gefunden: $IsoPath" }
    $IsoPath = (Resolve-Path $IsoPath).Path
}
Assert-Gh $Repo
$vmx = Join-Path $VmDir "$Name.vmx"
Write-Host "VMware: $ws"
$setupIso = Join-Path $VmDir "runner-setup.iso"
if ($Resume) {
    Step "Abgebrochenen Lauf fortsetzen"
    if (-not (Test-Path $vmx)) { throw "Keine VM zum Fortsetzen unter $VmDir – ohne -Resume neu anlegen." }
    $cred = Import-Clixml (Join-Path $VmDir "runner-credential.xml")
    $user = $cred.UserName
    $password = $cred.GetNetworkCredential().Password
    if (-not ((Native { & $vmrun list }) -match [regex]::Escape($vmx))) {
        & $vmrun -T ws start $vmx nogui
        if ($LASTEXITCODE -ne 0) { throw "vmrun start fehlgeschlagen" }
        Write-Host "VM gestartet."
    } else { Write-Host "VM läuft bereits." }
} else {
Remove-StaleVm $vmrun $VmDir $vmx
Write-Host "ISO:    $IsoPath"

# ── Zugangsdaten ──────────────────────────────────────────────────────────────────────────────
Step "Zugangsdaten erzeugen"
$user = "runner"
$rand = New-Object System.Security.Cryptography.RNGCryptoServiceProvider
function RandChars($set, $n) {
    $b = New-Object byte[] $n; $rand.GetBytes($b)
    -join ($b | ForEach-Object { $set[$_ % $set.Length] })
}
# Groß, klein, Ziffer, Sonderzeichen – ohne XML-/Shell-kritische Zeichen
$password = (RandChars "ABCDEFGHJKLMNPQRSTUVWXYZ" 6) + (RandChars "abcdefghijkmnopqrstuvwxyz" 6) + (RandChars "23456789" 4) + (RandChars "-_=+" 2) + (RandChars "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789" 6)
New-Item -ItemType Directory -Force $VmDir | Out-Null
# nur für dieses Windows-Konto lesbar (DPAPI) – für Wartung: Import-Clixml runner-credential.xml
New-Object System.Management.Automation.PSCredential($user, (ConvertTo-SecureString $password -AsPlainText -Force)) |
    Export-Clixml (Join-Path $VmDir "runner-credential.xml")
Write-Host "Benutzer '$user', Passwort verschlüsselt in $VmDir\runner-credential.xml"

# ── Setup-CD ──────────────────────────────────────────────────────────────────────────────────
Step "Setup-CD (autounattend.xml + Skripte) bauen"
$stage = Join-Path $env:TEMP "proxkube-runner-cd"
Remove-Item $stage -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory $stage | Out-Null
Copy-Item (Join-Path $PSScriptRoot "guest\*.ps1") $stage
Copy-Item (Join-Path $stage "setup.ps1") (Join-Path $stage "proxkube-setup.ps1")
@{ user = $user; password = $password } | ConvertTo-Json | Set-Content (Join-Path $stage "runner.json") -Encoding UTF8

$arch = 'processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS" xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State"'
$unattend = @"
<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend">
  <settings pass="windowsPE">
    <component name="Microsoft-Windows-International-Core-WinPE" $arch>
      <SetupUILanguage><UILanguage>en-US</UILanguage></SetupUILanguage>
      <InputLocale>$Keyboard</InputLocale><SystemLocale>en-US</SystemLocale><UILanguage>en-US</UILanguage><UserLocale>de-DE</UserLocale>
    </component>
    <component name="Microsoft-Windows-Setup" $arch>
      <DiskConfiguration>
        <Disk wcm:action="add">
          <DiskID>0</DiskID><WillWipeDisk>true</WillWipeDisk>
          <CreatePartitions><CreatePartition wcm:action="add"><Order>1</Order><Type>Primary</Type><Extend>true</Extend></CreatePartition></CreatePartitions>
          <ModifyPartitions><ModifyPartition wcm:action="add"><Order>1</Order><PartitionID>1</PartitionID><Format>NTFS</Format><Label>Windows</Label><Letter>C</Letter><Active>true</Active></ModifyPartition></ModifyPartitions>
        </Disk>
      </DiskConfiguration>
      <ImageInstall><OSImage>
        <InstallFrom><MetaData wcm:action="add"><Key>/IMAGE/INDEX</Key><Value>$ImageIndex</Value></MetaData></InstallFrom>
        <InstallTo><DiskID>0</DiskID><PartitionID>1</PartitionID></InstallTo>
      </OSImage></ImageInstall>
      <UserData><AcceptEula>true</AcceptEula><FullName>$user</FullName><Organization>proxkube</Organization></UserData>
    </component>
  </settings>
  <settings pass="specialize">
    <component name="Microsoft-Windows-Shell-Setup" $arch>
      <ComputerName>$Name</ComputerName><TimeZone>$TimeZone</TimeZone>
    </component>
    <component name="Microsoft-Windows-TerminalServices-LocalSessionManager" $arch><fDenyTSConnections>false</fDenyTSConnections></component>
  </settings>
  <settings pass="oobeSystem">
    <component name="Microsoft-Windows-Shell-Setup" $arch>
      <OOBE><HideEULAPage>true</HideEULAPage><ProtectYourPC>3</ProtectYourPC><HideOnlineAccountScreens>true</HideOnlineAccountScreens></OOBE>
      <UserAccounts>
        <AdministratorPassword><Value>$password</Value><PlainText>true</PlainText></AdministratorPassword>
        <LocalAccounts><LocalAccount wcm:action="add">
          <Name>$user</Name><Group>Administrators</Group>
          <Password><Value>$password</Value><PlainText>true</PlainText></Password>
        </LocalAccount></LocalAccounts>
      </UserAccounts>
      <AutoLogon><Enabled>true</Enabled><Username>$user</Username><LogonCount>5</LogonCount>
        <Password><Value>$password</Value><PlainText>true</PlainText></Password></AutoLogon>
      <FirstLogonCommands>
        <SynchronousCommand wcm:action="add"><Order>1</Order>
          <CommandLine>reg add HKCU\Console /v QuickEdit /t REG_DWORD /d 0 /f</CommandLine>
          <Description>Kein Markieren-Modus: ein Klick ins Fenster würde das Setup anhalten</Description>
        </SynchronousCommand>
        <SynchronousCommand wcm:action="add"><Order>2</Order>
          <CommandLine>cmd /c "for %d in (D E F G H I J) do @if exist %d:\proxkube-setup.ps1 powershell -NoProfile -ExecutionPolicy Bypass -File %d:\proxkube-setup.ps1"</CommandLine>
          <Description>proxkube runner setup</Description>
        </SynchronousCommand>
      </FirstLogonCommands>
    </component>
  </settings>
</unattend>
"@
Set-Content (Join-Path $stage "autounattend.xml") $unattend -Encoding UTF8

New-IsoFromFolder $stage $setupIso "PKSETUP"
Remove-Item $stage -Recurse -Force
Write-Host "Setup-CD: $setupIso"

# ── VM anlegen ────────────────────────────────────────────────────────────────────────────────
Step "VM anlegen ($Cpus vCPU, $MemoryMB MB RAM, $DiskGB GB)"
$disk = Join-Path $VmDir "$Name.vmdk"
& $vdisk -c -s "${DiskGB}GB" -a ide -t 0 $disk | Out-Null
if ($LASTEXITCODE -ne 0) { throw "vmware-vdiskmanager konnte die Platte nicht anlegen" }
$lines = @(
    '.encoding = "UTF-8"', 'config.version = "8"', 'virtualHW.version = "19"',
    "displayName = `"$Name`"", 'guestOS = "windows2019srvnext-64"', 'firmware = "bios"',
    "numvcpus = `"$Cpus`"", "memsize = `"$MemoryMB`"", 'mem.hotadd = "TRUE"',
    'sata0.present = "TRUE"',
    'sata0:0.present = "TRUE"', "sata0:0.fileName = `"$Name.vmdk`"",
    'sata0:1.present = "TRUE"', 'sata0:1.deviceType = "cdrom-image"', "sata0:1.fileName = `"$IsoPath`"",
    'sata0:2.present = "TRUE"', 'sata0:2.deviceType = "cdrom-image"', "sata0:2.fileName = `"$setupIso`"",
    'tools.syncTime = "TRUE"', 'bios.bootOrder = "hdd,cdrom"', 'svga.autodetect = "TRUE"'
)
if (Test-Path $toolsIso) { $lines += 'sata0:3.present = "TRUE"', 'sata0:3.deviceType = "cdrom-image"', "sata0:3.fileName = `"$toolsIso`"" }
$lines += Get-VmxBaseLines
$lines += Get-NatNicLines "e1000e" $VNet
Write-Vmx $vmx $lines

Step "VM starten – Windows installiert sich jetzt selbst (20–40 Minuten)"
& $vmrun -T ws start $vmx nogui
if ($LASTEXITCODE -ne 0) { throw "vmrun start fehlgeschlagen" }
Write-Host "Zum Zuschauen: VMware Workstation öffnen → Datei → Öffnen → $vmx"
}

function GuestFile($path) {
    $o = Native { & $vmrun -T ws -gu $user -gp $password fileExistsInGuest $vmx $path 2>&1 }
    return ("$o" -match "file exists")
}
$deadline = (Get-Date).AddMinutes(120)
$started = Get-Date
while (-not (GuestFile "C:\runner-setup\ready.txt")) {
    if ((Get-Date) -gt $deadline) {
        throw "Nach 2 Stunden nicht fertig. In der VM C:\runner-setup\setup.log ansehen (Konsole in VMware Workstation)."
    }
    Write-Host ("  … {0:N0} min – warte auf Installation und Einrichtung" -f ((Get-Date) - $started).TotalMinutes)
    Start-Sleep -Seconds 60
}
Write-Host "Windows und Werkzeuge sind eingerichtet."

# ── Runner registrieren ───────────────────────────────────────────────────────────────────────
if (-not $SkipRegister) {
    Step "Runner bei GitHub registrieren ($Repo, Label $Label)"
    # Kein runProgramInGuest: per vmrun gestartete Programme laufen ohne Admin-Token (UAC) und scheiterten.
    # Stattdessen liegt das Token als Datei in der VM; die Runner-Aufgabe (beim Anmelden, volle Rechte)
    # registriert damit beim nächsten Start und löscht die Datei (guest\start-runner.ps1).
    $tokFile = Join-Path $env:TEMP "proxkube-runner-token.json"
    try {
        @{ url = "https://github.com/$Repo"; token = (Get-RunnerToken $Repo); name = $Name; labels = $Label } |
            ConvertTo-Json | Set-Content $tokFile -Encoding ASCII
        Native { & $vmrun -T ws -gu $user -gp $password CopyFileFromHostToGuest $vmx $tokFile "C:\runner-setup\token.json" }
        if ($LASTEXITCODE -ne 0) { throw "Token konnte nicht in die VM kopiert werden." }
    } finally { Remove-Item $tokFile -Force -ErrorAction SilentlyContinue }
}

Step "Neustart ohne Setup-CD – danach startet der Runner automatisch in der angemeldeten Sitzung"
# die Setup-CD enthält das Passwort – nach der Installation nicht mehr nötig
Restart-WithoutCd $vmrun $vmx "sata0:2" $setupIso
if (-not (Wait-RunnerOnline $Repo $Name 10)) { throw "Runner meldet sich nicht online – in der VM C:\runner-setup\register.log und die Aufgabe 'GitHub Actions Runner' prüfen." }
Write-Host "Runner '$Name' ist online."

if (-not $NoSwitch) {
    Step "Desktop-Builds auf die VM umstellen (Repo-Variable WINDOWS_RUNNER=$Label)"
    & gh variable set WINDOWS_RUNNER --body $Label -R $Repo
    if ($LASTEXITCODE -ne 0) { throw "Repo-Variable konnte nicht gesetzt werden." }
}

Write-Host ""
Write-Host "Fertig." -ForegroundColor Green
Write-Host "  VM:        $vmx (läuft ohne Fenster; autostarten: siehe README)"
Write-Host "  Runner:    https://github.com/$Repo/settings/actions/runners"
Write-Host "  Zurück auf GitHub-Runner: gh variable delete WINDOWS_RUNNER -R $Repo"
