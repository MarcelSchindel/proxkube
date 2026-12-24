# Eigene GitHub-Runner in VMware Workstation

Zwei Skripte legen auf deinem PC je eine VM an, auf der die Workflows laufen statt bei GitHub.
Damit verbrauchen sie keine Actions-Minuten mehr:

| Skript | VM | Jobs | Repo-Variable |
|---|---|---|---|
| `New-RunnerVM.ps1` | Windows Server 2025, 8 GB RAM | Desktop-Build mit App-Tests und Setup | `WINDOWS_RUNNER` |
| `New-LinuxRunnerVM.ps1` | Ubuntu 24.04, 6 GB RAM | Go-Tests und Lint, CLI-Release, Desktop-Release, Dependabot-Merge | `LINUX_RUNNER` |

Jede Variable gilt für sich. Ist sie nicht gesetzt, läuft der Job wie bisher bei GitHub.

Beide VMs zusammen belegen etwa 14 GB RAM und je 4 vCPU. Mit 32 GB und einem aktuellen i5 (14. Gen.) bleibt
genug für den normalen Betrieb. Größe ändern: `-MemoryMB` und `-Cpus`.

**Windows Defender** auf dem Host sollte die VM-Ordner nicht scannen, sonst ist die Platte bei Builds
dauernd voll ausgelastet (einmal in PowerShell als Administrator):

```powershell
Add-MpPreference -ExclusionPath "$env:USERPROFILE\Documents\Virtual Machines"
Add-MpPreference -ExclusionProcess "vmware-vmx.exe"
```

## Linux-Runner (schnell, ohne ISO)

```powershell
Set-ExecutionPolicy -Scope Process Bypass
.\scripts\runner-vm\New-LinuxRunnerVM.ps1
```

Das Skript lädt das offizielle Ubuntu-Cloud-Image (etwa 600 MB) und prüft dessen SHA256. Dann wandelt es
das Image für Workstation um und baut eine cloud-init-CD mit einem frischen Registrierungs-Token. Danach
startet es die VM. Nach 5 bis 15 Minuten ist der Runner online. Die CD wird anschließend entfernt, denn sie
enthält das Token. Zuletzt setzt das Skript `LINUX_RUNNER=proxkube-linux`. Liegt auf deinem PC ein
SSH-Schlüssel (`~/.ssh/id_ed25519.pub`), kommst du mit `ssh runner@<IP>` in die VM. Einen Passwort-Login gibt es nicht.

Der Runner läuft als systemd-Dienst und startet mit der VM. Protokolle in der VM:
`/var/log/proxkube-runner-setup.log`, `journalctl -u 'actions.runner.*'`.

# Windows-Runner

## Was du brauchst

- **VMware Workstation 17** (Pro oder kostenlose Personal-Use-Version)
- **gh-CLI**: `winget install GitHub.cli`, danach `gh auth login` mit dem Konto, dem das Repo gehört
- **Windows Server 2025 ISO**. Die kostenlose Evaluation reicht (180 Tage, verlängerbar):
  <https://www.microsoft.com/evalcenter/evaluate-windows-server-2025> → ISO, Englisch
- etwa 8 GB RAM und 120 GB Platz für die VM (dünn bereitgestellt, belegt anfangs etwa 25 GB)

## Starten

In **Windows PowerShell** (nicht PowerShell 7), im Ordner des geklonten Repos:

```powershell
Set-ExecutionPolicy -Scope Process Bypass
.\scripts\runner-vm\New-RunnerVM.ps1 -IsoPath C:\ISO\WindowsServer2025.iso
```

Das Skript läuft 30 bis 60 Minuten und braucht keine Eingaben. Es

1. legt die VM an, mit einer Setup-CD, auf der `autounattend.xml` und die Skripte aus `guest\` liegen,
2. lässt Windows sich unbeaufsichtigt installieren. Danach richtet `guest\setup.ps1` VMware Tools,
   PowerShell 7, Git, Inno Setup, den Actions-Runner und die dauerhafte Anmeldung ein,
3. holt per `gh` ein einmaliges Registrierungs-Token und registriert den Runner mit dem Label `proxkube-win`,
4. entfernt die Setup-CD (sie enthält das Passwort) und setzt die Repo-Variable `WINDOWS_RUNNER=proxkube-win`.

Ab dann baut `desktop.yml` auf der VM. Das Passwort des VM-Kontos `runner` liegt verschlüsselt
(nur für dein Windows-Konto lesbar) in `runner-credential.xml` im VM-Ordner:

```powershell
(Import-Clixml "$HOME\Documents\Virtual Machines\proxkube-runner\runner-credential.xml").GetNetworkCredential().Password
```

## Betrieb

- **Die VMs müssen laufen, wenn gebaut wird.** Ist sie aus, wartet der Desktop-Job in der Warteschlange.
  Zum Autostart mit Windows zum Beispiel eine Aufgabenplanung „Bei Anmeldung“ anlegen:
  `"C:\Program Files (x86)\VMware\VMware Workstation\vmrun.exe" -T ws start "<Pfad>\proxkube-runner.vmx" nogui`
- **Zurück auf GitHubs Runner**: `gh variable delete WINDOWS_RUNNER -R MarcelSchindel/proxkube` (bzw. `LINUX_RUNNER`)
- **Der Runner aktualisiert sich selbst**, wenn GitHub eine neue Version verlangt.
- **Die Evaluation läuft nach 180 Tagen ab.** Verlängern geht in der VM mit `slmgr /rearm` (bis zu sechsmal),
  oder das Skript legt einfach eine neue VM an.
- **Fehlersuche**: In der VM liegen die Protokolle unter `C:\runner-setup\setup.log` und `register.log`.
  Die Runner-Ausgabe steht im Konsolenfenster von `run.cmd`.

## Sicherheit

Der Runner gehört nur zu diesem privaten Repo und führt dessen Workflows mit Administratorrechten aus.
Nimm ihn nicht für öffentliche Repos: Dort könnten Fremde über Pull Requests Code auf deinem PC ausführen.
