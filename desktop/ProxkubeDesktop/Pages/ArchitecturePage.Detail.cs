using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Ansicht „App im Detail“: je Baustein Adresse → Pods → Daten, dazu Abhängigkeiten, Probleme und Ereignisse.</summary>
    public sealed partial class ArchitecturePage
    {
        void FillPick(List<string> order)
        {
            _filling = true;
            try
            {
                if (!order.SequenceEqual(_pickKeys))
                {
                    _pickKeys.Clear();
                    _pickKeys.AddRange(order);
                    _pick.Items.Clear();
                    foreach (var ns in order) _pick.Items.Add(NsTitle(ns) is var t && t == ns ? ns : $"{t}  ({ns})");
                }
                _pick.SelectedIndex = _pickKeys.IndexOf(_detailNs ?? "");
            }
            finally { _filling = false; }
        }

        void RenderDetail()
        {
            var groups = NsGroups();
            var order = groups.Keys.OrderBy(IsSystem).ThenBy(NsTitle, StringComparer.CurrentCultureIgnoreCase).ToList();
            if (_detailNs == null || !groups.ContainsKey(_detailNs)) _detailNs = order.FirstOrDefault();
            FillPick(order);
            if (_detailNs == null || _topo == null)
            {
                _body.Children.Add(Ui.Card(null, _topo == null ? "Lade Live-Daten …" : "Es läuft noch keine App."));
                return;
            }

            var ns = _detailNs;
            var pods = groups[ns];
            var addons = Running().Where(a => a.Namespace == ns).ToList();
            _body.Children.Add(DetailHead(ns, pods, addons));
            _body.Children.Add(BuildCard(ns, pods));

            var issues = Advisor.Analyze(_topo, ns);
            if (issues.Count > 0) _body.Children.Add(Ui.Card("Probleme & Lösungen", null, AdvisorView.Build(() => XamlRoot, issues)));
            if (addons.Count > 0) _body.Children.Add(NeedsCards(addons));
            _body.Children.Add(EventsCard(ns));
        }

        FrameworkElement DetailHead(string ns, List<Topology.KPod> pods, List<AddonRow> addons)
        {
            var buttons = new List<UIElement>();
            if (addons.FirstOrDefault(a => WebUi.HasUi(a.Name)) is { } web)
                buttons.Add(Ui.Btn("Öffnen", "\uE8A7", async (_, _) =>
                {
                    if (web.Url.Length > 0) { Tools.OpenUrl(web.Url); return; }
                    AppState.Toast($"{web.Label}: Verbindung wird aufgebaut …", InfoBarSeverity.Informational);
                    try { Tools.OpenUrl(await Task.Run(() => WebUi.Start(web.Name, web.Namespace))); }
                    catch (Exception ex) { AppState.Toast($"{web.Label}: {ex.Message}", InfoBarSeverity.Error); }
                }, true));
            if (addons.Count > 0 && AppNames.ContainsKey(ns)) buttons.Add(Ui.Btn("Zu den Apps", "\uE71D", (_, _) => AppState.Window?.Navigate("apps")));
            else if (addons.Count > 0) buttons.Add(Ui.Btn("Zu den Add-ons", "\uE71D", (_, _) => AppState.Window?.Navigate("addons")));
            var state = PodsState(pods);
            var head = Header(AppIcons.Tile(IconOf(ns), 44), NsTitle(ns), "Namespace " + ns, state, pods.Count == 0 ? "keine Pods" : $"{pods.Count(p => p.State == "ok")}/{pods.Count} Pods bereit");
            return Ui.Card(null, null, buttons.Count > 0 ? new UIElement[] { head, Ui.Row(buttons.ToArray()) } : new UIElement[] { head });
        }

        FrameworkElement BuildCard(string ns, List<Topology.KPod> pods)
        {
            var ings = _topo.Ingresses.Where(i => i.Ns == ns).ToList();
            var svcs = _topo.Services.Where(x => x.Ns == ns).OrderBy(x => x.Name).ToList();
            var pvcs = _topo.Pvcs.Where(x => x.Ns == ns).OrderBy(x => x.Name).ToList();
            var linked = new List<UIElement>();
            var plain = new List<UIElement>();
            foreach (var g in pods.GroupBy(p => (p.OwnerKind, p.Owner)).OrderBy(g => g.Key.Owner))
            {
                var mine = g.ToList();
                var reach = svcs.Where(x => mine.Any(x.Selects)).ToList();
                var claims = mine.SelectMany(p => p.Claims).Distinct().ToList();
                var data = pvcs.Where(v => claims.Contains(v.Name)).ToList();
                if (reach.Count + data.Count > 0) linked.Add(Chain(ns, g.Key.OwnerKind, g.Key.Owner, mine, reach, ings, data));
                else plain.Add(Workload(ns, g.Key.OwnerKind, g.Key.Owner, mine));
            }
            var body = new StackPanel { Spacing = 12 };
            foreach (var l in linked) body.Children.Add(l);
            if (plain.Count > 0)
            {
                if (linked.Count > 0) body.Children.Add(Ui.Strong("Ohne eigene Adresse und Daten"));
                body.Children.Add(Columns(plain.Cast<FrameworkElement>(), Fit(_width - 46, 360, plain.Count)));
            }
            var idle = svcs.Where(x => x.Selector.Count > 0 && !pods.Any(x.Selects)).Select(x => x.Name).ToList();
            if (idle.Count > 0) body.Children.Add(Ui.Hint($"Services ohne passende Pods: {string.Join(", ", idle)}"));
            var loose = pvcs.Where(v => !pods.Any(p => p.Claims.Contains(v.Name))).ToList();
            if (loose.Count > 0) body.Children.Add(Ui.Hint($"Volumes, die gerade kein Pod nutzt: {string.Join(", ", loose.Select(v => v.Name))}"));
            if (body.Children.Count == 0) body.Children.Add(Ui.Hint("Hier laufen keine Pods, und es gibt keine Services oder Volumes."));
            return Ui.Card("Aufbau", linked.Count > 0 ? "Von links nach rechts: worüber etwas erreichbar ist, was läuft und wo die Daten liegen." : null, body);
        }

        /// <summary>Adresse → Pods → Daten; auf schmalen Fenstern untereinander.</summary>
        FrameworkElement Chain(string ns, string kind, string owner, List<Topology.KPod> pods, List<Topology.KSvc> svcs, List<Topology.KIngress> ings, List<Topology.KPvc> pvcs)
        {
            var left = new StackPanel { Spacing = 8 };
            foreach (var x in svcs)
            {
                var hosts = ings.Where(i => i.Backends.Contains(x.Name)).SelectMany(i => i.Hosts).Distinct().ToList();
                var kindText = x.External.Length > 0 ? $"von außen über {x.External}" : x.Type == "NodePort" ? "über jeden Node" : "nur im Cluster";
                left.Children.Add(Rows.Line(hosts.Count > 0 || x.External.Length > 0 ? "ok" : "", hosts.Count > 0 ? string.Join(", ", hosts) : x.Name, "",
                    (hosts.Count > 0 ? "Service " + x.Name + " · " : "") + (x.Ports.Length > 0 ? "Port " + x.Ports + " · " : "") + kindText));
            }
            if (svcs.Count == 0) left.Children.Add(Ui.Hint("Keine eigene Adresse"));
            var right = new StackPanel { Spacing = 8 };
            foreach (var v in pvcs)
                right.Children.Add(Rows.Line(v.Status == "Bound" ? "ok" : "warn", v.Name, "", $"{(v.Size.Length > 0 ? v.Size : v.Status)} · {(v.Class.Length > 0 ? NodeLabel(StorageProvider(v.Class)) : "ohne StorageClass")}"));
            if (pvcs.Count == 0) right.Children.Add(Ui.Hint("Keine dauerhaften Daten"));

            var parts = new FrameworkElement[] { Tile(left), Workload(ns, kind, owner, pods), Tile(right) };
            if (_width < 860) return Columns(parts, 1, 6);
            var g = new Grid { ColumnSpacing = 10 };
            for (var i = 0; i < 5; i++) g.ColumnDefinitions.Add(new ColumnDefinition { Width = i % 2 == 0 ? new GridLength(1, GridUnitType.Star) : GridLength.Auto });
            for (var i = 0; i < 3; i++) { Grid.SetColumn(parts[i], i * 2); g.Children.Add(parts[i]); }
            for (var i = 1; i < 5; i += 2)
            {
                var none = i == 1 ? svcs.Count == 0 : pvcs.Count == 0;
                var arrow = new FontIcon { Glyph = "\uE72A", FontSize = 16, Foreground = Res.Accent, Opacity = none ? 0 : 1, VerticalAlignment = VerticalAlignment.Center };
                Grid.SetColumn(arrow, i);
                g.Children.Add(arrow);
            }
            return g;
        }

        FrameworkElement Workload(string ns, string kind, string owner, List<Topology.KPod> pods)
        {
            var sp = new StackPanel { Spacing = 8 };
            sp.Children.Add(Header(null, owner, KindDe(kind), PodsState(pods), $"{pods.Count(p => p.State == "ok")}/{pods.Count} bereit"));
            sp.Children.Add(Dots(pods));
            var nodes = pods.Select(p => p.Node).Where(n => n.Length > 0).Distinct().OrderBy(n => n).ToList();
            if (nodes.Count > 0) sp.Children.Add(Ui.Hint("auf " + string.Join(", ", nodes)));
            var restarts = pods.Sum(p => p.Restarts);
            var last = pods.Where(p => p.LastTerm.Length > 0).OrderByDescending(p => p.LastTermAt).FirstOrDefault();
            if (restarts > 0)
                sp.Children.Add(Ui.Hint((restarts == 1 ? "1 Neustart" : $"{restarts} Neustarts") + (last == null ? "" : $", zuletzt {last.LastTerm}" + (last.LastTermAt is { } at ? $" um {at:HH:mm}" : ""))));
            var names = pods.Select(p => p.Name).ToList();
            sp.Children.Add(Ui.Btn("Logs", "\uE9D9", (_, _) => LogDialog.Show(XamlRoot, ns, names)));
            return Tile(sp);
        }

        static string KindDe(string kind) => kind switch
        {
            "StatefulSet" => "StatefulSet, mit festem Speicher",
            "DaemonSet" => "DaemonSet, auf jedem Node",
            "Pod" => "einzelner Pod",
            "Node" => "gehört zum Node",
            _ => kind,
        };

        FrameworkElement NeedsCards(List<AddonRow> addons)
        {
            var deps = _deps ?? AddonGraph.Cached ?? new();
            var names = Installed.Select(a => a.Name).ToHashSet();
            var storage = DefaultStorageProvider();
            var needs = new StackPanel { Spacing = 8 };
            var usedBy = new StackPanel { Spacing = 8 };
            foreach (var d in addons.SelectMany(a => deps.TryGetValue(a.Name, out var i) ? i.Deps : new()))
            {
                var other = d.Kind == "Speicher" && !names.Contains(d.Addon) && storage != null;
                var ok = d.Addon.Length > 0 ? names.Contains(d.Addon) || other : E(d.Env).Length > 0;
                var what = d.Addon.Length > 0 ? other ? NodeLabel(storage) : AddonLabel(d.Addon) : "Einstellung " + d.Env;
                needs.Children.Add(Rows.Line(ok ? "ok" : d.Hard ? "err" : "warn", what, ok ? "vorhanden" : d.Hard ? "fehlt" : "empfohlen", Lang.FromEngine(d.Reason)));
            }
            var all = FindDeps(Running());
            // im Cluster gesehen, aber nicht vorgesehen: etwa das Volume einer App aus dem Katalog
            foreach (var d in all.Where(d => d.Live && d.Reasons.Count == 0 && addons.Any(a => a.Name == d.From)))
                needs.Children.Add(Rows.Line("ok", NodeLabel(d.To), "vorhanden", string.Join(", ", d.Kinds)));
            foreach (var d in all.Where(d => addons.Any(a => a.Name == d.To) && !addons.Any(a => a.Name == d.From)).OrderBy(d => AddonLabel(d.From)))
                usedBy.Children.Add(Rows.Line(d.Live ? "ok" : "acc", AddonLabel(d.From), "", string.Join(", ", d.Kinds)));
            if (needs.Children.Count == 0) needs.Children.Add(Ui.Hint("Kein anderes Add-on."));
            if (usedBy.Children.Count == 0) usedBy.Children.Add(Ui.Hint("Von keinem anderen Add-on."));
            return Columns(new FrameworkElement[] { Ui.Card("Benötigt", null, needs), Ui.Card("Wird gebraucht von", null, usedBy) }, Fit(_width, 400, 2), 16);
        }

        // ------------------------------------------------------------------ Ereignisse

        readonly Dictionary<string, (DateTime at, List<Topology.KEvent> list)> _events = new();
        readonly HashSet<string> _eventsLoading = new();

        /// <summary>Letzte Kubernetes-Ereignisse des Namespace, 20 s zwischengespeichert.</summary>
        FrameworkElement EventsCard(string ns)
        {
            var body = new StackPanel { Spacing = 8 };
            var known = _events.TryGetValue(ns, out var cached);
            if (!known) body.Children.Add(Ui.Hint("Lade Ereignisse …"));
            else if (cached.list.Count == 0) body.Children.Add(Ui.Hint("Nichts in der letzten Stunde. Länger hebt Kubernetes Ereignisse nicht auf."));
            else
                foreach (var e in cached.list.Take(12))
                    body.Children.Add(Rows.Line(e.Warning ? "warn" : "ok", $"{e.Reason}{(e.Count > 1 ? $" ({e.Count}×)" : "")} · {e.Object}", $"{e.Time:HH:mm}", e.Message));
            if (!Demo.On && (!known || DateTime.Now - cached.at > TimeSpan.FromSeconds(20)) && _eventsLoading.Add(ns)) LoadEvents(ns);
            return Ui.Card("Letzte Ereignisse", null, body);
        }

        async void LoadEvents(string ns)
        {
            var list = new List<Topology.KEvent>();
            try { list = await Task.Run(() => Topology.LoadEvents(ns)); }
            catch (Exception ex) { App.Log("Events", ex); }
            _events[ns] = (DateTime.Now, list);
            _eventsLoading.Remove(ns);
            if (_shown && _mode == Mode.Detail && _detailNs == ns) Render();
        }
    }
}
