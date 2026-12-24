; Setup für proxkube Desktop (Inno Setup 6). Gebaut von .github/workflows/desktop.yml:
;   ISCC.exe /DAppVersion=1.2.3 /DSourceDir=<Ordner mit ProxkubeDesktop.exe> /DOutputDir=<Ziel> ProxkubeDesktop.iss
; Installation pro Benutzer (keine Admin-Rechte) nach %LOCALAPPDATA%\Programs\proxkube Desktop – dort kann sich die
; App auch selbst aktualisieren (Seite Updates). Einstellungen und Cluster-Konfigurationen (%APPDATA%\ProxkubeDesktop)
; bleiben bei der Deinstallation erhalten.

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef SourceDir
  #define SourceDir "..\..\out\ProxkubeDesktop"
#endif
#ifndef OutputDir
  #define OutputDir "..\..\out"
#endif

[Setup]
AppId={{C00DDA4A-8426-493D-A345-8F14E632100D}
AppName=proxkube Desktop
AppVersion={#AppVersion}
AppVerName=proxkube Desktop {#AppVersion}
AppPublisher=Marcel Schindel
AppPublisherURL=https://github.com/MarcelSchindel/proxkube
DefaultDirName={localappdata}\Programs\proxkube Desktop
DefaultGroupName=proxkube Desktop
DisableProgramGroupPage=yes
DisableDirPage=auto
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
OutputDir={#OutputDir}
OutputBaseFilename=ProxkubeDesktop-Setup
SetupIconFile=..\ProxkubeDesktop\Assets\ProxkubeDesktop.ico
UninstallDisplayIcon={app}\ProxkubeDesktop.exe
UninstallDisplayName=proxkube Desktop
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
; laufende App (auch im Infobereich) vor dem Überschreiben schließen
CloseApplications=force
RestartApplications=no

[Languages]
Name: "de"; MessagesFile: "compiler:Languages\German.isl"
Name: "en"; MessagesFile: "compiler:Default.isl"

[CustomMessages]
de.AutostartTask=Mit Windows starten (im Infobereich, für Benachrichtigungen und das Wartungsfenster)
en.AutostartTask=Start with Windows (in the notification area, for notifications and the maintenance window)
de.LaunchApp=proxkube Desktop starten
en.LaunchApp=Launch proxkube Desktop

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked
Name: "autostart"; Description: "{cm:AutostartTask}"; Flags: unchecked

[Files]
Source: "{#SourceDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\proxkube Desktop"; Filename: "{app}\ProxkubeDesktop.exe"
Name: "{autodesktop}\proxkube Desktop"; Filename: "{app}\ProxkubeDesktop.exe"; Tasks: desktopicon

[Registry]
; derselbe Eintrag wie der Schalter in den Einstellungen der App
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "proxkube Desktop"; ValueData: """{app}\ProxkubeDesktop.exe"" --tray"; Tasks: autostart
; beim Deinstallieren immer entfernen – auch wenn der Autostart später in der App eingeschaltet wurde
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: none; ValueName: "proxkube Desktop"; Flags: uninsdeletevalue

[Run]
Filename: "{app}\ProxkubeDesktop.exe"; Description: "{cm:LaunchApp}"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; Update-Zwischenstände der Selbstaktualisierung
Type: filesandordirs; Name: "{app}"
