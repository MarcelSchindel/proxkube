using System.Text.Json;
using System.Text.Json.Nodes;

namespace ProxkubeDesktop.Core
{
    public class HistoryEntry
    {
        public string Name { get; set; } = "";
        public string Date { get; set; } = "";
        public bool Ok { get; set; }
        /// <summary>Pfad zum Protokoll der Ausgabe (leer bei älteren Einträgen).</summary>
        public string Log { get; set; } = "";
    }

    /// <summary>Einstellungen in %APPDATA%\ProxkubeDesktop\config.json.</summary>
    public class Config
    {
        public static string Dir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), "ProxkubeDesktop");
        public static string FilePath => Path.Combine(Dir, "config.json");

        /// <summary>Ordner mit den Cluster-Konfigurationen (*.env) auf diesem PC.</summary>
        public static string ClustersDir => Path.Combine(Dir, "clusters");

        /// <summary>IP/Name des Proxmox-Hosts (wird in die aktive Konfiguration als PROXMOX_HOST übernommen).</summary>
        public string Host { get; set; } = "";
        public string User { get; set; } = "root";
        /// <summary>SSH-Schlüssel der App – proxkube nutzt ihn für Proxmox und die Cluster-VMs (PROXMOX_SSH_KEY).</summary>
        public string Key { get; set; } = Path.Combine(Dir, "id_proxkube");
        /// <summary>Aktive Cluster-Konfiguration (.env) auf diesem PC – wird jedem proxkube-Aufruf als --config mitgegeben.</summary>
        public string ActiveConfig { get; set; } = Path.Combine(ClustersDir, "homelab.env");
        /// <summary>GitHub-Repo mit den Releases der App.</summary>
        public string GitHubRepo { get; set; } = "MarcelSchindel/proxkube";
        /// <summary>Lese-Token (nur für private Repos). Mit DPAPI (nur dieser Windows-Benutzer) verschlüsselt gespeichert.</summary>
        public string GitHubToken { get; set; } = "";
        /// <summary>Design: "dark", "light" oder "system".</summary>
        public string Theme { get; set; } = "dark";
        /// <summary>Sprache der Oberfläche: "de", "en" oder "" (wie Windows).</summary>
        public string Language { get; set; } = "";
        /// <summary>Einrichtungs-Assistent abgeschlossen.</summary>
        public bool SetupDone { get; set; }
        /// <summary>Windows-Benachrichtigungen bei Problemen (Pod abgestürzt, Vault versiegelt, Speicher knapp).</summary>
        public bool Notify { get; set; } = true;
        /// <summary>Schließen-Knopf versteckt das Fenster in den Infobereich, die Überwachung läuft weiter.</summary>
        public bool CloseToTray { get; set; } = true;
        /// <summary>Vor Add-on-Installation/-Upgrade und Kubernetes-Upgrade einen VM-Snapshot anlegen.</summary>
        public bool SnapshotBeforeRisky { get; set; } = true;
        /// <summary>Wartungsfenster: Wochentag (0 = Sonntag) und Stunde, in der die App die Wartung startet.</summary>
        public bool MaintEnabled { get; set; }
        public int MaintDay { get; set; }
        public int MaintHour { get; set; } = 3;
        /// <summary>Im Wartungsfenster auch Add-ons mit neuer Chart-Version aktualisieren.</summary>
        public bool MaintUpdates { get; set; }
        /// <summary>Zeitpunkt der letzten Wartung (ISO), damit ein Fenster nur einmal läuft.</summary>
        public string MaintLastRun { get; set; } = "";
        public List<HistoryEntry> History { get; set; } = new();

        public string Target => $"{User}@{Host}";
        public bool HasHost => !string.IsNullOrWhiteSpace(Host);
        public bool HasKey => !string.IsNullOrWhiteSpace(Key) && File.Exists(Key);
        public bool Ready => HasHost && HasKey;
        /// <summary>Clustername aus dem Dateinamen der Konfiguration (nur Anzeige, bis der Host ihn liefert).</summary>
        public string ConfigLabel => Path.GetFileNameWithoutExtension(ActiveConfig);
        public bool HasConfig => File.Exists(ActiveConfig);

        public static Config Load()
        {
            var c = new Config();
            try
            {
                if (!File.Exists(FilePath)) return c;
                if (JsonNode.Parse(File.ReadAllText(FilePath)) is not JsonObject o) return c;
                c.Host = Str(o, "Host", c.Host);
                c.User = Str(o, "User", c.User);
                c.Key = Str(o, "Key", c.Key);
                c.ActiveConfig = Str(o, "ActiveConfig", c.ActiveConfig);
                c.GitHubRepo = Str(o, "GitHubRepo", c.GitHubRepo);
                // Das Repo ist umgezogen (öffentlich, ohne alte Historie): gespeicherte alte Adresse übernehmen
                if (c.GitHubRepo.Trim().Trim('/').Equals("MarcelSchindel/proxkube-go", StringComparison.OrdinalIgnoreCase))
                    c.GitHubRepo = "MarcelSchindel/proxkube";
                c.GitHubToken = Unprotect(Str(o, "GitHubTokenEnc", ""));
                c.Theme = Str(o, "Theme", c.Theme);
                c.Language = Str(o, "Language", "");
                c.SetupDone = Str(o, "SetupDone", "0") != "0";
                c.Notify = Str(o, "Notify", "1") != "0";
                c.CloseToTray = Str(o, "CloseToTray", "1") != "0";
                c.SnapshotBeforeRisky = Str(o, "SnapshotBeforeRisky", "1") != "0";
                c.MaintEnabled = Str(o, "MaintEnabled", "0") != "0";
                c.MaintDay = int.TryParse(Str(o, "MaintDay", "0"), out var md) ? md : 0;
                c.MaintHour = int.TryParse(Str(o, "MaintHour", "3"), out var mh) ? mh : 3;
                c.MaintUpdates = Str(o, "MaintUpdates", "0") != "0";
                c.MaintLastRun = Str(o, "MaintLastRun", "");
                if (o["History"] is JsonArray arr)
                    foreach (var e in arr)
                        if (e is JsonObject eo)
                        {
                            var h = new HistoryEntry { Name = Str(eo, "Name", "?"), Date = Str(eo, "Date", ""), Log = Str(eo, "Log", "") };
                            try { h.Ok = eo["Ok"]?.GetValue<bool>() ?? false; } catch { }
                            c.History.Add(h);
                        }
            }
            catch
            {
                // kaputte Datei -> Standardwerte
            }
            return c;
        }

        public void Save()
        {
            Directory.CreateDirectory(Dir);
            var o = new JsonObject
            {
                ["Host"] = Host,
                ["User"] = User,
                ["Key"] = Key,
                ["ActiveConfig"] = ActiveConfig,
                ["GitHubRepo"] = GitHubRepo,
                ["GitHubTokenEnc"] = Protect(GitHubToken),
                ["Theme"] = Theme,
                ["Language"] = Language,
                ["SetupDone"] = SetupDone ? "1" : "0",
                ["Notify"] = Notify ? "1" : "0",
                ["CloseToTray"] = CloseToTray ? "1" : "0",
                ["SnapshotBeforeRisky"] = SnapshotBeforeRisky ? "1" : "0",
                ["MaintEnabled"] = MaintEnabled ? "1" : "0",
                ["MaintDay"] = MaintDay.ToString(),
                ["MaintHour"] = MaintHour.ToString(),
                ["MaintUpdates"] = MaintUpdates ? "1" : "0",
                ["MaintLastRun"] = MaintLastRun,
            };
            var arr = new JsonArray();
            foreach (var e in History.TakeLast(100))
                arr.Add(new JsonObject { ["Name"] = e.Name, ["Date"] = e.Date, ["Ok"] = e.Ok, ["Log"] = e.Log });
            o["History"] = arr;
            File.WriteAllText(FilePath, o.ToJsonString(new JsonSerializerOptions { WriteIndented = true }));
        }

        static string Protect(string plain)
        {
            if (string.IsNullOrEmpty(plain)) return "";
            try
            {
                var b = System.Security.Cryptography.ProtectedData.Protect(System.Text.Encoding.UTF8.GetBytes(plain), null,
                    System.Security.Cryptography.DataProtectionScope.CurrentUser);
                return Convert.ToBase64String(b);
            }
            catch { return ""; }
        }

        static string Unprotect(string enc)
        {
            if (string.IsNullOrEmpty(enc)) return "";
            try
            {
                var b = System.Security.Cryptography.ProtectedData.Unprotect(Convert.FromBase64String(enc), null,
                    System.Security.Cryptography.DataProtectionScope.CurrentUser);
                return System.Text.Encoding.UTF8.GetString(b);
            }
            catch { return ""; }
        }

        static string Str(JsonObject o, string k, string def)
        {
            try
            {
                var v = o[k];
                if (v == null) return def;
                var s = v.GetValue<string>();
                return string.IsNullOrEmpty(s) ? def : s;
            }
            catch { return def; }
        }
    }
}
