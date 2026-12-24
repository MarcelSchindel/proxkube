# Gemeinsame Helfer für New-RunnerVM.ps1 (Windows) und New-LinuxRunnerVM.ps1 – per Dot-Source geladen.
# Windows PowerShell 5.1.

function Step($t) { Write-Host ""; Write-Host "== $t" -ForegroundColor Cyan }

# Windows PowerShell 5.1 macht aus stderr eines Programms bei ErrorActionPreference=Stop einen Abbruch –
# für gh/vmrun, die Status auf stderr schreiben, kurz auf Continue stellen
function Native([scriptblock]$Block) {
    $old = $ErrorActionPreference; $ErrorActionPreference = "Continue"
    try { & $Block } finally { $ErrorActionPreference = $old }
}

# Installationsordner von VMware Workstation (mit vmrun.exe)
function Find-VMware {
    foreach ($k in "HKLM:\SOFTWARE\WOW6432Node\VMware, Inc.\VMware Workstation", "HKLM:\SOFTWARE\VMware, Inc.\VMware Workstation") {
        $p = (Get-ItemProperty $k -ErrorAction SilentlyContinue).InstallPath
        if ($p -and (Test-Path (Join-Path $p "vmrun.exe"))) { return $p }
    }
    $p = @("${env:ProgramFiles(x86)}\VMware\VMware Workstation", "$env:ProgramFiles\VMware\VMware Workstation") |
         Where-Object { Test-Path (Join-Path $_ "vmrun.exe") } | Select-Object -First 1
    if (-not $p) { throw "VMware Workstation nicht gefunden (vmrun.exe)." }
    return $p
}

# gh-CLI angemeldet und mit Admin-Rechten auf das Repo (Runner verwalten)?
function Assert-Gh($Repo) {
    if (-not (Get-Command gh -ErrorAction SilentlyContinue)) { throw "gh-CLI fehlt: winget install GitHub.cli, danach gh auth login" }
    Native { & gh auth status 2>&1 | Out-Null }
    if ($LASTEXITCODE -ne 0) { throw "gh ist nicht angemeldet: gh auth login" }
    Native { & gh api "repos/$Repo/actions/runners" 2>&1 | Out-Null }
    if ($LASTEXITCODE -ne 0) { throw "Kein Admin-Zugriff auf $Repo (Runner verwalten) – mit dem Repo-Besitzer anmelden." }
}

# Einmaliges Registrierungs-Token (eine Stunde gültig)
function Get-RunnerToken($Repo) {
    $t = Native { & gh api -X POST "repos/$Repo/actions/runners/registration-token" --jq ".token" }
    if ($LASTEXITCODE -ne 0 -or -not $t) { throw "Registrierungs-Token konnte nicht geholt werden." }
    return "$t".Trim()
}

# Wartet, bis der Runner $Name bei GitHub „online“ ist
function Wait-RunnerOnline($Repo, $Name, [int]$Minutes = 10) {
    $deadline = (Get-Date).AddMinutes($Minutes)
    while ((Get-Date) -lt $deadline) {
        $r = (Native { & gh api "repos/$Repo/actions/runners" }) | Out-String | ConvertFrom-Json
        if (@($r.runners | Where-Object { $_.name -eq $Name -and $_.status -eq "online" }).Count -gt 0) { return $true }
        Start-Sleep -Seconds 20
    }
    return $false
}

# Ordner als ISO (ISO 9660 + Joliet) schreiben – ohne Zusatzwerkzeuge, über IMAPI2
function New-IsoFromFolder($Folder, $Path, $Label) {
    if (-not ('ProxkubeIsoWriter' -as [type])) {
        Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.Runtime.InteropServices;
public static class ProxkubeIsoWriter {
    public static void Write(string path, object stream, int blockSize, int totalBlocks) {
        var src = (System.Runtime.InteropServices.ComTypes.IStream)stream;
        var buf = new byte[blockSize];
        IntPtr read = Marshal.AllocHGlobal(4);
        try {
            using (var o = File.Create(path)) {
                while (totalBlocks-- > 0) { src.Read(buf, blockSize, read); o.Write(buf, 0, Marshal.ReadInt32(read)); }
            }
        } finally { Marshal.FreeHGlobal(read); }
    }
}
'@
    }
    $fsi = New-Object -ComObject IMAPI2FS.MsftFileSystemImage
    $fsi.FileSystemsToCreate = 3
    $fsi.VolumeName = $Label
    $fsi.Root.AddTree($Folder, $false)
    $img = $fsi.CreateResultImage()
    [ProxkubeIsoWriter]::Write($Path, $img.ImageStream, $img.BlockSize, $img.TotalBlocks)
}

# .vmx ohne BOM schreiben – VMware liest sie sonst nicht
function Write-Vmx($Path, [string[]]$Lines) { [IO.File]::WriteAllLines($Path, $Lines) }

# VM sauber herunterfahren, eine CD aus der .vmx entfernen (z. B. Setup-CD mit Geheimnissen), wieder starten
function Restart-WithoutCd($vmrun, $vmx, $Device, $IsoPath) {
    & $vmrun -T ws stop $vmx soft | Out-Null
    for ($i = 0; $i -lt 60 -and ((Native { & $vmrun list }) -match [regex]::Escape($vmx)); $i++) { Start-Sleep -Seconds 5 }
    $rx = '^' + [regex]::Escape($Device) + '\.'
    Write-Vmx $vmx ([IO.File]::ReadAllLines($vmx) | Where-Object { $_ -notmatch $rx })
    Remove-Item $IsoPath -Force -ErrorAction SilentlyContinue
    & $vmrun -T ws start $vmx nogui
    if ($LASTEXITCODE -ne 0) { throw "vmrun start fehlgeschlagen" }
}

# Grundausstattung jeder .vmx: Speicher ohne Auslagerungsdatei, PCIe-Root-Ports (ohne sie startet die VM mit e1000e/vmxnet3 nicht:
# „No PCIe slot available for Ethernet0“), VMCI für die VMware-Tools-Steuerung, HPET
function Get-VmxBaseLines {
    $l = @('pciBridge0.present = "TRUE"', 'vmci0.present = "TRUE"', 'hpet0.present = "TRUE"',
        # Gast-RAM nicht in eine .vmem-Datei auslagern, nicht zurückgeben, nicht deduplizieren –
        # sonst schreibt VMware bei Builds dauernd auf die Platte des Hosts
        'mainMem.useNamedFile = "FALSE"', 'MemTrimRate = "0"', 'sched.mem.pshare.enable = "FALSE"')
    foreach ($n in 4..7) {
        $l += "pciBridge$n.present = `"TRUE`"", "pciBridge$n.virtualDev = `"pcieRootPort`"", "pciBridge$n.functions = `"8`""
    }
    return $l
}

# Das NAT-Netz von Workstation ist nicht immer VMnet8 (Netzwerk-Editor) – aus vmnetnat.conf lesen
function Get-NatVnet {
    $conf = Join-Path $env:ProgramData "VMware\vmnetnat.conf"
    if (Test-Path $conf) {
        $m = Select-String -Path $conf -Pattern '^\s*device\s*=\s*(vmnet\d+)\s*$' | Select-Object -First 1
        if ($m) { return $m.Matches[0].Groups[1].Value.ToLower() }
    }
    return "vmnet8"
}

# Netzwerkkarte im NAT-Netz
function Get-NatNicLines($VirtualDev, [string]$VNet) {
    if (-not $VNet) { $VNet = Get-NatVnet }
    Write-Host "Netz: NAT über $VNet"
    $l = @('ethernet0.present = "TRUE"', "ethernet0.virtualDev = `"$VirtualDev`"", 'ethernet0.addressType = "generated"')
    if ($VNet -eq "vmnet8") { $l += 'ethernet0.connectionType = "nat"' }
    else { $l += 'ethernet0.connectionType = "custom"', "ethernet0.vnet = `"$VNet`"" }
    return $l
}

# Reste eines abgebrochenen Versuchs entfernen – nur wenn die VM nicht läuft
function Remove-StaleVm($vmrun, $VmDir, $vmx) {
    if (-not (Test-Path $vmx)) { return }
    if ((Native { & $vmrun list }) -match [regex]::Escape($vmx)) {
        throw "Die VM $vmx läuft noch – erst in VMware ausschalten (oder -Name/-VmDir ändern)."
    }
    Write-Host "Entferne Reste eines früheren Versuchs: $VmDir"
    Remove-Item $VmDir -Recurse -Force
}
