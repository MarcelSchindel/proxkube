#!/usr/bin/env bash
# Erzeugt die winget-Manifeste (Schema 1.6) für proxkube Desktop: winget.sh <Setup.exe> <Zielordner>
# Benötigt VERSION und REPO (owner/name). Ergebnis: <Ziel>/…/*.yaml und winget-manifests.zip daneben.
# Veröffentlichen: Ordner manifests/m/MarcelSchindel/ProxkubeDesktop/<VERSION> per PR an microsoft/winget-pkgs
# (z. B. mit `wingetcreate submit`). Das geht nur, wenn das Setup öffentlich herunterladbar ist.
set -euo pipefail
setup="$1"; out="$2"
: "${VERSION:?}" "${REPO:?}"
id="MarcelSchindel.ProxkubeDesktop"
sha=$(sha256sum "$setup" | cut -d' ' -f1 | tr '[:lower:]' '[:upper:]')
url="https://github.com/${REPO}/releases/download/desktop-v${VERSION}/ProxkubeDesktop-Setup.exe"
dir="$out/manifests/m/MarcelSchindel/ProxkubeDesktop/$VERSION"
mkdir -p "$dir"

cat > "$dir/$id.yaml" <<YAML
PackageIdentifier: $id
PackageVersion: $VERSION
DefaultLocale: de-DE
ManifestType: version
ManifestVersion: 1.6.0
YAML

cat > "$dir/$id.installer.yaml" <<YAML
PackageIdentifier: $id
PackageVersion: $VERSION
MinimumOSVersion: 10.0.17763.0
InstallerType: inno
Scope: user
InstallModes:
- interactive
- silent
UpgradeBehavior: install
Installers:
- Architecture: x64
  InstallerUrl: $url
  InstallerSha256: $sha
ManifestType: installer
ManifestVersion: 1.6.0
YAML

cat > "$dir/$id.locale.de-DE.yaml" <<YAML
PackageIdentifier: $id
PackageVersion: $VERSION
PackageLocale: de-DE
Publisher: Marcel Schindel
PublisherUrl: https://github.com/MarcelSchindel
PackageName: proxkube Desktop
PackageUrl: https://github.com/${REPO}
License: MIT
LicenseUrl: https://github.com/${REPO}/blob/main/LICENSE
ShortDescription: Kubernetes-Cluster auf Proxmox einrichten und betreiben – mit Add-ons, Apps, Überwachung und Wartung.
Moniker: proxkube
Tags:
- kubernetes
- proxmox
- homelab
ManifestType: defaultLocale
ManifestVersion: 1.6.0
YAML

# zip fehlt in Git Bash (eigener Windows-Runner) – dann packt der Workflow per Compress-Archive
if command -v zip >/dev/null; then (cd "$out" && zip -qr ../winget-manifests.zip manifests); fi
find "$out" -name '*.yaml' -print
