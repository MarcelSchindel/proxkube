using System.Text.Json;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Wartungsfenster: einmal pro Woche zur eingestellten Stunde (die App muss laufen – der Infobereich genügt):
    /// VM-Snapshot, etcd-Snapshot + Test-Wiederherstellung, Kubernetes-Zertifikate erneuern, wenn sie in weniger als
    /// 30 Tagen ablaufen, und auf Wunsch Add-on-Updates. Ergebnis als Benachrichtigung und im Verlauf (mit Protokoll).
    /// </summary>
    public static class Maintenance
    {
        static bool _running;

        public static string[] Days = { "Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag" };

        public static DateTime? LastRun =>
            DateTime.TryParse(AppState.Cfg.MaintLastRun, null, System.Globalization.DateTimeStyles.RoundtripKind, out var t) ? t : null;

        /// <summary>Nächster Termin (lokale Zeit).</summary>
        public static DateTime Next()
        {
            var c = AppState.Cfg;
            var now = DateTime.Now;
            var d = now.Date.AddHours(c.MaintHour);
            while ((int)d.DayOfWeek != c.MaintDay || d <= now) d = d.AddDays(1);
            return d;
        }

        /// <summary>Vom ClusterWatch-Takt aufgerufen: startet die Wartung, wenn das Fenster offen ist und sie diese Woche noch nicht lief.</summary>
        public static void Tick()
        {
            var c = AppState.Cfg;
            if (!c.MaintEnabled || _running) return;
            var now = DateTime.Now;
            if ((int)now.DayOfWeek != c.MaintDay || now.Hour != c.MaintHour) return;
            if (LastRun is { } last && now - last < TimeSpan.FromHours(20)) return;
            if (!Pk.EngineOk || !c.Ready || !c.HasConfig || AppState.Main.Busy) return;
            RunNow(automatic: true);
        }

        public static async void RunNow(bool automatic = false)
        {
            if (_running) return;
            _running = true;
            try
            {
                var c = AppState.Cfg;
                var steps = new List<Step>();
                var snap = $"pre-wartung-{DateTime.Now:yyMMdd-HHmm}";
                steps.Add(Pk.JobStep("VM-Snapshot " + snap, "snap", $"vm-snap create {snap} --keep-pre 3"));
                steps.Add(Pk.JobStep("etcd-Snapshot", "maint", "etcd-snap create"));
                steps.Add(Pk.JobStep("etcd-Snapshot testen", "maint", "etcd-snap verify"));
                if (ClusterWatch.Certs?.Any(x => x.Kind == "kubeadm" && x.Days >= 0 && x.Days < 30) == true)
                    steps.Add(Pk.JobStep("Kubernetes-Zertifikate erneuern", "maint", "cert-rotate --yes"));
                var upgraded = new List<string>();
                if (c.MaintUpdates)
                {
                    var (code, json) = await Task.Run(() => Pk.RunQuick("addon-outdated", 300000));
                    var start = json.IndexOf('{');
                    if (code == 0 && start >= 0)
                    {
                        using var doc = JsonDocument.Parse(json.Substring(start));
                        foreach (var a in doc.RootElement.GetProperty("addons").EnumerateArray())
                            if (a.TryGetProperty("outdated", out var o) && o.ValueKind == JsonValueKind.True)
                                upgraded.Add(a.GetProperty("addon").GetString() ?? "");
                    }
                    foreach (var name in upgraded.Where(n => n.Length > 0))
                        steps.Add(Pk.JobStep("Add-on aktualisieren: " + name, "addon", $"addon upgrade {name}"));
                    // Apps nur mit Rückweg: ohne eingerichtete Sicherung bleiben sie, wie sie sind
                    try
                    {
                        if (HetznerApi.B(await Rows.Json("app-backup status --json"), "on"))
                            foreach (var a in (await Rows.Json("app updates --json", 300000)).EnumerateArray().Where(a => HetznerApi.B(a, "new")))
                            {
                                var name = HetznerApi.S(a, "app");
                                if (!Pk.SafeName(name)) continue;
                                upgraded.Add(name);
                                steps.Add(Pk.JobStep("App aktualisieren: " + name, "app", $"app update {name}"));
                            }
                    }
                    catch (Exception ex) { App.Log("Wartung: App-Updates", ex); }
                }
                var title = automatic ? "Wartungsfenster (automatisch)" : "Wartungsfenster";
                var started = AppState.Run(title, steps, null, ok =>
                {
                    _running = false;
                    var what = $"Snapshot, etcd-Sicherung + Test{(steps.Any(s => s.Title.StartsWith("Kubernetes-Zertifikate")) ? ", Zertifikate erneuert" : "")}{(upgraded.Count > 0 ? ", aktualisiert: " + string.Join(", ", upgraded) : "")}.";
                    if (!AppState.Cfg.Notify) { }
                    else if (ok) Tray.Info("Wartung erfolgreich", what);
                    else Tray.Notify("Wartung fehlgeschlagen", "Details im Verlauf auf der Übersicht (Protokoll). Snapshot „" + snap + "“ liegt bereit.", true);
                    ClusterWatch.RefreshNow();
                });
                if (started)
                {
                    c.MaintLastRun = DateTime.Now.ToString("o");
                    c.Save();
                }
                else _running = false;
            }
            catch (Exception ex)
            {
                _running = false;
                App.Log("Wartung", ex);
            }
        }
    }
}
