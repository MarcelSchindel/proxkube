using Microsoft.UI.Dispatching;
using Microsoft.UI.Xaml.Controls;

namespace ProxkubeDesktop.Core
{
    public enum ConnState { Unknown, Busy, Ok, Error }

    /// <summary>Gemeinsamer Zustand aller Seiten (Einstellungen, Prozess-Runner, letzter Cluster-Stand).</summary>
    public static class AppState
    {
        /// <summary>Programmversion (von GitHub Actions als 1.0.&lt;Build&gt; gesetzt).</summary>
        public static string Version => GitHubUpdate.Current.ToString();

        public static Config Cfg { get; private set; }
        /// <summary>Für sichtbare Aktionen (Installation, Add-ons, Wartung).</summary>
        public static StepRunner Main { get; private set; }
        public static DispatcherQueue Dq { get; private set; }
        public static MainWindow Window { get; set; }

        public static ClusterSnapshot Snapshot { get; private set; }
        public static DateTime SnapshotTime { get; private set; }
        public static bool Refreshing { get; private set; }
        public static ConnState Conn { get; private set; } = ConnState.Unknown;
        public static string ConnText { get; private set; } = "Nicht verbunden";

        public static event Action SnapshotChanged;
        public static event Action ConnectionChanged;
        public static event Action HistoryChanged;
        public static event Action ConfigChanged;
        /// <summary>Eine sichtbare Aktion hat begonnen oder ist fertig (Knöpfe sperren/freigeben).</summary>
        public static event Action BusyChanged;

        public static void Init(DispatcherQueue dq)
        {
            Dq = dq;
            Cfg = Config.Load();
            // Cluster-Konfigurationen mit Zugangsdaten nie im Klartext liegen lassen
            EnvFile.EncryptAll();
            Main = new StepRunner(dq);
        }

        /// <summary>Beispielcluster statt einer Abfrage (nur für Screenshots).</summary>
        internal static void ShowDemo(ClusterSnapshot s)
        {
            Snapshot = s;
            SnapshotTime = DateTime.Now;
            SetConn(ConnState.Ok, "Verbunden");
        }

        public static void SaveConfig()
        {
            try { Cfg.Save(); } catch (Exception ex) { Toast("Einstellungen konnten nicht gespeichert werden: " + ex.Message, InfoBarSeverity.Error); }
            ConfigChanged?.Invoke();
        }

        /// <summary>
        /// Cluster aktiv machen – samt seinem Proxmox-Host. Liegt er auf einem anderen Host (z. B. Hetzner), gingen Shell und
        /// Host-Abfragen sonst weiter an den vorherigen. SaveConfig ruft der Aufrufer auf.
        /// </summary>
        public static void UseCluster(string path)
        {
            if (!string.Equals(Cfg.ActiveConfig, path, StringComparison.OrdinalIgnoreCase)) Snapshot = null;   // gehört zum vorherigen Cluster
            Cfg.ActiveConfig = path;
            if (!File.Exists(path)) return;
            var env = Pk.ReadEnv(path);
            var host = env.GetValueOrDefault("PROXMOX_HOST", "");
            if (host.Length == 0) return;
            Cfg.Host = host;
            if (env.GetValueOrDefault("PROXMOX_USER", "") is { Length: > 0 } user) Cfg.User = user;
        }

        public static void Toast(string text, InfoBarSeverity sev = InfoBarSeverity.Informational) => Window?.ShowToast(text, sev);

        public static void SetConn(ConnState s, string text)
        {
            Conn = s;
            ConnText = text;
            ConnectionChanged?.Invoke();
        }

        public static void AddHistory(string name, bool ok, string log = "")
        {
            Cfg.History.Add(new HistoryEntry { Name = name, Date = DateTime.Now.ToString("dd.MM.yyyy HH:mm"), Ok = ok, Log = log ?? "" });
            if (Cfg.History.Count > 200) Cfg.History.RemoveRange(0, Cfg.History.Count - 200);
            Cfg.Save();   // ohne ConfigChanged – am Cluster hat sich nichts geändert
            HistoryChanged?.Invoke();
        }

        /// <summary>Protokolle der Aktionen: %LOCALAPPDATA%\ProxkubeDesktop\history, die letzten 100 bleiben.</summary>
        public static string HistoryDir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "ProxkubeDesktop", "history");

        static string SaveActionLog(string title, string text)
        {
            try
            {
                Directory.CreateDirectory(HistoryDir);
                var safe = new string(title.Select(ch => char.IsLetterOrDigit(ch) ? ch : '-').ToArray()).Trim('-');
                var path = Path.Combine(HistoryDir, $"{DateTime.Now:yyyyMMdd-HHmmss}-{(safe.Length > 40 ? safe[..40] : safe)}.log");
                // was nur einmal angezeigt wird, gehört nicht ins Protokoll
                File.WriteAllText(path, System.Text.RegularExpressions.Regex.Replace(text, @"(shown only now: ).+", "$1••••"));
                foreach (var old in Directory.GetFiles(HistoryDir, "*.log").OrderByDescending(f => f).Skip(100))
                    try { File.Delete(old); } catch { }
                return path;
            }
            catch { return ""; }
        }

        /// <summary>Prüft, ob proxkube laufen kann (Engine vorhanden, Cluster-Konfiguration angelegt); sonst Hinweis.</summary>
        public static bool EnsureReady()
        {
            if (!Pk.EngineOk)
            {
                Toast("proxkube.exe fehlt im Ordner Engine – bitte die App aus dem Release-ZIP neu entpacken.", InfoBarSeverity.Error);
                return false;
            }
            if (!Cfg.HasConfig)
            {
                Toast("Noch keine Cluster-Konfiguration – unter Konfiguration eine anlegen.", InfoBarSeverity.Warning);
                Window?.Navigate("config");
                return false;
            }
            return true;
        }

        /// <summary>Für direkte SSH-Zugriffe auf den Proxmox-Host (Shell, Verbindungstest).</summary>
        public static bool EnsureHost()
        {
            if (Cfg.Ready) return true;
            Toast(Cfg.HasHost ? "Kein SSH-Schlüssel eingerichtet – siehe Einstellungen." : "Bitte zuerst den Proxmox-Host in den Einstellungen eintragen.", InfoBarSeverity.Warning);
            return false;
        }

        /// <summary>
        /// Sichtbare Aktion starten: Ausgabe in console, Verlaufseintrag, Meldung am Ende.
        /// Rückgabe false, wenn schon etwas läuft.
        /// </summary>
        public static bool Run(string title, IList<Step> steps, Action<string> console, Action<bool> done = null, bool refreshAfter = true)
        {
            if (!EnsureReady()) return false;
            if (Main.Busy)
            {
                Toast("Es läuft gerade noch eine andere Aktion.", InfoBarSeverity.Warning);
                return false;
            }
            Main.Console = console;
            var log = new System.Text.StringBuilder();
            log.AppendLine($"# {title} · {DateTime.Now:dd.MM.yyyy HH:mm:ss} · {Path.GetFileName(Cfg.ActiveConfig)}");
            Main.Tap = l => { lock (log) log.AppendLine(l); };
            var started = Main.Start(steps, (ok, failedAt) =>
            {
                Main.Tap = null;
                string text;
                lock (log) text = log.AppendLine(ok ? "# fertig" : $"# FEHLER bei: {failedAt}").ToString();
                AddHistory(title, ok, SaveActionLog(title, text));
                Toast(ok ? title + ": fertig." : $"{title}: fehlgeschlagen ({failedAt}).", ok ? InfoBarSeverity.Success : InfoBarSeverity.Error);
                BusyChanged?.Invoke();
                done?.Invoke(ok);
                if (refreshAfter) RefreshSnapshot();
            });
            if (started) BusyChanged?.Invoke();
            else Main.Tap = null;
            return started;
        }

        public static bool Run(string title, string pkArgs, Action<string> console, Action<bool> done = null, bool refreshAfter = true) =>
            Run(title, new List<Step> { Pk.Step(title, pkArgs) }, console, done, refreshAfter);

        // ---------------------------------------------------------------- Cluster-Stand

        /// <summary>proxkube status + addon list (lokal) und Proxmox-Host per SSH abfragen (im Hintergrund).</summary>
        public static async void RefreshSnapshot(Action<bool> done = null)
        {
            if (Demo.On || !Pk.EngineOk || Refreshing) { done?.Invoke(false); return; }
            Refreshing = true;
            if (Conn != ConnState.Ok) SetConn(ConnState.Busy, "Verbinde …");
            SnapshotChanged?.Invoke();
            bool ok;
            var config = Cfg.ActiveConfig;
            try
            {
                var s = await Task.Run(Pk.Snapshot);
                if (config != Cfg.ActiveConfig)   // inzwischen umgeschaltet: Das Ergebnis gehört zum vorherigen Cluster
                {
                    Refreshing = false;
                    RefreshSnapshot(done);
                    return;
                }
                Snapshot = s;
                SnapshotTime = DateTime.Now;
                if (!Cfg.Ready) SetConn(ConnState.Error, "Einrichtung nötig");
                else if (!s.HostOk) SetConn(ConnState.Error, "Proxmox nicht erreichbar");
                else SetConn(ConnState.Ok, !s.ConfigOk ? "Verbunden · keine Konfiguration" : "Verbunden");
                ok = true;
            }
            catch (Exception ex)
            {
                SetConn(ConnState.Error, "Fehler");
                Toast("Abfrage fehlgeschlagen: " + ex.Message, InfoBarSeverity.Error);
                ok = false;
            }
            Refreshing = false;
            SnapshotChanged?.Invoke();
            done?.Invoke(ok);
        }

        /// <summary>Kurzer Verbindungstest zum Proxmox-Host (Ausgabe optional in eine Konsole).</summary>
        public static async Task<bool> TestConnection(Action<string> console = null)
        {
            if (!EnsureHost()) return false;
            SetConn(ConnState.Busy, "Prüfe Verbindung …");
            try
            {
                var txt = await Task.Run(() => Remote.Text("echo PKD_OK; uname -sr; pveversion 2>/dev/null | head -1", 20000));
                foreach (var l in txt.Split('\n').Where(l => l.Length > 0)) console?.Invoke(l);
                if (!txt.Contains("PKD_OK")) throw new Remote.RemoteException("Unerwartete Antwort");
                if (!txt.Contains("pve-manager")) console?.Invoke("Hinweis: pveversion nicht gefunden – ist das ein Proxmox-Host?");
                SetConn(ConnState.Ok, "Verbunden");
                return true;
            }
            catch (Exception ex)
            {
                console?.Invoke("FEHLER: " + ex.Message);
                SetConn(ConnState.Error, "Keine Verbindung");
                return false;
            }
        }
    }
}
