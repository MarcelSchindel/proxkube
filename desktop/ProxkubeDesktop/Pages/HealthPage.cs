using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;
using static ProxkubeDesktop.Core.Rows;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Zustand: Prüfung des Clusters, Zertifikate, Speicherplatz, Ausfallsicherheit, Add-on-Updates und Sicherheits-Scan.</summary>
    public sealed class HealthPage : ActionPage
    {
        readonly StackPanel _checks = new() { Spacing = 10 };
        readonly StackPanel _certs = new() { Spacing = 6 };
        readonly StackPanel _disks = new() { Spacing = 6 };
        readonly StackPanel _ha = new() { Spacing = 6 };
        readonly StackPanel _updates = new() { Spacing = 6 };
        readonly StackPanel _scan = new() { Spacing = 6 };
        readonly TextBlock _scanState = new() { Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap };
        bool _visible, _scanning;

        public HealthPage() : base("Zustand", "Ob alles läuft, was bald Aufmerksamkeit braucht und wie du es behebst.")
        {
            Add(Ui.Card("Cluster prüfen", "Nodes, Pods, Add-ons, Adressen, Zertifikate, Sicherheit und Sicherungen. Es wird nichts verändert.",
                Act("Alles prüfen", "\uE9D9", CheckAll, accent: true), _checks));

            Add(Ui.Card("Zertifikate", "Kubernetes-Zertifikate gelten ein Jahr. 30 Tage vor dem Ablauf meldet sich die App. Zertifikate der Add-ons erneuern sich selbst.",
                _certs,
                Ui.Row(
                    Act("Neu prüfen", "\uE72C", async () => { _certs.Children.Clear(); _certs.Children.Add(Ui.Hint("Prüfe …")); await ClusterWatch.RefreshCerts(); RenderCerts(); }),
                    Act("Kubernetes-Zertifikate erneuern …", "\uE8D7", RotateCerts))));

            Add(Ui.Card("Speicherplatz", "Ab 85 % meldet sich die App. Volle Platten sind nach dem Arbeitsspeicher der häufigste Grund für Ausfälle.", _disks));

            Add(Ui.Card("Ausfallsicherheit", "Zeigt für jeden Proxmox-Host, was sein Ausfall bedeuten würde. Mit der Ausfallprobe lässt es sich ausprobieren.",
                Ui.Row(Act("Jetzt berechnen", "\uE9D5", HaStatus), Act("Ausfälle testen …", "\uE7E8", TestAll, tip: "Schaltet nacheinander Load-Balancer, Control-Plane, Worker und jeden Host ab und prüft, ob der Cluster weiterläuft")), _ha));

            Add(Ui.Card("Add-on-Updates", "Vor jeder Aktualisierung bietet die App einen Snapshot an.",
                _updates, Act("Nach Updates suchen", "\uE895", CheckUpdates)));

            Add(Ui.Card("Sicherheits-Scan", "Sucht in allen Container-Images nach bekannten Schwachstellen (Trivy). Läuft auf diesem PC, beim ersten Mal werden etwa 100 MB geladen.",
                _scanState, _scan, Ui.Btn("Scan starten", "\uE72E", (_, _) => Scan())));

            ClusterWatch.Changed += () => { if (_visible) { RenderCerts(); RenderDisks(); } };
            AppState.ConfigChanged += () => { _checks.Children.Clear(); _ha.Children.Clear(); };
        }

        public override void Shown()
        {
            base.Shown();
            _visible = true;
            RenderCerts();
            RenderDisks();
            RenderUpdates();
            RenderScan();
            if (Demo.On) ShowChecks(new List<Area>
            {
                new("Nodes", new() { new("ok", "3 von 3 bereit", "") }), new("Pods", new() { new("ok", "Alle Pods laufen", "") }),
                new("Sicherungen", new() { new("warn", "Letzte Sicherung ist 9 Tage alt", "Unter „Sicherung“ einen Zeitplan einschalten."), new("ok", "Velero", "") }),
            });
        }

        public override void Hidden()
        {
            base.Hidden();
            _visible = false;
        }

        // ------------------------------------------------------------------ Prüfung

        /// <summary>Alle Prüfungen der Engine gleichzeitig; fällt eine aus, erscheinen die anderen trotzdem.</summary>
        async void CheckAll()
        {
            if (!AppState.EnsureReady()) return;
            _checks.Children.Clear();
            _checks.Children.Add(new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10, Children = { new ProgressRing { Width = 18, Height = 18, IsActive = true }, Ui.Hint("Prüfe … (bis zu einer Minute)") } });
            var problems = new List<string>();
            async Task<List<Area>> Try(string what, Func<Task<List<Area>>> f)
            {
                try { return await f(); }
                catch (Exception ex) { problems.Add($"{what}: {ex.Message}"); return new(); }
            }
            var parts = await Task.WhenAll(
                Try("Betrieb", async () => ReadAreas(await Json("health --json", 180000))),
                Try("Sicherheit", async () => ReadAreas(await Json("security --json", 180000))),
                Try("Einrichtung", async () => ReadAudit(await Task.Run(() => Pk.RunQuick("audit --json", 300000).output))));
            ShowChecks(parts.SelectMany(p => p).ToList(), problems);
        }

        static List<Area> ReadAudit(string json) => Pk.ParseAudit(json).Checks.Where(c => c.Status != "SKIP").GroupBy(c => c.Section)
            .Select(g => new Area(Lang.FromEngine(g.Key), g.Select(c => new Check(c.Status switch { "PASS" => "ok", "WARN" => "warn", "FAIL" => "err", _ => "" }, Lang.FromEngine(c.Name), Lang.FromEngine(c.Sub))).ToList())).ToList();

        void ShowChecks(List<Area> areas, List<string> problems = null)
        {
            // gleichnamige Bereiche aus verschiedenen Prüfungen gehören zusammen
            var merged = areas.GroupBy(a => a.Title).Select(g => new Area(g.Key, g.SelectMany(a => a.Checks).ToList())).ToList();
            _checks.Children.Clear();
            if (merged.Count > 0)
            {
                _checks.Children.Add(Summary(merged));
                _checks.Children.Add(Areas(merged));
            }
            foreach (var p in problems ?? new()) _checks.Children.Add(Error(p));
        }

        // ------------------------------------------------------------------ Ausfallsicherheit

        async void HaStatus()
        {
            if (!AppState.EnsureReady()) return;
            _ha.Children.Clear();
            _ha.Children.Add(Ui.Hint("Prüfe, wo die VMs laufen und was ein Ausfall bedeuten würde …"));
            try
            {
                var report = HaReport.Read(await Json("ha status --json"));
                _ha.Children.Clear();
                _ha.Children.Add(report.View(Drill));
            }
            catch (Exception ex) { _ha.Children.Clear(); _ha.Children.Add(Error(ex.Message)); }
        }

        /// <summary>Alle Ausfälle nacheinander nachspielen (proxkube ha test --all).</summary>
        async void TestAll()
        {
            if (!AppState.EnsureReady()) return;
            if (!await Confirm("Ausfälle testen",
                    "proxkube schaltet nacheinander einen Load-Balancer, eine Control-Plane, einen Worker und dann alle Cluster-VMs jedes Proxmox-Hosts hart ab, wie bei einem Stromausfall. " +
                    "Nach jedem Ausfall starten die VMs wieder, und erst wenn alles gesund ist, folgt der nächste.\n\n" +
                    "Dauer etwa 4 Minuten je Ausfall. Apps sind dabei immer wieder kurz weg, laufende Schreibvorgänge können verloren gehen. " +
                    "Die Proxmox-Server selbst laufen weiter.",
                    "Test starten", AppState.Cfg.ConfigLabel)) return;
            UseView(() => new HaTestView());
            RunSteps("Ausfalltest", new List<Step> { Pk.JobStep("Ausfalltest", "ha", "ha test --all --yes") });
        }

        /// <summary>Beispiel für die Bildschirmfotos.</summary>
        internal void ShowHaTestDemo()
        {
            string Ev(int i, string id, string name, string state, string vms, string more = "") =>
                "@@EV {\"t\":\"hatest\",\"idx\":" + i + ",\"total\":6,\"id\":\"" + id + "\",\"name\":\"" + name + "\",\"vms\":[" + vms + "],\"state\":\"" + state + "\"" + more + "}";
            ShowViewSample("Ausfalltest", new HaTestView(),
                Ev(1, "lb", "homelab-lb", "planned", "\"homelab-lb\""), Ev(2, "cp", "homelab-cp-1", "planned", "\"homelab-cp-1\""), Ev(3, "worker", "homelab-worker-1", "planned", "\"homelab-worker-1\""),
                Ev(4, "host", "pve1", "planned", "\"homelab-lb\",\"homelab-cp-1\",\"homelab-worker-1\""), Ev(5, "host", "pve2", "planned", "\"homelab-lb-2\",\"homelab-cp-2\",\"homelab-worker-2\""), Ev(6, "host", "pve3", "planned", "\"homelab-cp-3\",\"homelab-worker-3\""),
                Ev(1, "lb", "homelab-lb", "ok", "", ",\"outage\":4"), Ev(2, "cp", "homelab-cp-1", "ok", "", ",\"outage\":0"), Ev(3, "worker", "homelab-worker-1", "ok", "", ",\"outage\":0,\"moved\":68"),
                Ev(4, "host", "pve1", "app", ""));
        }

        async void Drill(string host, bool fatal)
        {
            var msg = $"Alle Cluster-VMs auf {host} werden hart abgeschaltet (wie ein Stromausfall). proxkube prüft, ob die Kubernetes-API weiter antwortet, " +
                      "und startet die VMs danach wieder.\n\nApps auf diesem Host sind für einige Minuten weg, bis Kubernetes sie umzieht.";
            if (fatal) msg += "\n\nAchtung: Laut Analyse übersteht der Cluster diesen Ausfall NICHT – die Steuerung steht dann, bis die VMs wieder laufen.";
            if (!await Confirm("Ausfallprobe " + host, msg, "Ausfallprobe starten", fatal ? host : null)) return;
            RunSteps("Ausfallprobe " + host, new List<Step> { Pk.JobStep("Ausfallprobe " + host, "ha", $"ha test --node {host}" + (fatal ? " --yes" : "")) }, _ => HaStatus());
        }

        // ------------------------------------------------------------------ Zertifikate

        void RenderCerts()
        {
            _certs.Children.Clear();
            var certs = ClusterWatch.Certs;
            if (certs == null) { _certs.Children.Add(Ui.Hint("Noch nicht geprüft.")); return; }
            foreach (var c in certs.OrderBy(c => c.Days < 0 ? int.MaxValue : c.Days).Take(12))
            {
                var state = c.Error.Length > 0 ? "" : c.Days < 7 ? "err" : c.Days < 30 ? "warn" : "ok";
                var right = c.Error.Length > 0 ? "unbekannt" : $"{c.Days} Tage";
                var title = (c.Kind == "kubeadm" ? "Kubernetes · " : "TLS · ") + c.Name;
                _certs.Children.Add(Line(state, title, right, c.Error.Length > 0 ? c.Error : c.Detail));
            }
            if (certs.Count == 0) _certs.Children.Add(Ui.Hint("Keine Zertifikate gefunden."));
            _certs.Children.Add(Ui.Hint($"Stand {ClusterWatch.CertsTime:dd.MM. HH:mm}"));
        }

        async void RotateCerts()
        {
            if (!await Confirm("Zertifikate erneuern", "kubeadm-Zertifikate auf allen Control-Plane-Nodes erneuern? Die Kubernetes-API ist dabei kurz nicht erreichbar.", "Erneuern")) return;
            RunSteps("Zertifikate erneuern", new List<Step> { Pk.JobStep("Zertifikate erneuern", "maint", "cert-rotate --yes") },
                ok => { if (ok) _ = ClusterWatch.RefreshCerts(); });
        }

        // ------------------------------------------------------------------ Speicherplatz

        void RenderDisks()
        {
            _disks.Children.Clear();
            var host = ClusterWatch.Host;
            if (host != null && host.Storages.Count > 0)
            {
                _disks.Children.Add(Ui.Strong("Proxmox-Speicher"));
                foreach (var s in host.Storages.OrderByDescending(s => s.Pct))
                    _disks.Children.Add(Bar($"{s.Name} ({s.Type})", $"{Gb(s.Used)} / {Gb(s.Total)} · {s.Pct:0} %", s.Pct));
            }
            var disks = ClusterWatch.Disks;
            if (disks.Count > 0)
            {
                _disks.Children.Add(Ui.Strong("Nodes"));
                foreach (var d in disks.Where(d => d.Kind == "node"))
                    _disks.Children.Add(Bar(d.Name, $"{Gb(d.Used)} / {Gb(d.Capacity)} · {d.Pct:0} %", d.Pct));
                var pvcs = disks.Where(d => d.Kind == "pvc").ToList();
                if (pvcs.Count > 0)
                {
                    _disks.Children.Add(Ui.Strong("Volumes"));
                    foreach (var d in pvcs.Take(15))
                        _disks.Children.Add(Bar(d.Name, $"{Gb(d.Used)} / {Gb(d.Capacity)} · {d.Pct:0} %", d.Pct));
                }
                _disks.Children.Add(Ui.Hint($"Stand {ClusterWatch.DisksTime:HH:mm} · alle 5 Minuten. Volumes auf local-path zeigen die Größe der Node-Platte, nicht ein festes Limit."));
            }
            if (_disks.Children.Count == 0) _disks.Children.Add(Ui.Hint("Noch keine Daten – der Cluster muss erreichbar sein."));
        }

        // ------------------------------------------------------------------ Add-on-Updates

        public static List<(string addon, string installed, string latest, string app, bool outdated)> Updates { get; private set; }

        static List<(string app, string label, string from, string to, bool isNew, string error)> _appUpdates = new();

        async void CheckUpdates()
        {
            if (!AppState.EnsureReady()) return;
            _updates.Children.Clear();
            _updates.Children.Add(Ui.Hint("Frage die Chart-Repositories ab … (bis zu einer Minute)"));
            var appTask = Json("app updates --json", 300000);
            var (code, json) = await Task.Run(() => Pk.RunQuick("addon-outdated", 300000));
            try
            {
                _appUpdates = (await appTask).EnumerateArray().Select(a => (Str(a, "app"), Str(a, "label"), Str(a, "from"), Str(a, "to"), HetznerApi.B(a, "new"), Str(a, "error"))).ToList();
            }
            catch (Exception ex) { _appUpdates = new(); App.Log("App-Updates", ex); }
            var list = new List<(string, string, string, string, bool)>();
            try
            {
                var start = json.IndexOf('{');
                if (code != 0 || start < 0) throw new InvalidOperationException(Remote.FirstLine(json) ?? "addon-outdated fehlgeschlagen");
                using var doc = JsonDocument.Parse(json.Substring(start));
                foreach (var a in doc.RootElement.GetProperty("addons").EnumerateArray().Where(a => Str(a, "note").Length == 0))   // ohne Helm-Chart gibt es keine Version zum Vergleichen
                    list.Add((a.GetProperty("addon").GetString(), Str(a, "installed"), Str(a, "latest"),
                        Str(a, "appLatest"), a.TryGetProperty("outdated", out var o) && o.ValueKind == JsonValueKind.True));
            }
            catch (Exception ex)
            {
                _updates.Children.Clear();
                _updates.Children.Add(Ui.Hint("Fehler: " + ex.Message));
                return;
            }
            Updates = list;
            RenderUpdates();
        }

        static string Str(JsonElement e, string p) => e.TryGetProperty(p, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";

        void RenderUpdates()
        {
            _updates.Children.Clear();
            if (Updates == null) { _updates.Children.Add(Ui.Hint("Noch nicht gesucht.")); return; }
            var outdated = Updates.Where(u => u.outdated).ToList();
            foreach (var u in _appUpdates.Where(u => u.isNew && Pk.SafeName(u.app)))
            {
                var row = new Grid { ColumnSpacing = 10 };
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                row.Children.Add(Line("warn", u.label, $"{u.from} → {u.to}", null));
                var b = Act("Aktualisieren", "\uE895", () => UpgradeApp(u.app, u.label));
                Grid.SetColumn(b, 1);
                row.Children.Add(b);
                _updates.Children.Add(row);
            }
            foreach (var u in _appUpdates.Where(u => !u.isNew && u.error.Length > 0)) _updates.Children.Add(Line("warn", u.label, "Version konnte nicht verglichen werden", Lang.FromEngine(u.error)));
            if (outdated.Count == 0) _updates.Children.Add(Line("ok", "Alle Add-ons sind aktuell", $"{Updates.Count} geprüft", null));
            foreach (var u in outdated)
            {
                var label = AppState.Snapshot?.Addons.FirstOrDefault(a => a.Name == u.addon)?.Label ?? u.addon;
                var row = new Grid { ColumnSpacing = 10 };
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
                row.Children.Add(Line("warn", label, $"{u.installed} → {u.latest}", u.app.Length > 0 ? "App-Version " + u.app : null));
                var b = Act("Aktualisieren", "", () => Upgrade(u.addon, label));
                Grid.SetColumn(b, 1);
                row.Children.Add(b);
                _updates.Children.Add(row);
            }
        }

        async void UpgradeApp(string app, string label)
        {
            if (!await Confirm($"{label} aktualisieren", $"{label} wird zuerst gesichert, bekommt die neue Version und wird danach beobachtet. Funktioniert sie nicht, kommen Version und Daten von vorher zurück. Die App ist einige Minuten nicht erreichbar. Dafür muss die Sicherung der Apps eingerichtet sein.", "Aktualisieren")) return;
            RunSteps($"{label} aktualisieren", new List<Step> { Pk.JobStep($"{label} aktualisieren", "app", $"app update {app}") }, ok => { if (ok) CheckUpdates(); });
        }

        async void Upgrade(string addon, string label)
        {
            var snap = await ConfirmWithSnapshot($"{label} aktualisieren", $"{label} auf die neueste Chart-Version bringen (helm upgrade)?", "Aktualisieren", addon);
            if (snap == null) return;
            RunSteps($"{label} aktualisieren", WithSnapshot(snap, Pk.JobStep($"{label} aktualisieren", "addon", $"addon upgrade {addon}")),
                ok => { if (!ok) OfferRollback(snap, $"Das Upgrade von {label}"); else CheckUpdates(); });
        }

        // ------------------------------------------------------------------ Sicherheits-Scan

        async void Scan()
        {
            if (_scanning || !AppState.EnsureReady()) return;
            _scanning = true;
            _scan.Children.Clear();
            try
            {
                await Trivy.ScanAsync(msg => DispatcherQueue.TryEnqueue(() => _scanState.Text = msg));
                _scanState.Text = "";
            }
            catch (Exception ex)
            {
                _scanState.Text = "Scan fehlgeschlagen: " + ex.Message;
            }
            finally
            {
                _scanning = false;
            }
            RenderScan();
        }

        /// <summary>Namespaces, die von außen erreichbar sind (Ingress, LoadBalancer oder NodePort).</summary>
        static HashSet<string> ExposedNamespaces()
        {
            var t = ClusterWatch.Latest;
            var set = new HashSet<string>();
            if (t == null) return set;
            foreach (var i in t.Ingresses) set.Add(i.Ns);
            foreach (var svc in t.Services.Where(x => x.Type is "LoadBalancer" or "NodePort")) set.Add(svc.Ns);
            return set;
        }

        void RenderScan()
        {
            _scan.Children.Clear();
            var last = Trivy.Last;
            if (last == null) { if (!_scanning) _scanState.Text = "Noch kein Scan."; return; }
            var exposed = ExposedNamespaces();
            bool IsExposed(Trivy.Finding f) => f.Namespaces.Split(", ").Any(exposed.Contains);
            var crit = last.Sum(f => f.Critical);
            var high = last.Sum(f => f.High);
            var fixable = last.Sum(f => f.Fixable);
            _scan.Children.Add(Line(crit > 0 ? "err" : high > 0 ? "warn" : "ok", $"{last.Count} Images geprüft", $"{crit} kritisch · {high} hoch",
                $"Davon {fixable} schon behoben (ein Update der Images senkt nur diese). Stand {Trivy.LastTime:dd.MM. HH:mm}. " +
                (exposed.Count == 0 ? "Kein Add-on ist von außen erreichbar – das Risiko ist entsprechend gering." : $"Von außen erreichbar: {string.Join(", ", exposed.OrderBy(x => x))} – diese zuerst angehen.")));

            foreach (var f in last.Where(f => f.Critical + f.High > 0 || f.Error.Length > 0)
                                  .OrderByDescending(IsExposed).ThenByDescending(f => f.Critical).ThenByDescending(f => f.High).Take(20))
            {
                var ext = IsExposed(f);
                var state = f.Error.Length > 0 ? "" : f.Critical > 0 ? "err" : "warn";
                var right = f.Error.Length > 0 ? "nicht prüfbar" : $"{f.Critical} krit. · {f.High} hoch · {f.Fixable} behebbar";
                var sub = f.Error.Length > 0 ? f.Error : (ext ? "⚠ von außen erreichbar · " : "") + f.Namespaces;
                var row = new StackPanel { Spacing = 4 };
                row.Children.Add(Line(state, f.Image, right, sub));
                var actions = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6, Margin = new Thickness(18, 0, 0, 4) };
                if (f.Vulns.Count > 0)
                {
                    var finding = f;
                    actions.Children.Add(Ui.Btn("Details", "\uE946", (_, _) => ScanDetails(finding)));
                }
                foreach (var addon in AddonsFor(f))
                {
                    var upd = Updates?.FirstOrDefault(u => u.addon == addon.Name && u.outdated);
                    if (upd is { } u && u.addon != null)
                    {
                        var label = addon.Label;
                        var name = addon.Name;
                        actions.Children.Add(Act($"{label} aktualisieren ({u.installed} → {u.latest})", "\uE896", () => Upgrade(name, label)));
                    }
                }
                if (f.Image.StartsWith("louislam/uptime-kuma:") && !f.Image.EndsWith("slim"))
                    actions.Children.Add(Act("Schlanke Variante (ohne Chromium) …", "\uE74C", SlimUptimeKuma,
                        tip: "Auf louislam/uptime-kuma:2-slim umstellen – ~180 statt ~600 MB, ohne den eingebauten Browser"));
                if (actions.Children.Count > 0) row.Children.Add(actions);
                _scan.Children.Add(row);
            }
            if (Updates == null)
                _scan.Children.Add(Ui.Hint("Tipp: Unter „Add-on-Updates“ einmal „Nach Updates suchen“ – dann erscheint hier direkt ein Aktualisieren-Knopf, wo es eine neuere Version gibt."));
        }

        /// <summary>Installierte Add-ons, deren Namespace das Image nutzt.</summary>
        static IEnumerable<AddonRow> AddonsFor(Trivy.Finding f)
        {
            var nss = f.Namespaces.Split(", ").ToHashSet();
            return (AppState.Snapshot?.Addons ?? new()).Where(a => a.Installed && a.Namespace.Length > 0 && a.Namespace != "kube-system" && nss.Contains(a.Namespace));
        }

        async void ScanDetails(Trivy.Finding f)
        {
            var list = new StackPanel { Spacing = 8 };
            foreach (var v in f.Vulns.Take(150))
            {
                var link = new HyperlinkButton { Content = v.Id, Padding = new Thickness(0), NavigateUri = Uri.TryCreate(v.Url, UriKind.Absolute, out var u) ? u : null };
                var head = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
                head.Children.Add(new TextBlock { Text = v.Severity == "CRITICAL" ? "kritisch" : "hoch", Foreground = v.Severity == "CRITICAL" ? Res.Err : Res.Warn, Width = 60, VerticalAlignment = VerticalAlignment.Center });
                head.Children.Add(link);
                head.Children.Add(new TextBlock { Text = v.Fixable ? $"{v.Pkg} {v.Installed} → behoben in {v.Fixed}" : $"{v.Pkg} {v.Installed} · noch keine Korrektur", Foreground = v.Fixable ? Res.Ok : Res.TextSecondary, VerticalAlignment = VerticalAlignment.Center });
                var item = new StackPanel { Children = { head } };
                if (v.Title.Length > 0) item.Children.Add(new TextBlock { Text = v.Title, TextWrapping = TextWrapping.Wrap, Style = Ui.St("HintText"), Margin = new Thickness(68, 0, 0, 0) });
                list.Children.Add(item);
            }
            if (f.Vulns.Count > 150) list.Children.Add(Ui.Hint($"… und {f.Vulns.Count - 150} weitere"));
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = f.Image,
                Content = new StackPanel
                {
                    Spacing = 10, Width = 820,
                    Children =
                    {
                        Ui.Hint($"{f.Critical} kritisch · {f.High} hoch · {f.Fixable} mit Korrektur. Klick auf die Nummer öffnet die Beschreibung. " +
                                "„Noch keine Korrektur“ heißt: auch die neueste Paketversion hat die Lücke – ein Update hilft hier (noch) nicht."),
                        new ScrollViewer { Content = list, MaxHeight = 520 },
                    },
                },
                CloseButtonText = "Schließen",
                XamlRoot = XamlRoot,
            };
            dlg.Resources["ContentDialogMaxWidth"] = 900.0;
            await dlg.ShowAsync();
        }

        /// <summary>Uptime Kuma auf das Image ohne Chromium umstellen – nur, wenn es SQLite oder eine externe Datenbank nutzt.</summary>
        async void SlimUptimeKuma()
        {
            if (!AppState.EnsureReady()) return;
            var (code, cfgJson) = await Task.Run(() => WebUi.Run("exec", "-n", "uptime-kuma", "deploy/uptime-kuma", "--", "cat", "/app/data/db-config.json"));
            if (code == 0 && cfgJson.Contains("embedded-mariadb", StringComparison.OrdinalIgnoreCase))
            {
                AppState.Toast("Uptime Kuma nutzt die eingebaute MariaDB – die gibt es nur im vollständigen Image. Umstellen ist so nicht möglich.", InfoBarSeverity.Warning);
                return;
            }
            var snap = await ConfirmWithSnapshot("Uptime Kuma: schlanke Variante",
                "Auf louislam/uptime-kuma:2-slim umstellen (UPTIME_KUMA_VERSION=2-slim). Deine Monitore und Daten bleiben erhalten.\n\n" +
                "Danach funktionieren nur Monitore vom Typ „Browser Engine (Chrome/Chromium)“ nicht mehr – alle anderen (HTTP, Ping, Port, DNS …) schon.",
                "Umstellen", "uptimekuma");
            if (snap == null) return;
            try
            {
                var path = AppState.Cfg.ActiveConfig;
                ConfigHistory.Backup(path);
                EnvFile.Write(path, Pk.SetEnvValues(EnvFile.Read(path), new Dictionary<string, string> { ["UPTIME_KUMA_VERSION"] = "2-slim" }));
            }
            catch (Exception ex)
            {
                AppState.Toast("Konfiguration konnte nicht geändert werden: " + ex.Message, InfoBarSeverity.Error);
                return;
            }
            RunSteps("Uptime Kuma: schlanke Variante", WithSnapshot(snap, Pk.JobStep("Uptime Kuma neu ausrollen (2-slim)", "addon", "addon install uptime-kuma")),
                ok => { if (!ok) OfferRollback(snap, "Die Umstellung von Uptime Kuma"); });
        }

    }
}
