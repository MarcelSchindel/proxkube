using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Shapes;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Ansicht „Abhängigkeiten“: je Baustein, den andere brauchen, eine Karte mit den Add-ons darauf.
    /// Quellen: proxkube (addon-deps) und was im Cluster zu sehen ist (Ingress, Volumes, LoadBalancer).
    /// </summary>
    public sealed partial class ArchitecturePage
    {
        sealed class Dep
        {
            public string From = "", To = "";
            public bool Live, Hard;
            public readonly HashSet<string> Kinds = new(), Reasons = new();
        }

        List<Dep> FindDeps(List<AddonRow> installed)
        {
            var names = installed.Select(a => a.Name).ToHashSet();
            var known = _deps ?? AddonGraph.Cached ?? new();
            var storage = DefaultStorageProvider();
            var found = new Dictionary<(string, string), Dep>();
            void Add(string from, string to, string kind, bool live, bool hard = false, string reason = null)
            {
                if (from == to) return;
                if (!found.TryGetValue((from, to), out var d)) found[(from, to)] = d = new Dep { From = from, To = to };
                d.Live |= live;
                d.Hard |= hard;
                d.Kinds.Add(kind);
                if (!string.IsNullOrEmpty(reason)) d.Reasons.Add(Lang.FromEngine(reason));
            }
            foreach (var a in installed)
            {
                if (known.TryGetValue(a.Name, out var info))
                    foreach (var d in info.Deps.Where(d => d.Addon.Length > 0))
                        // „longhorn“ steht für dauerhaften Speicher, ein anderer erfüllt das auch
                        Add(a.Name, d.Kind == "Speicher" && !names.Contains(d.Addon) && storage != null ? storage : d.Addon, d.Kind, false, d.Hard, d.Reason);

                var ns = a.Namespace;
                if (_topo == null || ns.Length == 0 || ns == "kube-system") continue;   // in kube-system wäre die Zuordnung geraten
                foreach (var pvc in _topo.Pvcs.Where(p => p.Ns == ns && p.Class.Length > 0)) Add(a.Name, StorageProvider(pvc.Class), "Speicher", true);
                foreach (var ing in _topo.Ingresses.Where(i => i.Ns == ns))
                {
                    Add(a.Name, ing.Class.Length == 0 || ing.Class.Contains("traefik") ? "traefik" : "ic:" + ing.Class, "Ingress", true);
                    if (ing.CertManager) Add(a.Name, "cert-manager", "TLS-Zertifikat", true);
                }
                if (names.Contains("metallb") && _topo.Services.Any(x => x.Ns == ns && x.Type == "LoadBalancer")) Add(a.Name, "metallb", "LoadBalancer", true);
            }
            return found.Values.ToList();
        }

        string NodeLabel(string key) =>
            key == null ? "" : key.StartsWith("sc:") ? "StorageClass " + key[3..] : key.StartsWith("ic:") ? "Ingress-Controller " + key[3..] : AddonLabel(key);

        void RenderDeps()
        {
            var installed = Running();
            if (installed.Count == 0)
            {
                _body.Children.Add(Ui.Card(null, AppState.Snapshot == null ? "Noch kein Status geladen." : "Keine Add-ons installiert."));
                return;
            }
            var names = installed.Select(a => a.Name).ToHashSet();
            var deps = FindDeps(installed);
            bool Missing(string to) => !names.Contains(to) && !to.Contains(':');

            if (deps.Count > 0)
                _body.Children.Add(Ui.Row(Legend("ok", "im Cluster genutzt"), Legend("acc", "von proxkube vorgesehen"), Legend("warn", "empfohlen, fehlt"), Legend("err", "nötig, fehlt")));
            var cards = deps.GroupBy(d => d.To).OrderByDescending(g => Missing(g.Key)).ThenByDescending(g => g.Count()).ThenBy(g => g.Key).Select(g =>
            {
                var missing = Missing(g.Key);
                var state = !missing ? "ok" : g.Any(d => d.Hard) ? "err" : "warn";
                var chips = new FlowPanel { Spacing = 8 };
                foreach (var d in g.OrderBy(d => AddonLabel(d.From)))
                    chips.Children.Add(Chip(d.From, missing ? (d.Hard ? "err" : "warn") : d.Live ? "ok" : "acc", string.Join("\n", d.Kinds.Concat(d.Reasons))));
                var head = Header(AppIcons.Tile(g.Key.Contains(':') ? g.Key[3..] : g.Key, 40), NodeLabel(g.Key), string.Join(", ", g.SelectMany(d => d.Kinds).Distinct()),
                    state, !missing ? "vorhanden" : "nicht installiert");
                return (FrameworkElement)new Border { Style = Ui.St("CardStyle"), Child = new StackPanel { Spacing = 14, Children = { head, Ui.Hint("Wird gebraucht von"), chips } } };
            }).ToList();
            if (cards.Count > 0) _body.Children.Add(Columns(cards, Fit(_width, 400, cards.Count), 16));

            var alone = installed.Where(a => !deps.Any(d => d.From == a.Name || d.To == a.Name)).OrderBy(LabelOf).ToList();
            if (alone.Count > 0)
            {
                var chips = new FlowPanel { Spacing = 8 };
                foreach (var a in alone) chips.Children.Add(Chip(a.Name, null, null));
                _body.Children.Add(Ui.Card("Unabhängig", "Diese Add-ons brauchen kein anderes, und kein anderes braucht sie.", chips));
            }
            if (AddonGraph.Error.Length > 0 && _deps is { Count: 0 }) _body.Children.Add(Rows.Error(AddonGraph.Error));
        }

        static FrameworkElement Legend(string state, string text) => new StackPanel
        {
            Orientation = Orientation.Horizontal, Spacing = 6, Margin = new Thickness(0, 0, 10, 0),
            Children = { new Ellipse { Width = 9, Height = 9, Fill = Res.ForState(state), VerticalAlignment = VerticalAlignment.Center }, Ui.Hint(text) },
        };

        FrameworkElement Chip(string addon, string state, string tip)
        {
            var sp = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, Children = { AppIcons.Tile(addon, 24), new TextBlock { Text = AddonLabel(addon), VerticalAlignment = VerticalAlignment.Center } } };
            if (state != null) sp.Children.Add(new Ellipse { Width = 8, Height = 8, Fill = Res.ForState(state), VerticalAlignment = VerticalAlignment.Center });
            var ns = AllAddons.FirstOrDefault(a => a.Name == addon)?.Namespace ?? (AppNames.ContainsKey(addon) ? addon : "");
            var b = TileButton(sp, () => { if (ns.Length > 0) OpenDetail(ns); }, tip);
            b.Padding = new Thickness(8, 6, 12, 6);
            return b;
        }
    }
}
