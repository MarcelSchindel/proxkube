# Legt die Engine der App an: ProxkubeDesktop\Engine\{proxkube.exe, kubectl.exe, helm.exe}
#  - proxkube.exe wird aus diesem Repo gebaut (Go nötig)
#  - kubectl: aktuelle stabile Version von dl.k8s.io
#  - helm: neueste 3.x-Version (proxkube erwartet helm 3)
# Benutzt von .github/workflows/desktop.yml und build.cmd.
param(
    [string]$Version = "dev",
    [string]$Commit = ""
)
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
$root = Split-Path -Parent $PSScriptRoot
$engine = Join-Path $PSScriptRoot "ProxkubeDesktop\Engine"
New-Item -ItemType Directory -Force $engine | Out-Null

Write-Host "== proxkube.exe ($Version)"
if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw "Go fehlt - https://go.dev/dl/ installieren (oder winget install GoLang.Go)" }
$env:GOOS = "windows"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
Push-Location $root
try {
    go build -trimpath -ldflags "-s -w -X main.version=$Version -X main.commit=$Commit" -o (Join-Path $engine "proxkube.exe") ./cmd/proxkube
    if ($LASTEXITCODE -ne 0) { throw "go build fehlgeschlagen" }
} finally { Pop-Location }

$kv = (Invoke-RestMethod "https://dl.k8s.io/release/stable.txt").Trim()
Write-Host "== kubectl.exe ($kv)"
Invoke-WebRequest "https://dl.k8s.io/release/$kv/bin/windows/amd64/kubectl.exe" -OutFile (Join-Path $engine "kubectl.exe")

$headers = @{ "User-Agent" = "proxkube-desktop" }
if ($env:GITHUB_TOKEN) { $headers["Authorization"] = "Bearer $env:GITHUB_TOKEN" }
# 1. offizieller Zeiger von get.helm.sh (nutzt auch das get-helm-3-Skript), 2. GitHub-API, 3. feste Version
$hv = $null
try { $hv = (Invoke-RestMethod "https://get.helm.sh/helm3-latest-version" -TimeoutSec 30).ToString().Trim() } catch { Write-Host "helm3-latest-version: $_" }
if ($hv -notmatch '^v3\.\d+\.\d+$') {
    $hv = $null
    try {
        # erst in eine Variable: PowerShell 7 gibt ein JSON-Array sonst als ein einziges Objekt in die Pipeline
        $releases = Invoke-RestMethod "https://api.github.com/repos/helm/helm/releases?per_page=100" -Headers $headers -TimeoutSec 30
        $hv = ($releases | ForEach-Object { $_ } |
               Where-Object { $_.tag_name -match '^v3\.\d+\.\d+$' -and -not $_.prerelease -and -not $_.draft } |
               Sort-Object { [version]$_.tag_name.Substring(1) } -Descending |
               Select-Object -First 1).tag_name
    } catch { Write-Host "GitHub-API: $_" }
}
if (-not $hv) { $hv = "v3.22.2"; Write-Host "helm-Version nicht ermittelbar – nehme $hv" }
Write-Host "== helm.exe ($hv)"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("helm-" + [Guid]::NewGuid())
New-Item -ItemType Directory -Force $tmp | Out-Null
try {
    Invoke-WebRequest "https://get.helm.sh/helm-$hv-windows-amd64.zip" -OutFile (Join-Path $tmp "helm.zip")
    Expand-Archive (Join-Path $tmp "helm.zip") -DestinationPath $tmp
    Copy-Item (Join-Path $tmp "windows-amd64\helm.exe") (Join-Path $engine "helm.exe") -Force
} finally { Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue }

Get-ChildItem $engine | Format-Table Name, Length
