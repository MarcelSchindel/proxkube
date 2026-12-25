using System.Runtime.InteropServices.WindowsRuntime;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;
using Windows.Graphics.Imaging;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Screenshots mit Beispieldaten für CI und Webseite: --screenshots &lt;Ordner&gt; [--theme light] [--lang en].
    /// Es wird nichts abgefragt und nichts gespeichert.
    /// </summary>
    public static class Demo
    {
        const int Width = 1360, Height = 860;
        static string _dir, _theme = "dark", _lang = "de";

        public static bool On => _dir != null;

        public static void Parse(string[] args)
        {
            string Arg(string name, string fallback)
            {
                var i = Array.IndexOf(args, name);
                return i >= 0 && i + 1 < args.Length ? args[i + 1] : fallback;
            }
            _dir = Arg("--screenshots", null);
            _theme = Arg("--theme", _theme);
            _lang = Arg("--lang", _lang);
        }

        public static void Fill()
        {
            if (!On) return;
            var c = AppState.Cfg;
            Directory.CreateDirectory(_dir);
            c.Theme = _theme;
            c.Language = _lang;
            c.SetupDone = true;
            c.Host = "192.168.1.10";
            c.Key = Path.Combine(_dir, "demo-key");
            c.ActiveConfig = Path.Combine(_dir, "homelab.env");
            File.WriteAllText(c.Key, "");
            File.Copy(Path.Combine(AppContext.BaseDirectory, "Assets", "proxkube.env.example"), c.ActiveConfig, true);
            foreach (var (name, days) in new[] { ("Jellyfin installieren", 0), ("Traefik aktualisieren", 1), ("etcd-Snapshot", 2), ("Cluster installieren", 9) })
                c.History.Add(new HistoryEntry { Name = name, Ok = true, Date = new DateTime(2026, 5, 14, 20, 12, 0).AddDays(-days).ToString("dd.MM.yyyy HH:mm") });
            c.History.Reverse();

            const long G = 1L << 30;
            var nodes = new[] { ("homelab-cp-1", "control-plane", "192.168.1.51", 16, 39, 8), ("homelab-worker-1", "worker", "192.168.1.61", 24, 61, 16), ("homelab-worker-2", "worker", "192.168.1.62", 16, 46, 16) };
            var addons = Pk.Catalog();
            foreach (var a in addons)
            {
                var on = a.Name is "metrics-server" or "metallb" or "cert-manager" or "longhorn" or "traefik" or "tailscale" or "monitoring" or "vaultwarden" or "uptime-kuma" or "homepage" or "mobile";
                a.Status = on ? "installed" : "not installed";
                a.Namespace = a.Name;
            }
            var snap = new ClusterSnapshot
            {
                BinaryOk = true, HostOk = true, ConfigOk = true, K8sReachable = true, AddonsOk = true, Version = AppState.Version, PveVersion = "pve-manager/9.1.4",
                Env = new() { ["CLUSTER_NAME"] = "homelab", ["CNI_PLUGIN"] = "cilium", ["CLOUDFLARE_DOMAIN"] = "example.net" },
                Nodes = nodes.Select(n => new NodeRow { Name = n.Item1, Role = n.Item2, Ip = n.Item3, Ready = "Ready", Version = "v1.34.2", Cpu = n.Item4 + "%", Mem = n.Item5 + "%", Pods = "18" }).ToList(),
                Vms = nodes.Select((n, i) => new VmRow { Vmid = i == 0 ? 200 : 209 + i, Name = n.Item1, Status = "running", Node = i == 2 ? "pve2" : "pve1" }).ToList(),
                Pods = new[] { "cilium-7xk2p", "coredns-5dd5756b68-2vq8r", "coredns-5dd5756b68-9tzlm", "etcd-homelab-cp-1", "kube-apiserver-homelab-cp-1" }
                    .Select(p => new PodRow { Name = p, Ready = "1/1", Phase = "Running", Restarts = "0", Node = "homelab-cp-1" }).ToList(),
                Addons = addons,
            };
            HetznerCosts.ShowDemo();
            AppState.ShowDemo(snap);

            var topo = new Topology
            {
                Nodes = nodes.Select(n => new Topology.KNode { Name = n.Item1, Roles = n.Item2, Ip = n.Item3, Ready = true, Version = "v1.34.2", CpuPct = n.Item4, MemPct = n.Item5,
                    AllocBytes = n.Item6 * G, UsedBytes = n.Item6 * G * n.Item5 / 100, MemCap = n.Item6 + "Gi", CpuCap = "4" }).ToList(),
            };
            var i2 = 0;
            foreach (var app in new[] { "jellyfin", "immich", "nextcloud", "vaultwarden", "homepage", "traefik", "longhorn", "monitoring", "uptime-kuma" })
                topo.Pods.Add(new Topology.KPod { Ns = app, Name = app + "-0", Phase = "Running", ReadyC = 1, TotalC = 1, Owner = app, OwnerKind = "Deployment", Node = nodes[1 + i2++ % 2].Item1 });
            topo.StorageClasses.Add(new() { Name = "longhorn", Provisioner = "driver.longhorn.io", Default = true });
            foreach (var app in new[] { "homepage", "vaultwarden", "uptime-kuma", "monitoring" })
            {
                topo.Services.Add(new() { Ns = app, Name = app, Type = "ClusterIP", Ports = "80", Selector = new() { ["app"] = app } });
                topo.Ingresses.Add(new() { Ns = app, Name = app, Class = "traefik", CertManager = true, Hosts = { app + ".example.net" }, Backends = { app } });
                if (app == "homepage") continue;
                topo.Pvcs.Add(new() { Ns = app, Name = app + "-data", Status = "Bound", Size = "10Gi", Class = "longhorn" });
                topo.Pods.First(p => p.Ns == app).Claims.Add(app + "-data");
            }
            topo.Services.Add(new() { Ns = "traefik", Name = "traefik", Type = "LoadBalancer", Ports = "80, 443", External = "192.168.1.80", Selector = new() { ["app"] = "traefik" } });
            foreach (var p in topo.Pods) p.Labels["app"] = p.Ns;
            ClusterWatch.Guest Vm(int id, string name, string node, double mem, long max, string type = "qemu") =>
                new() { Vmid = id, Name = name, Node = node, Type = type, Status = "running", Mem = (long)(mem * G), MaxMem = max * G };
            ClusterWatch.ShowDemo(topo, new ClusterWatch.HostState
            {
                Node = "pve1", Mem = 38 * G, MaxMem = 64 * G, Cpu = 0.21, MaxCpu = 16,
                Nodes = new() { new() { Name = "pve1", Status = "online", Mem = 38 * G, MaxMem = 64 * G, Cpu = 0.21, MaxCpu = 16 }, new() { Name = "pve2", Status = "online", Mem = 24 * G, MaxMem = 64 * G, Cpu = 0.12, MaxCpu = 16 } },
                Guests = new() { Vm(200, "homelab-cp-1", "pve1", 3.1, 8), Vm(210, "homelab-worker-1", "pve1", 9.8, 16), Vm(300, "homeassistant", "pve1", 2.2, 4), Vm(211, "homelab-worker-2", "pve2", 7.4, 16) },
                Storages = new() { new() { Name = "local-zfs", Type = "zfspool", Used = 610 * G, Total = 930 * G } },
            }, new() { new() { Kind = "kubeadm", Name = "apiserver", Days = 213 }, new() { Kind = "tls", Name = "wildcard-tls", Days = 61 } });
        }

        static T Find<T>(DependencyObject d) where T : DependencyObject
        {
            for (var i = 0; d != null && i < VisualTreeHelper.GetChildrenCount(d); i++)
            {
                var c = VisualTreeHelper.GetChild(d, i);
                if (c is T hit || (hit = Find<T>(c)) != null) return hit;
            }
            return null;
        }

        /// <summary>Ausgabe eines Laufs bis zu einem bestimmten Punkt.</summary>
        static string[] Sample(string tag)
        {
            var server = new List<string>
            {
                """@@EV {"t":"server","id":"check"}""", """@@EV {"t":"server","id":"up","ip":"203.0.113.24","location":"FSN1-DC10"}""",
                """@@EV {"t":"server","id":"facts","threads":12,"ramGB":64,"disks":["512 GB","512 GB"]}""", """@@EV {"t":"server","id":"debian"}""",
                """@@EV {"t":"server","id":"kernel"}""",
            };
            if (tag == "build3")
            {
                var three = new List<string>();
                for (var i = 1; i <= 3; i++)
                {
                    three.Add($$"""@@EV {"t":"server","id":"up","node":"pve{{i}}","ip":"203.0.113.2{{i}}","location":"FSN1-DC10"}""");
                    foreach (var id in new[] { "debian", "kernel" }.Take(i == 2 ? 1 : 2)) three.Add($$"""@@EV {"t":"server","id":"{{id}}","node":"pve{{i}}"}""");
                }
                three.Add("""@@EV {"t":"server","id":"reboot","node":"pve3"}""");
                return three.ToArray();
            }
            if (tag == "build") server.Add("    Installing the Proxmox kernel");
            if (tag == "build") return server.ToArray();
            var cluster = new[]
            {
                """@@EV {"t":"hosts","nodes":["pve"]}""", """@@EV {"t":"step","idx":13,"total":20,"name":"Join worker nodes","state":"start"}""",
                """@@EV {"t":"vm","name":"hetzner-cp-1","node":"pve","state":"prepared","ip":"10.10.10.200"}""",
                """@@EV {"t":"vm","name":"hetzner-worker-1","node":"pve","state":"prepared","ip":"10.10.10.210"}""", """@@EV {"t":"vm","name":"hetzner-worker-2","node":"pve","state":"started","ip":"10.10.10.211"}""",
            };
            if (tag == "vms") return cluster;
            server.Add("""@@EV {"t":"server","id":"ready"}""");
            server.AddRange(cluster);
            server.AddRange(new[] { ">>> Traefik installieren", ">>> Homepage installieren", ">>> Uptime Kuma installieren" });
            return server.ToArray();
        }

        /// <summary>Jede Seite als PNG speichern, dann beenden.</summary>
        internal static async void Shoot(MainWindow w)
        {
            var root = w.Root;
            root.Width = Width;
            root.Height = Height;
            foreach (var tag in MainWindow.Tags.Distinct().Append("run").Append("rent").Append("order").Append("rent3").Append("order3").Append("build").Append("build2").Append("build3").Append("config2").Append("qr").Append("upgrade").Append("hatest").Append("arch2").Append("arch3").Append("vms"))
            {
                try
                {
                    if (tag == "config2") w.Navigate("config", "TAILSCALE_OAUTH_CLIENT_ID");
                    else w.Navigate(tag switch { "run" => "cluster", "rent" or "order" or "rent3" or "order3" or "build" or "build2" or "build3" => "setup-hetzner", "vms" => "setup-proxmox", "qr" => "addons", "upgrade" => "cluster", "hatest" => "health", "arch2" or "arch3" => "arch", _ => tag });
                    if (tag == "run" && w.Page is Pages.ActionPage page)
                        page.ShowSample("Cluster installieren", "[7/20] cloning VMs ...", "    ✓ homelab-cp-1 created (VMID 200)", "    ✓ homelab-worker-1 created (VMID 210)", "✓ cloning VMs (41s)", "[8/20] starting VMs ...", "WARN: homelab-worker-2 antwortet noch nicht");
                    if (tag is "rent3" or "order3") (w.Page as Pages.HetznerSetupPage)?.ShowGroupDemo(tag == "order3");
                    if (tag is "rent" or "rent3") await Task.Delay(600);   // erst nach dem Layout ist die Höhe bekannt
                    if (tag is "rent" or "rent3" && Find<Microsoft.UI.Xaml.Controls.ScrollViewer>(w.Page as DependencyObject) is { } sv) sv.ChangeView(null, Math.Min(700, sv.ScrollableHeight), null, true);
                    if (tag == "order") (w.Page as Pages.HetznerSetupPage)?.ShowOrderDemo();
                    if (tag is "build" or "build2" or "build3" or "vms" && w.Page is Pages.ActionPage run) run.ShowVisualSample("Hetzner-Server hetzner", tag switch { "vms" => 0, "build3" => 3, _ => 1 }, Sample(tag));
                    if (tag == "upgrade") (w.Page as Pages.ClusterPage)?.ShowUpgradeDemo(true);
                    if (tag == "hatest") (w.Page as Pages.HealthPage)?.ShowHaTestDemo();
                    if (tag is "arch2" or "arch3") (w.Page as Pages.ArchitecturePage)?.ShowDemoView(tag == "arch2" ? 1 : 2, "vaultwarden");
                    if (tag == "qr") MobileQr.ShowDemo(root.XamlRoot);
                    await Task.Delay(tag is "dash" or "apps" ? 2500 : 1200);
                    var bmp = new RenderTargetBitmap();
                    // Ein Dialog liegt über dem Fenster und muss für sich gerendert werden
                    var popup = tag is "order" or "order3" or "qr" ? VisualTreeHelper.GetOpenPopupsForXamlRoot(root.XamlRoot).FirstOrDefault()?.Child : null;
                    if (tag is "order" or "order3" or "qr" && popup == null) throw new InvalidOperationException("Bestellfenster nicht offen");
                    await bmp.RenderAsync(popup ?? root, Width * 2, Height * 2);
                    var px = (await bmp.GetPixelsAsync()).ToArray();
                    using var file = File.Create(Path.Combine(_dir, $"{tag}-{_theme}.png"));
                    var enc = await BitmapEncoder.CreateAsync(BitmapEncoder.PngEncoderId, file.AsRandomAccessStream());
                    enc.SetPixelData(BitmapPixelFormat.Bgra8, BitmapAlphaMode.Premultiplied, (uint)bmp.PixelWidth, (uint)bmp.PixelHeight, 96, 96, px);
                    await enc.FlushAsync();
                    // Es darf immer nur ein Dialog offen sein, der nächste brächte die App sonst zum Absturz
                    foreach (var p in VisualTreeHelper.GetOpenPopupsForXamlRoot(root.XamlRoot))
                        (p.Child as Microsoft.UI.Xaml.Controls.ContentDialog ?? Find<Microsoft.UI.Xaml.Controls.ContentDialog>(p.Child))?.Hide();
                    if (popup != null) await Task.Delay(400);
                }
                catch (Exception ex) { App.Log("Screenshot " + tag, ex); }
            }
            Application.Current.Exit();
        }
    }
}
