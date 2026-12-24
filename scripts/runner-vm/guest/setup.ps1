# Läuft einmal beim ersten Anmelden in der Runner-VM (FirstLogonCommands aus autounattend.xml).
# Richtet Windows für unbeaufsichtigte Builds ein und installiert die Werkzeuge, die
# .github/workflows/desktop.yml auf dem Runner erwartet. Registriert wird der Runner danach von
# start-runner.ps1 (Runner-Aufgabe beim Anmelden) mit dem Token, das New-RunnerVM.ps1 in die VM legt.
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$dir = "C:\runner-setup"
New-Item -ItemType Directory -Force $dir | Out-Null
Start-Transcript -Path "$dir\setup.log" -Append | Out-Null
$src = Split-Path -Parent $MyInvocation.MyCommand.Path
Copy-Item "$src\*.ps1", "$src\runner.json" $dir -Force -ErrorAction SilentlyContinue
# Dateien von der Setup-CD sind schreibgeschützt – runner.json wird später überschrieben (Passwort entfernen)
Get-ChildItem $dir -File | ForEach-Object { $_.IsReadOnly = $false }
$cfg = Get-Content "$dir\runner.json" -Raw | ConvertFrom-Json
$headers = @{ "User-Agent" = "proxkube-runner-setup" }

function Get-File($url, $name) {
    $out = Join-Path $dir $name
    for ($i = 1; $i -le 5; $i++) {
        try {
            Remove-Item $out -Force -ErrorAction SilentlyContinue
            Invoke-WebRequest $url -OutFile $out -UseBasicParsing
            # Installer sind signiert: eine kaputte Datei (Abbruch, Plattenfehler unter Last) fällt hier auf
            if ($out -match '\.(exe|msi)$') {
                $sig = Get-AuthenticodeSignature $out
                if ($sig.Status -ne 'Valid') { throw "Signatur ungültig ($($sig.Status))" }
            }
            return $out
        }
        catch { Write-Host "Download $url fehlgeschlagen ($i/5): $_"; Start-Sleep -Seconds (10 * $i) }
    }
    throw "Download fehlgeschlagen: $url"
}
function Get-LatestAsset($repo, $pattern) {
    $rel = Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest" -Headers $headers
    $a = $rel.assets | Where-Object { $_.name -match $pattern } | Select-Object -First 1
    if (-not $a) { throw "kein Release-Asset $pattern in $repo" }
    return $a.browser_download_url
}

Write-Host "== Windows für Builds einrichten"
# kein Bildschirmschoner/Energiesparen: die GUI-Tests der App brauchen eine aktive Sitzung
powercfg /change monitor-timeout-ac 0; powercfg /change standby-timeout-ac 0; powercfg /setactive SCHEME_MIN
Set-ItemProperty "HKCU:\Control Panel\Desktop" -Name ScreenSaveActive -Value 0
# Server-Manager nicht bei jeder Anmeldung öffnen
Get-ScheduledTask -TaskName ServerManager -ErrorAction SilentlyContinue | Disable-ScheduledTask -ErrorAction SilentlyContinue | Out-Null
# Windows Update: nie neu starten, solange der Runner-Benutzer angemeldet ist
$wu = "HKLM:\SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate\AU"
New-Item -Force $wu | Out-Null
Set-ItemProperty $wu -Name NoAutoRebootWithLoggedOnUsers -Value 1 -Type DWord
# Defender scannt Build-Ordner nicht (sonst deutlich langsamer)
Add-MpPreference -ExclusionPath "C:\actions-runner", "$env:USERPROFILE\.nuget", "$env:LOCALAPPDATA\go-build", "C:\hostedtoolcache" -ErrorAction SilentlyContinue

# CD-Laufwerke ans Ende des Alphabets: actions/setup-go legt seinen Tool-Cache auf D: an, sobald es D: gibt
# (auf GitHubs Windows-Runnern eine Datenplatte) – hier wäre das die Windows-CD (EPERM beim Go-Setup)
$letter = [int][char]'Z'
Get-CimInstance Win32_Volume -Filter "DriveType=5" | ForEach-Object {
    Set-CimInstance -InputObject $_ -Property @{ DriveLetter = "$([char]$letter):" }
    $letter--
}

Write-Host "== VMware Tools (für die Steuerung durch das Host-Skript)"
if (Get-Service VMTools -ErrorAction SilentlyContinue) {
    Write-Host "schon installiert"
} else {
    # 1. von der Tools-CD (windows.iso aus Workstation), 2. aus dem Download-Archiv von VMware
    $tools = Get-CimInstance Win32_CDROMDrive | Where-Object { $_.Drive } | ForEach-Object {
        foreach ($f in "setup64.exe", "setup.exe") { Join-Path "$($_.Drive)\" $f }
    } | Where-Object { Test-Path $_ } | Select-Object -First 1
    if (-not $tools) {
        foreach ($base in "https://packages.vmware.com/tools/releases/latest/windows/x64/",
                          "https://packages-prod.broadcom.com/tools/releases/latest/windows/x64/") {
            try {
                $page = (Invoke-WebRequest $base -UseBasicParsing).Content
                if ($page -match '(VMware-tools-[\d.]+-\d+-x86_64\.exe)') { $tools = Get-File ($base + $Matches[1]) "vmware-tools.exe"; break }
            } catch { Write-Host "VMware-Tools-Download über $base nicht möglich: $_" }
        }
    }
    if ($tools) { Start-Process $tools -ArgumentList '/S /v "/qn REBOOT=R"' -Wait }
    else { Write-Host "VMware Tools nicht gefunden – Registrierung später per Hand (siehe README)." }
}

Write-Host "== PowerShell 7"
$msi = Get-File (Get-LatestAsset "PowerShell/PowerShell" 'win-x64\.msi$') "pwsh.msi"
Start-Process msiexec.exe -ArgumentList "/i `"$msi`" /qn ADD_PATH=1 ENABLE_PSREMOTING=0" -Wait

Write-Host "== Git (mit Git Bash für 'shell: bash')"
$git = Get-File (Get-LatestAsset "git-for-windows/git" '^Git-[\d.]+-64-bit\.exe$') "git.exe"
Start-Process $git -ArgumentList '/VERYSILENT /NORESTART /NOCANCEL /SP- /SUPPRESSMSGBOXES' -Wait
# bash.exe liegt in Git\bin – der Installer trägt nur Git\cmd in den Pfad ein ('shell: bash' → command not found).
# Der Runner übernimmt den Pfad bei der Registrierung (C:\actions-runner\.path), die kommt erst nach dem Neustart.
$gitBin = "$env:ProgramFiles\Git\bin"
$machinePath = [Environment]::GetEnvironmentVariable("Path", "Machine")
if ($machinePath -notlike "*$gitBin*") { [Environment]::SetEnvironmentVariable("Path", "$machinePath;$gitBin", "Machine") }

Write-Host "== Inno Setup 6 (Setup-Build)"
# Inno Setup 6 aus den GitHub-Releases von jrsoftware/issrc. „latest“ ist dort inzwischen Inno Setup 7
# (innosetup-7.x-x64.exe, anderer Installationsordner) – desktop.yml erwartet „Inno Setup 6\ISCC.exe“
function Get-InnoSetupUrl {
    $rels = Invoke-RestMethod "https://api.github.com/repos/jrsoftware/issrc/releases?per_page=50" -Headers $headers
    $a = $rels | ForEach-Object { $_ } | Where-Object { -not $_.prerelease } |
         ForEach-Object { $_.assets } | Where-Object { $_.name -match '^innosetup-6\.[\d.]+\.exe$' } |
         Select-Object -First 1
    if (-not $a) { throw "kein innosetup-6.x.exe in den Releases von jrsoftware/issrc" }
    return $a.browser_download_url
}
# kein Abbruch, wenn der Download scheitert: Runner und Anmeldung sind wichtiger – Inno Setup lässt sich
# nachinstallieren (Desktop-Build meldet sonst „ISCC.exe nicht gefunden“)
try {
    $inno = Get-File (Get-InnoSetupUrl) "innosetup.exe"
    Start-Process $inno -ArgumentList '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /ALLUSERS' -Wait
} catch {
    Write-Warning "Inno Setup nicht installiert: $_ – später per Hand von https://jrsoftware.org/isdl.php"
}

Write-Host "== GitHub Actions Runner"
$zip = Get-File (Get-LatestAsset "actions/runner" '^actions-runner-win-x64-[\d.]+\.zip$') "actions-runner.zip"
New-Item -ItemType Directory -Force "C:\actions-runner" | Out-Null
Expand-Archive $zip -DestinationPath "C:\actions-runner" -Force
# Die Registrierung startet das Host-Skript per vmrun – dort läuft das Konto ohne Admin-Token (UAC).
# Ohne eigene Schreibrechte scheiterte config.cmd (und schon das Log) mit Exitcode 1.
icacls "C:\actions-runner" /grant "$($cfg.user):(OI)(CI)M" /T /Q | Out-Null
icacls $dir /grant "$($cfg.user):(OI)(CI)M" /T /Q | Out-Null

Write-Host "== Dauerhafte Anmeldung (Sysinternals Autologon – Passwort als LSA-Geheimnis, nicht im Klartext)"
$al = Get-File "https://live.sysinternals.com/Autologon64.exe" "Autologon64.exe"
& $al $cfg.user $env:COMPUTERNAME $cfg.password /accepteula
# Passwort nicht länger als nötig auf der Platte
$cfg.password = ""
$cfg | ConvertTo-Json | Set-Content "$dir\runner.json"
Remove-Item "C:\Windows\Panther\unattend.xml", "C:\Windows\Panther\Unattend\unattend.xml" -Force -ErrorAction SilentlyContinue

Write-Host "== Runner bei jeder Anmeldung starten (interaktiv – die App-Tests brauchen einen Desktop)"
$action = New-ScheduledTaskAction -Execute "powershell.exe" -WorkingDirectory "C:\actions-runner" `
    -Argument "-NoProfile -ExecutionPolicy Bypass -File $dir\start-runner.ps1"
$trigger = New-ScheduledTaskTrigger -AtLogOn -User "$env:COMPUTERNAME\$($cfg.user)"
$principal = New-ScheduledTaskPrincipal -UserId "$env:COMPUTERNAME\$($cfg.user)" -LogonType Interactive -RunLevel Highest
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -AllowStartIfOnBatteries
Register-ScheduledTask -TaskName "GitHub Actions Runner" -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null

# Nach dem Neustart meldet ready.txt dem Host, dass VMware Tools laufen
$runOnce = "HKCU:\Software\Microsoft\Windows\CurrentVersion\RunOnce"
if (-not (Test-Path $runOnce)) { New-Item $runOnce | Out-Null }   # fehlt bei neuen Konten auf Windows Server
Set-ItemProperty $runOnce -Name proxkubeReady `
    -Value "cmd /c echo ok> C:\runner-setup\ready.txt"
Set-Content "$dir\setup-done.txt" (Get-Date -Format o)
Stop-Transcript | Out-Null
Restart-Computer -Force
