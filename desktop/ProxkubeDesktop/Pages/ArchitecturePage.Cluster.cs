using System.Text.RegularExpressions;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Ansicht „Aufbau“: der Cluster, die Hosts mit ihren VMs und den Apps darauf, alle Apps.</summary>
    public sealed partial class ArchitecturePage
    {
        void RenderCluster()
        {
            var s = AppState.Snapshot;
            _body.Children.Add(ClusterCard(s));

            var vms = s?.Vms ?? new List<VmRow>();
            var nodes = _topo?.Nodes ?? new List<Topology.KNode>();
            var home = ClusterWatch.Host?.Node ?? "";
            string HostOf(VmRow v) => v.Node.Length > 0 ? v.Node : home.Length > 0 ? home : "Proxmox";
            var hosts = vms.Select(HostOf).Concat(ClusterWatch.Host?.Nodes.Select(n => n.Name) ?? Enumerable.Empty<string>()).Distinct().OrderBy(h => h).ToList();
            var cols = Fit(_width, 330, hosts.Count);
            var inner = (_width - (cols - 1) * 16) / cols - 46;
            var cards = hosts.Select(h => HostCard(h, vms.Where(v => HostOf(v) == h).OrderBy(v => v.Vmid).ToList(), nodes, inner)).ToList();
            var others = nodes.Where(n => !vms.Any(v => Same(v.Name, n.Name))).ToList();
            if (cards.Count > 0) _body.Children.Add(Columns(cards, cols, 16));
            if (others.Count > 0)
                _body.Children.Add(Ui.Card("Nodes ohne Proxmox-VM", null, Columns(others.Select(n => VmTile(null, n)), Fit(_width - 46, 290, others.Count))));
            if (cards.Count + others.Count == 0)
                _body.Children.Add(Ui.Card("Keine VMs", s == null ? "Noch kein Status geladen." : s.VmHint.Length > 0 ? s.VmHint : "Der Cluster ist noch nicht installiert."));

            var groups = NsGroups();
            foreach (var (title, hint, system) in new[] { ("Apps und Add-ons", "Klick zeigt, wie eine App aufgebaut ist.", false), ("System", "Was Kubernetes selbst braucht.", true) })
            {
                var list = groups.Where(g => IsSystem(g.Key) == system).OrderBy(g => NsTitle(g.Key), StringComparer.CurrentCultureIgnoreCase).ToList();
                if (list.Count > 0) _body.Children.Add(Ui.Card(title, hint, Columns(list.Select(g => AppTile(g.Key, g.Value)), Fit(_width - 46, 260, 12))));
            }
        }

        static bool Same(string a, string b) => a.Equals(b, StringComparison.OrdinalIgnoreCase);

        FrameworkElement ClusterCard(ClusterSnapshot s)
        {
            var t = _topo;
            var facts = new FlowPanel { Spacing = 30 };
            void Fact(string label, string value, string state = null)
            {
                if (string.IsNullOrEmpty(value)) return;
                var v = new TextBlock { Text = value, FontWeight = FontWeights.SemiBold };
                if (state is "err" or "warn") v.Foreground = Res.ForState(state);
                facts.Children.Add(new StackPanel { Children = { Ui.Hint(label), v } });
            }
            Fact("Kubernetes", t?.Nodes.Select(n => n.Version).FirstOrDefault(v => v.Length > 0));
            Fact("Netzwerk", E("CNI_PLUGIN"));
            var vip = E("LB_VIP");
            if (s?.Vms.Any(v => IsLb(v.Name)) == true) Fact("Adresse der Steuerung", vip);
            if (t?.Ok == true)
            {
                Fact("Speicher", t.StorageClasses.OrderByDescending(x => x.Default).FirstOrDefault()?.Name ?? "keiner");
                Fact("Eingang", t.Services.FirstOrDefault(x => x.Type == "LoadBalancer" && x.External.Length > 0) is { } lb ? $"{NsTitle(lb.Ns)} · {lb.External}" : Installed.Any(a => a.Name == "traefik") ? "Traefik" : "keiner");
                Fact("Pods", $"{t.Pods.Count(p => p.State == "ok")}/{t.Pods.Count}", PodsState(t.Pods));
                if (t.Pvcs.Count > 0) Fact("Volumes", $"{t.Pvcs.Count(p => p.Status == "Bound")}/{t.Pvcs.Count}", t.Pvcs.All(p => p.Status == "Bound") ? "ok" : "warn");
            }
            Fact("Domain", E("CLOUDFLARE_DOMAIN"));
            return Ui.Card(s?.ClusterName ?? AppState.Cfg.ConfigLabel, null, facts);
        }

        static bool IsLb(string name) => Regex.IsMatch(name, @"-lb(-\d+)?$");

        FrameworkElement HostCard(string name, List<VmRow> vms, List<Topology.KNode> nodes, double inner)
        {
            var h = ClusterWatch.Host;
            var pve = h?.Nodes.FirstOrDefault(n => n.Name == name);
            var offline = pve != null ? !pve.Online : AppState.Snapshot?.HostOk == false;
            var sp = new StackPanel { Spacing = 12 };
            var guests = h?.Guests.Count(g => g.Node == name && g.Status == "running" && !vms.Any(v => v.Vmid == g.Vmid)) ?? 0;
            sp.Children.Add(Header(Glyph("\uE977"), name, "Proxmox-Host" + (guests > 0 ? " · " + (guests == 1 ? "1 weiterer Gast" : $"{guests} weitere Gäste") : ""),
                offline ? "err" : "ok", offline ? "nicht erreichbar" : "läuft"));
            if (pve is { MaxMem: > 0 })
            {
                sp.Children.Add(Rows.Bar("Arbeitsspeicher", $"{Rows.Gb(pve.Mem)} / {Rows.Gb(pve.MaxMem)}", pve.MemPct));
                sp.Children.Add(Rows.Bar("CPU", $"{pve.Cpu * 100:0} % von {pve.MaxCpu} Kernen", pve.Cpu * 100));
            }
            if (vms.Count > 0) sp.Children.Add(Columns(vms.Select(v => VmTile(v, nodes.FirstOrDefault(n => Same(n.Name, v.Name)))), Fit(inner, 280, vms.Count)));
            else sp.Children.Add(Ui.Hint("Keine VM dieses Clusters."));
            return new Border { Style = Ui.St("CardStyle"), Child = sp };
        }

        FrameworkElement VmTile(VmRow vm, Topology.KNode n)
        {
            var name = vm?.Name ?? n.Name;
            var running = vm == null || vm.Status.StartsWith("running");
            var lb = n == null && IsLb(name);
            var (state, text) = !running ? ("err", "aus") : lb ? ("ok", "läuft") : n == null ? ("warn", "kein Kontakt") : n.Ready ? ("ok", "bereit") : ("err", "nicht bereit");
            var role = lb || IsLb(name) ? "Load-Balancer" : n?.Roles.Contains("control") == true || Regex.IsMatch(name, @"-cp-\d+$") ? "Control-Plane" : "Worker";
            var facts = string.Join(" · ", new[] { role, n?.Ip ?? "", n == null || n.CpuCap.Length == 0 ? "" : $"{n.CpuCap} vCPU", n?.MemCap ?? "" }.Where(x => x.Length > 0));

            var sp = new StackPanel { Spacing = 8 };
            sp.Children.Add(Header(Glyph(lb ? "\uE8AB" : role == "Worker" ? "\uE7F4" : "\uE713", 28), name, facts, state, text));
            if (n is { Ready: true, CpuPct: >= 0 }) sp.Children.Add(Rows.Bar("CPU", n.CpuPct + " %", n.CpuPct));
            if (n is { Ready: true, MemPct: >= 0 }) sp.Children.Add(Rows.Bar("RAM", n.MemPct + " %", n.MemPct));

            // was auf diesem Node läuft
            var here = (_topo?.Pods ?? new()).Where(p => p.Node == n?.Name && !p.Ns.StartsWith("kube-")).GroupBy(p => p.Ns).OrderBy(g => IsSystem(g.Key)).ThenBy(g => g.Key).ToList();
            if (here.Count > 0)
            {
                var icons = new FlowPanel { Spacing = 6 };
                foreach (var g in here)
                {
                    var bad = PodsState(g.ToList()) is "err" or "warn";
                    var tile = new Border { Child = AppIcons.Tile(IconOf(g.Key), 28), BorderThickness = new Thickness(2), CornerRadius = new CornerRadius(8), BorderBrush = bad ? Res.ForState(PodsState(g.ToList())) : null };
                    ToolTipService.SetToolTip(tile, NsTitle(g.Key) + "\n" + string.Join("\n", g.Take(12).Select(PodText)) + (g.Count() > 12 ? $"\n… +{g.Count() - 12}" : ""));
                    tile.Tapped += (_, _) => OpenDetail(g.Key);
                    icons.Children.Add(tile);
                }
                sp.Children.Add(icons);
            }
            var box = Tile(sp);
            ToolTipService.SetToolTip(box, vm == null ? n.Name : $"VM {vm.Vmid} · {vm.Status}" + (n != null ? $"\n{n.Os}\nKubelet {n.Version}" : ""));
            return box;
        }

        FrameworkElement AppTile(string ns, List<Topology.KPod> pods)
        {
            var ok = pods.Count(p => p.State == "ok");
            var state = pods.Count == 0 ? "warn" : PodsState(pods);
            var hosts = _topo?.Ingresses.Where(i => i.Ns == ns).SelectMany(i => i.Hosts).Distinct().ToList() ?? new();
            var volumes = _topo?.Pvcs.Count(p => p.Ns == ns) ?? 0;
            var sub = hosts.Count > 0 ? hosts[0] + (hosts.Count > 1 ? $" +{hosts.Count - 1}" : "") : volumes == 1 ? "1 Volume" : volumes > 1 ? $"{volumes} Volumes" : ns;
            var tip = pods.Count == 0 ? null : string.Join("\n", pods.Take(20).Select(PodText)) + (pods.Count > 20 ? $"\n… +{pods.Count - 20}" : "");
            return TileButton(Header(AppIcons.Tile(IconOf(ns), 34), NsTitle(ns), sub, state, pods.Count == 0 ? "keine Pods" : $"{ok}/{pods.Count}"), () => OpenDetail(ns), tip);
        }
    }
}
