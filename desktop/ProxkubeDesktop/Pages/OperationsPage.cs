using System.Text.Json;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Betrieb: Zertifikate, Speicherplatz, Add-on-Updates, Sicherheits-Scan, Backup-Tests, VM-Größe,
    /// Kapazitätsrechner, externe Worker und Handy-Zugriff.
    /// </summary>
    public sealed class OperationsPage : ActionPage
    {
        readonly StackPanel _certs = new() { Spacing = 6 };
        readonly StackPanel _disks = new() { Spacing = 6 };
        readonly StackPanel _updates = new() { Spacing = 6 };
        readonly StackPanel _scan = new() { Spacing = 6 };
        readonly TextBlock _scanState = new() { Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap };
        readonly ComboBox _veleroNs = Ui.Combo("Namespace", Array.Empty<string>(), 0, 220);
        readonly ComboBox _resizeNode = Ui.Combo("Node", Array.Empty<string>(), 0, 220);
        readonly NumberBox _resizeMem = Ui.Number("RAM (MB)", 4096, 1024, 262144, 150);
        readonly NumberBox _resizeCores = Ui.Number("vCPUs", 2, 1, 64, 120);
        readonly TextBlock _resizeHint = new() { Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap };
        readonly TextBox _joinHost = Ui.Input("IP-Adresse", "", "z. B. 10.10.1.50", 180);
        readonly TextBox _joinUser = Ui.Input("SSH-Benutzer", "", "z. B. ubuntu", 150);
        readonly TextBox _joinName = Ui.Input("Node-Name", "", "z. B. minipc-1", 170);
        readonly StackPanel _phone = new() { Spacing = 8 };
        readonly ToggleSwitch _maintOn = new() { Header = "Wartungsfenster", OnContent = "An", OffContent = "Aus" };
        readonly ComboBox _maintDay = Ui.Combo("Tag", Maintenance.Days, 0, 150);
        readonly NumberBox _maintHour = Ui.Number("Uhrzeit (Stunde)", 3, 0, 23, 150);
        readonly CheckBox _maintUpd = new() { Content = "Auch Add-ons mit neuer Chart-Version aktualisieren" };
        readonly TextBlock _maintState = new() { Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap };
        List<(string name, int vmid, int cores, int mem)> _resizeNodes = new();
        bool _visible, _scanning, _fillingMaint;

        void RenderMaint()
        {
            var last = Maintenance.LastRun;
            var lastEntry = AppState.Cfg.History.LastOrDefault(h => h.Name.StartsWith("Wartungsfenster"));
            _maintState.Text = (AppState.Cfg.MaintEnabled ? $"Nächste Wartung: {Maintenance.Next():dddd, dd.MM. HH:mm} Uhr. " : "Ausgeschaltet. ") +
                               (last is { } l ? $"Zuletzt: {l:dd.MM. HH:mm}{(lastEntry != null ? (lastEntry.Ok ? " – erfolgreich" : " – mit Fehler (Protokoll im Verlauf)") : "")}." : "Noch nie gelaufen.");
        }

        public OperationsPage() : base("Betrieb", "Was im Alltag schiefgehen kann – rechtzeitig sehen und mit einem Klick beheben.")
        {
            Add(Ui.Card("Wartungsfenster", "Einmal pro Woche automatisch: VM-Snapshot, etcd-Sicherung mit Test-Wiederherstellung, Kubernetes-Zertifikate erneuern (wenn < 30 Tage) und auf Wunsch Add-on-Updates. Läuft, solange die App offen ist – der Infobereich genügt. Das Ergebnis kommt als Benachrichtigung, das Protokoll steht im Verlauf.",
                Ui.Inline(_maintOn, _maintDay, _maintHour), _maintUpd, _maintState,
                Act("Jetzt ausführen", "\uE768", () => Maintenance.RunNow())));

            Add(Ui.Card("Zertifikate", "Kubernetes-Zertifikate laufen nach einem Jahr ab, TLS-Zertifikate der Add-ons meist nach 90 Tagen (cert-manager erneuert sie selbst). 30 Tage vorher kommt eine Benachrichtigung.",
                _certs,
                Ui.Row(3,
                    Act("Jetzt prüfen", "", async () => { _certs.Children.Clear(); _certs.Children.Add(Ui.Hint("Prüfe … (per SSH auf der Control Plane)")); await ClusterWatch.RefreshCerts(); RenderCerts(); }),
                    Act("Kubernetes-Zertifikate erneuern …", "", RotateCerts))));

            Add(Ui.Card("Speicherplatz", "Platten der Nodes, Volumes der Add-ons und Proxmox-Speicher. Ab 85 % kommt eine Benachrichtigung – volle Platten sind nach RAM der häufigste Grund für Ausfälle.",
                _disks));

            Add(Ui.Card("Add-on-Updates", "Vergleicht die installierten Helm-Charts mit der neuesten Version im Repository. Aktualisieren läuft mit Snapshot-Schutz.",
                _updates,
                Act("Nach Updates suchen", "", CheckUpdates)));

            Add(Ui.Card("Sicherheits-Scan", "Prüft alle Container-Images im Cluster mit Trivy auf bekannte kritische und hohe Schwachstellen. Läuft auf diesem PC; beim ersten Mal werden Trivy und seine Datenbank (~100 MB) geladen.",
                _scanState, _scan,
                Ui.Btn("Scan starten", "", (_, _) => Scan(), true)));

            Add(Ui.Card("Backup testen", "Ein Backup, das nie zurückgespielt wurde, ist nur eine Hoffnung. Beide Tests lassen den laufenden Cluster unangetastet.",
                Ui.Row(3,
                    Act("etcd-Snapshot testen", "", () => Run("etcd-Snapshot testen", "etcd-snap verify", refreshAfter: false),
                        tip: "Neuesten etcd-Snapshot in ein Wegwerf-Verzeichnis wiederherstellen"),
                    Act("etcd-Snapshot erstellen", "", () => Run("etcd-Snapshot erstellen", "etcd-snap create", refreshAfter: false))),
                Ui.Inline(_veleroNs, Act("Velero-Restore testen", "", VeleroCheck,
                    tip: "Namespace aus dem neuesten Velero-Backup als <ns>-restoretest wiederherstellen, prüfen und wieder löschen"))));

            Add(Ui.Card("VM-Größe ändern", "RAM und vCPUs einer Cluster-VM anpassen: Node leeren (wenn andere Nodes da sind), VM aus, neue Größe, VM an, Node wieder freigeben.",
                Ui.Inline(_resizeNode, _resizeMem, _resizeCores),
                _resizeHint,
                Ui.Row(3,
                    Act("Nodes laden", "", LoadResizeNodes),
                    Act("Größe ändern …", "", ResizeVm, true))));

            Add(Ui.Card("Was passt noch?", "Mehrere Add-ons auswählen und sehen, ob RAM im Cluster und auf dem Proxmox-Host reichen.",
                Ui.Btn("Rechner öffnen", "", (_, _) => Calculator())));

            Add(Ui.Card("Worker auf einem anderen Gerät", "Einen Mini-PC oder Raspberry Pi (Ubuntu/Debian, 64 Bit, ≥ 2 GB RAM) als Worker aufnehmen – die eigentliche Lösung, wenn der Proxmox-Host voll ist.",
                Ui.Hint("1. Auf dem Gerät den öffentlichen Schlüssel von proxkube eintragen und sudo ohne Passwort erlauben:"),
                KeyCommands(),
                Ui.Hint("2. Gerät hier eintragen und aufnehmen (installiert containerd, kubeadm, kubelet und tritt dem Cluster bei):"),
                Ui.Inline(_joinHost, _joinUser, _joinName),
                Act("Als Worker aufnehmen …", "", JoinNode, true)));

            Add(Ui.Card("iPhone-App", "Cluster und Proxmox auf dem Home-Bildschirm, mit Mitteilungen bei Ausfällen. Erreichbar nur über Tailscale – ohne offene Ports.",
                _phone));

            ClusterWatch.Changed += () => { if (_visible) { RenderCerts(); RenderDisks(); RenderMaint(); } };
            void SaveMaint()
            {
                if (_fillingMaint) return;
                var c = AppState.Cfg;
                c.MaintEnabled = _maintOn.IsOn;
                c.MaintDay = Math.Max(0, _maintDay.SelectedIndex);
                c.MaintHour = double.IsNaN(_maintHour.Value) ? 3 : (int)_maintHour.Value;
                c.MaintUpdates = _maintUpd.IsChecked == true;
                c.Save();
                RenderMaint();
            }
            _maintOn.Toggled += (_, _) => SaveMaint();
            _maintDay.SelectionChanged += (_, _) => SaveMaint();
            _maintHour.ValueChanged += (_, _) => SaveMaint();
            _maintUpd.Click += (_, _) => SaveMaint();
            AppState.SnapshotChanged += () => { if (_visible) RenderPhone(); };
        }

        public override void Shown()
        {
            base.Shown();
            _visible = true;
            _fillingMaint = true;
            var mc = AppState.Cfg;
            _maintOn.IsOn = mc.MaintEnabled;
            _maintDay.SelectedIndex = Math.Clamp(mc.MaintDay, 0, 6);
            _maintHour.Value = mc.MaintHour;
            _maintUpd.IsChecked = mc.MaintUpdates;
            _fillingMaint = false;
            RenderMaint();
            RenderCerts();
            RenderDisks();
            RenderUpdates();
            RenderScan();
            RenderPhone();
            _veleroNs.Items.Clear();
            foreach (var ns in (ClusterWatch.Latest?.Pods ?? new()).Select(p => p.Ns).Distinct().Where(n => !n.StartsWith("kube-")).OrderBy(n => n))
                _veleroNs.Items.Add(ns);
            if (_veleroNs.Items.Count > 0) _veleroNs.SelectedIndex = 0;
        }

        public override void Hidden()
        {
            base.Hidden();
            _visible = false;
        }

        static UIElement Bar(string title, string right, double pct, string sub = null)
        {
            var brush = pct >= 90 ? Res.Err : pct >= 75 ? Res.Warn : Res.Ok;
            var sp = new StackPanel { Spacing = 2 };
            var g = new Grid();
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(new TextBlock { Text = title, TextTrimming = TextTrimming.CharacterEllipsis });
            var r = new TextBlock { Text = right, Foreground = brush, FontSize = 12 };
            Grid.SetColumn(r, 1);
            g.Children.Add(r);
            sp.Children.Add(g);
            sp.Children.Add(new ProgressBar { Value = Math.Clamp(pct, 0, 100), Maximum = 100, Foreground = brush });
            if (!string.IsNullOrEmpty(sub)) sp.Children.Add(Ui.Hint(sub));
            return sp;
        }

        static string Gb(long b) => b >= 1073741824 ? $"{b / 1073741824.0:0.0} GB" : $"{b / 1048576.0:0} MB";

        // ------------------------------------------------------------------ Zertifikate

        void RenderCerts()
        {
            _certs.Children.Clear();
            var certs = ClusterWatch.Certs;
            if (certs == null) { _certs.Children.Add(Ui.Hint("Noch nicht geprüft – „Jetzt prüfen“ (dauert einige Sekunden).")); return; }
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

        static UIElement Line(string state, string title, string right, string sub)
        {
            var g = new Grid { ColumnSpacing = 10 };
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            g.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            g.Children.Add(new Microsoft.UI.Xaml.Shapes.Ellipse { Width = 8, Height = 8, Fill = Res.ForState(state), VerticalAlignment = VerticalAlignment.Top, Margin = new Thickness(0, 6, 0, 0) });
            var sp = new StackPanel();
            sp.Children.Add(new TextBlock { Text = title, TextTrimming = TextTrimming.CharacterEllipsis });
            if (!string.IsNullOrEmpty(sub)) sp.Children.Add(new TextBlock { Text = sub, Style = Ui.St("HintText"), TextWrapping = TextWrapping.Wrap });
            Grid.SetColumn(sp, 1);
            g.Children.Add(sp);
            var r = new TextBlock { Text = right, FontSize = 12, Foreground = Res.ForState(state) };
            Grid.SetColumn(r, 2);
            g.Children.Add(r);
            return g;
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

        async void CheckUpdates()
        {
            if (!AppState.EnsureReady()) return;
            _updates.Children.Clear();
            _updates.Children.Add(Ui.Hint("Frage die Chart-Repositories ab … (bis zu einer Minute)"));
            var (code, json) = await Task.Run(() => Pk.RunQuick("addon-outdated", 300000));
            var list = new List<(string, string, string, string, bool)>();
            try
            {
                var start = json.IndexOf('{');
                if (code != 0 || start < 0) throw new InvalidOperationException(Remote.FirstLine(json) ?? "addon-outdated fehlgeschlagen");
                using var doc = JsonDocument.Parse(json.Substring(start));
                foreach (var a in doc.RootElement.GetProperty("addons").EnumerateArray())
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

        // ------------------------------------------------------------------ Backup-Test

        void VeleroCheck()
        {
            if (_veleroNs.SelectedItem is not string ns) { AppState.Toast("Erst einen Namespace wählen.", InfoBarSeverity.Warning); return; }
            if (AppState.Snapshot?.Addons.Any(a => a.Name == "velero" && a.Installed) != true)
            {
                AppState.Toast("Velero ist nicht installiert – unter Add-ons installieren und ein Backup anlegen.", InfoBarSeverity.Warning);
                return;
            }
            RunSteps("Velero-Restore testen", new List<Step> { Pk.JobStep("Velero-Restore testen: " + ns, "maint", $"velero-check --namespace {ns}") }, refreshAfter: false);
        }

        // ------------------------------------------------------------------ VM-Größe

        async void LoadResizeNodes()
        {
            if (!AppState.EnsureReady()) return;
            _resizeHint.Text = "Lade …";
            var (code, json) = await Task.Run(() => Pk.RunQuick("vm-resize --list --json", 60000));
            try
            {
                var start = json.IndexOf('{');
                if (code != 0 || start < 0) throw new InvalidOperationException(Remote.FirstLine(json) ?? "fehlgeschlagen");
                using var doc = JsonDocument.Parse(json.Substring(start));
                _resizeNodes = doc.RootElement.GetProperty("nodes").EnumerateArray()
                    .Select(n => (n.GetProperty("name").GetString() ?? "", n.GetProperty("vmid").GetInt32(), n.GetProperty("cores").GetInt32(), n.GetProperty("memoryMB").GetInt32()))
                    .Where(n => n.Item2 > 0).ToList();
            }
            catch (Exception ex)
            {
                _resizeHint.Text = "Fehler: " + ex.Message;
                return;
            }
            _resizeNode.Items.Clear();
            foreach (var n in _resizeNodes) _resizeNode.Items.Add(n.name);
            _resizeNode.SelectionChanged -= ResizeNodeChanged;
            _resizeNode.SelectionChanged += ResizeNodeChanged;
            if (_resizeNode.Items.Count > 0) _resizeNode.SelectedIndex = 0;
            else _resizeHint.Text = "Keine Cluster-VMs gefunden.";
        }

        void ResizeNodeChanged(object sender, SelectionChangedEventArgs e)
        {
            var i = _resizeNode.SelectedIndex;
            if (i < 0 || i >= _resizeNodes.Count) return;
            var n = _resizeNodes[i];
            _resizeMem.Value = n.mem;
            _resizeCores.Value = n.cores;
            var host = ClusterWatch.Host;
            _resizeHint.Text = $"Aktuell {n.cores} vCPU, {n.mem} MB." + (host != null && host.MaxMem > 0
                ? $" Proxmox-Host: {Gb(host.MaxMem - host.Mem)} von {Gb(host.MaxMem)} frei – mehr RAM für die VM geht diesen Gästen ab."
                : "");
        }

        async void ResizeVm()
        {
            var i = _resizeNode.SelectedIndex;
            if (i < 0 || i >= _resizeNodes.Count) { AppState.Toast("Erst „Nodes laden“ und einen Node wählen.", InfoBarSeverity.Warning); return; }
            var n = _resizeNodes[i];
            var mem = (int)_resizeMem.Value;
            var cores = (int)_resizeCores.Value;
            if (mem == n.mem && cores == n.cores) { AppState.Toast("Keine Änderung.", InfoBarSeverity.Informational); return; }
            var host = ClusterWatch.Host;
            if (host != null && host.MaxMem > 0 && (mem - n.mem) * 1048576L > host.MaxMem - host.Mem)
                AppState.Toast("Achtung: Auf dem Proxmox-Host ist weniger RAM frei, als die VM zusätzlich bekommen soll.", InfoBarSeverity.Warning);
            var snap = await ConfirmWithSnapshot($"{n.name} ändern",
                $"{n.name}: {n.cores} → {cores} vCPU, {n.mem} → {mem} MB RAM.\nDie VM wird dafür neu gestartet; bei nur einem Node ist der Cluster 1–3 Minuten offline.", "Ändern", "resize");
            if (snap == null) return;
            RunSteps($"{n.name} ändern", WithSnapshot(snap, Pk.JobStep($"{n.name}: {cores} vCPU, {mem} MB", "maint", $"vm-resize {n.name} --memory {mem} --cores {cores}")),
                ok => { if (!ok) OfferRollback(snap, "Die Größenänderung"); else LoadResizeNodes(); });
        }

        // ------------------------------------------------------------------ Kapazitätsrechner

        async void Calculator()
        {
            var graph = AddonGraph.Cached ?? (Pk.EngineOk ? await Task.Run(AddonGraph.Load) : null);
            if (graph == null || graph.Count == 0) { AppState.Toast("Speicherbedarf der Add-ons nicht verfügbar (proxkube-Engine).", InfoBarSeverity.Warning); return; }
            var installed = (AppState.Snapshot?.Addons ?? new()).Where(a => a.Installed).Select(a => a.Name).ToHashSet();
            var free = ClusterWatch.FreeBytes;
            var host = ClusterWatch.Host;
            var result = new TextBlock { TextWrapping = TextWrapping.Wrap, FontWeight = FontWeights.SemiBold };
            var detail = Ui.Hint("");
            detail.TextWrapping = TextWrapping.Wrap;
            var list = new StackPanel { Spacing = 2 };
            var boxes = new List<(CheckBox cb, long mib)>();
            void Update()
            {
                var need = boxes.Where(b => b.cb.IsChecked == true).Sum(b => b.mib);
                if (need == 0) { result.Text = "Add-ons auswählen …"; result.Foreground = Res.TextSecondary; detail.Text = ""; return; }
                var needGb = need / 1024.0;
                if (free < 0)
                {
                    result.Text = $"Bedarf ca. {needGb:0.0} GB – freier Cluster-Speicher unbekannt (metrics-server fehlt).";
                    result.Foreground = Res.Muted;
                }
                else
                {
                    var rest = free / 1073741824.0 - needGb - 0.3;
                    result.Text = rest < 0 ? $"Passt nicht: es fehlen ca. {-rest:0.0} GB im Cluster." : rest < 1 ? $"Passt knapp: danach ca. {rest:0.0} GB Reserve." : $"Passt: danach noch ca. {rest:0.0} GB frei.";
                    result.Foreground = rest < 0 ? Res.Err : rest < 1 ? Res.Warn : Res.Ok;
                }
                detail.Text = $"Bedarf {needGb:0.0} GB · im Cluster frei {(free < 0 ? "?" : (free / 1073741824.0).ToString("0.0"))} GB (300 MB Reserve)" +
                              (host != null && host.MaxMem > 0 ? $" · Proxmox-Host frei {(host.MaxMem - host.Mem) / 1073741824.0:0.0} GB – reicht der Cluster nicht, die VM vergrößern (Karte „VM-Größe ändern“)." : "");
            }
            foreach (var info in graph.Values.Where(i => i.MemMiB > 0 && !installed.Contains(i.Name)).OrderBy(i => i.Name))
            {
                var label = AppState.Snapshot?.Addons.FirstOrDefault(a => a.Name == info.Name)?.Label ?? info.Name;
                var cb = new CheckBox { Content = $"{label}  ·  ~{info.MemMiB / 1024.0:0.0} GB" };
                cb.Click += (_, _) => Update();
                boxes.Add((cb, info.MemMiB));
                list.Children.Add(cb);
            }
            Update();
            var dlg = new ContentDialog
            {
                RequestedTheme = Res.Theme,
                Title = "Was passt noch?",
                Content = new StackPanel
                {
                    Spacing = 12, Width = 520,
                    Children =
                    {
                        new ScrollViewer { Content = list, MaxHeight = 360 },
                        result, detail,
                        Ui.Hint("Schätzwerte für alle Pods eines Add-ons mit Standard-Werten. Kleine Add-ons (Homepage, Headlamp …) brauchen jeweils unter 0,2 GB."),
                    },
                },
                CloseButtonText = "Schließen",
                XamlRoot = XamlRoot,
            };
            await dlg.ShowAsync();
        }

        // ------------------------------------------------------------------ Externer Worker

        UIElement KeyCommands()
        {
            var pubPath = AppState.Cfg.Key + ".pub";
            var pub = File.Exists(pubPath) ? File.ReadAllText(pubPath).Trim() : "";
            var cmd = pub.Length == 0
                ? "(Kein öffentlicher Schlüssel gefunden – erst unter Einstellungen den SSH-Schlüssel einrichten.)"
                : $"mkdir -p ~/.ssh && echo '{pub}' >> ~/.ssh/authorized_keys\necho \"$USER ALL=(ALL) NOPASSWD:ALL\" | sudo tee /etc/sudoers.d/proxkube";
            var box = new TextBox
            {
                Text = cmd, IsReadOnly = true, AcceptsReturn = true, TextWrapping = TextWrapping.Wrap,
                FontFamily = new FontFamily("Cascadia Mono, Consolas"), FontSize = 12,
            };
            var copy = Ui.Btn("Befehle kopieren", "", (_, _) =>
            {
                var dp = new Windows.ApplicationModel.DataTransfer.DataPackage();
                dp.SetText(cmd);
                Windows.ApplicationModel.DataTransfer.Clipboard.SetContent(dp);
                AppState.Toast("Kopiert – auf dem Gerät in ein Terminal einfügen.", InfoBarSeverity.Success);
            });
            copy.IsEnabled = pub.Length > 0;
            return new StackPanel { Spacing = 6, Children = { box, copy } };
        }

        async void JoinNode()
        {
            var host = _joinHost.Text.Trim();
            var user = _joinUser.Text.Trim();
            var name = _joinName.Text.Trim().ToLowerInvariant();
            if (!System.Net.IPAddress.TryParse(host, out _)) { AppState.Toast("Bitte die IP-Adresse des Geräts eintragen.", InfoBarSeverity.Warning); return; }
            if (!Pk.SafeName(user)) { AppState.Toast("Ungültiger Benutzername.", InfoBarSeverity.Warning); return; }
            if (!System.Text.RegularExpressions.Regex.IsMatch(name, "^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$")) { AppState.Toast("Node-Name: Kleinbuchstaben, Ziffern und Bindestrich.", InfoBarSeverity.Warning); return; }
            if (!await Confirm("Worker aufnehmen", $"{user}@{host} als Node „{name}“ in den Cluster aufnehmen? Auf dem Gerät werden containerd, kubeadm und kubelet installiert und Swap abgeschaltet.", "Aufnehmen")) return;
            RunSteps("Worker aufnehmen: " + name, new List<Step> { Pk.JobStep("Worker aufnehmen: " + name, "scale", $"node-join --host {host} --user {user} --name {name}") });
        }

        // ------------------------------------------------------------------ Handy

        void RenderPhone()
        {
            _phone.Children.Clear();
            var addons = AppState.Snapshot?.Addons ?? new();
            bool Has(string n) => addons.Any(a => a.Name == n && a.Installed);
            if (!Has("tailscale"))
            {
                _phone.Children.Add(Line("", "Tailscale ist nicht installiert", "", "Unter Add-ons „Tailscale“ installieren (braucht einen OAuth-Client aus dem Tailscale-Admin, Felder unter Konfiguration)."));
                _phone.Children.Add(Ui.Btn("Zu den Add-ons", "", (_, _) => AppState.Window?.Navigate("addons")));
                return;
            }
            _phone.Children.Add(Line("ok", "Tailscale läuft", "", "Auf dem Handy die Tailscale-App installieren und mit demselben Konto anmelden."));
            if (!Has("mobile"))
            {
                _phone.Children.Add(Act("iPhone-App installieren", "", () => Run("iPhone-App installieren", "addon install mobile"), true));
            }
            else
            {
                _phone.Children.Add(Line("ok", "iPhone-App ist installiert", "", "Adresse in Safari öffnen, auf Teilen tippen, „Zum Home-Bildschirm“ wählen und dort den Zugangscode eingeben."));
                _phone.Children.Add(Ui.Inline(
                    Ui.Btn("Adresse und Zugangscode", "", (_, _) => AppState.Window?.Navigate("access")),
                    Act("Handy verloren: neuer Code", "", () => Run("Neuer Zugangscode", "mobile new-code"))));
            }
            foreach (var (name, label) in new[] { ("homepage", "Homepage (Übersicht aller Dienste)"), ("uptime-kuma", "Uptime Kuma (Statusseite)"), ("headlamp", "Headlamp (Cluster ansehen)") })
            {
                if (!Has(name)) continue;
                var n = name;
                _phone.Children.Add(Ui.Inline(new TextBlock { Text = label, VerticalAlignment = VerticalAlignment.Center, Width = 260 },
                    Act("Im Tailnet freigeben", "", () => Run($"{label}: Tailnet", $"addon expose {n} tailnet"))));
            }
            _phone.Children.Add(Ui.Hint("Danach ist der Dienst auf dem Handy unter http://<name>.<tailnet>.ts.net erreichbar (Name steht in der Tailscale-App unter Geräte)."));
        }
    }
}
