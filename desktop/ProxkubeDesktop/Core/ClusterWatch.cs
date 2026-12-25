using System.Text.Json;
using Microsoft.UI.Dispatching;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Hintergrund-Wächter: fragt alle 30 Sekunden den Cluster ab (bei offener Architektur-Seite alle 15 s) und
    /// jede Minute den Proxmox-Host (per SSH: pvesh get /cluster/resources). Liefert die Daten für Architektur,
    /// RAM-Anzeigen und den CPU/RAM-Verlauf und meldet neue Probleme als Windows-Benachrichtigung.
    /// </summary>
    public static class ClusterWatch
    {
        public class Guest
        {
            public int Vmid;
            public string Name = "", Type = "", Status = "", Node = "";
            public long Mem, MaxMem;
        }

        public class Storage
        {
            public string Name = "", Type = "";
            public long Used, Total;
            public double Pct => Total > 0 ? 100.0 * Used / Total : 0;
        }

        /// <summary>Belegung eines Dateisystems (Node-Platte oder Volume) laut kubelet.</summary>
        public class DiskUse
        {
            public string Kind = "", Name = "", Node = "";
            public long Used, Capacity;
            public double Pct => Capacity > 0 ? 100.0 * Used / Capacity : 0;
        }

        public class CertInfo
        {
            public string Kind = "", Name = "", Detail = "", Error = "";
            public int Days = -1;
        }

        /// <summary>Ein Proxmox-Host des Clusters (für mehrere Hosts).</summary>
        public class PveNode
        {
            public string Name = "", Status = "";
            public long Mem, MaxMem;
            public double Cpu;
            public int MaxCpu;
            public bool Online => Status == "online";
            public double MemPct => MaxMem > 0 ? 100.0 * Mem / MaxMem : 0;
        }

        public class HostState
        {
            public string Node = "";
            /// <summary>Alle Hosts des Proxmox-Clusters (einer bei Einzelhosts).</summary>
            public List<PveNode> Nodes = new();
            public long Mem, MaxMem;
            public double Cpu;
            public int MaxCpu;
            public List<Guest> Guests = new();
            public List<Storage> Storages = new();
            public DateTime Time = DateTime.Now;
            public string Error = "";
            public double MemPct => MaxMem > 0 ? 100.0 * Mem / MaxMem : 0;
        }

        public readonly record struct Sample(DateTime T, int Cpu, int Mem);

        /// <summary>Letzte Cluster-Abfrage (null = noch keine).</summary>
        public static Topology Latest { get; private set; }
        /// <summary>Letzte Host-Abfrage (null = noch keine oder kein Host konfiguriert).</summary>
        public static HostState Host { get; private set; }
        /// <summary>Node-Platten und Volumes (alle 5 Minuten).</summary>
        public static List<DiskUse> Disks { get; private set; } = new();
        public static DateTime DisksTime { get; private set; }
        /// <summary>Zertifikate (kubeadm + TLS-Secrets, alle 6 Stunden); null = noch nicht geprüft.</summary>
        public static List<CertInfo> Certs { get; private set; }
        public static DateTime CertsTime { get; private set; }
        /// <summary>CPU/RAM-Verlauf je Node, höchstens zwei Stunden.</summary>
        public static readonly Dictionary<string, List<Sample>> History = new();
        /// <summary>Kommt auf dem UI-Thread.</summary>
        public static event Action Changed;
        /// <summary>Architektur-Seite sichtbar → schneller abfragen.</summary>
        public static bool Fast { get; set; }

        static DispatcherQueue _dq;
        static DispatcherQueueTimer _timer;
        static bool _busy, _hadCluster;
        static int _tick;
        static DateTime _lastHost = DateTime.MinValue, _lastDisk = DateTime.MinValue, _lastCerts = DateTime.MinValue;
        static readonly HashSet<string> _active = new(), _seen = new();
        static bool _baseline;
        static string _config;

        public static void Start(DispatcherQueue dq)
        {
            _dq = dq;
            _timer = dq.CreateTimer();
            _timer.Interval = TimeSpan.FromSeconds(15);
            _timer.Tick += (_, _) =>
            {
                // 15-s-Takt: im normalen Modus nur jeden zweiten Takt abfragen
                if (Fast || ++_tick % 2 == 0) RefreshNow();
                Maintenance.Tick();
            };
            _timer.Start();
            _config = AppState.Cfg.ActiveConfig;
            AppState.ConfigChanged += () =>
            {
                AddonGraph.Invalidate();
                // nur bei einem anderen Cluster neu anfangen (gespeicherte Einstellungen lösen das Ereignis auch aus)
                if (AppState.Cfg.ActiveConfig == _config) { RefreshNow(); return; }
                _config = AppState.Cfg.ActiveConfig;
                Latest = null;
                Host = null;
                History.Clear();
                _active.Clear();
                _seen.Clear();
                _baseline = false;
                _hadCluster = false;
                RefreshNow();
            };
            RefreshNow();
        }

        internal static void ShowDemo(Topology topo, HostState host, List<CertInfo> certs) =>
            (Latest, Host, Certs, CertsTime) = (topo, host, certs, DateTime.Now);

        /// <summary>Freier Arbeitsspeicher aller bereiten Nodes in Bytes, -1 wenn unbekannt (kein metrics-server).</summary>
        public static long FreeBytes
        {
            get
            {
                var nodes = Latest?.Nodes.Where(n => n.Ready && n.AllocBytes > 0 && n.UsedBytes >= 0).ToList();
                if (nodes == null || nodes.Count == 0) return -1;
                return nodes.Sum(n => Math.Max(0, n.AllocBytes - n.UsedBytes));
            }
        }

        public static async void RefreshNow()
        {
            if (Demo.On || _busy || !Pk.EngineOk) return;
            _busy = true;
            try
            {
                var wantHost = AppState.Cfg.Ready && DateTime.Now - _lastHost > TimeSpan.FromSeconds(55);
                var topo = await Task.Run(Topology.Load);
                HostState host = null;
                if (wantHost)
                {
                    _lastHost = DateTime.Now;
                    host = await Task.Run(LoadHost);
                }
                if (topo.Ok && DateTime.Now - _lastDisk > TimeSpan.FromMinutes(5))
                {
                    _lastDisk = DateTime.Now;
                    Disks = await Task.Run(() => LoadDisks(topo));
                    DisksTime = DateTime.Now;
                }
                if (topo.Ok && AppState.Cfg.Ready && DateTime.Now - _lastCerts > TimeSpan.FromHours(6))
                {
                    _lastCerts = DateTime.Now;
                    var certs = await Task.Run(LoadCerts);
                    if (certs != null) { Certs = certs; CertsTime = DateTime.Now; }
                }
                Latest = topo;
                if (host != null) Host = host;
                Record(topo);
                Evaluate(topo, host);
                Changed?.Invoke();
            }
            catch (Exception ex)
            {
                App.Log("ClusterWatch", ex);
            }
            finally
            {
                _busy = false;
            }
        }

        static void Record(Topology t)
        {
            if (!t.Ok) return;
            var cutoff = DateTime.Now - TimeSpan.FromHours(2);
            foreach (var n in t.Nodes.Where(n => n.CpuPct >= 0))
            {
                if (!History.TryGetValue(n.Name, out var list)) History[n.Name] = list = new List<Sample>();
                list.Add(new Sample(DateTime.Now, n.CpuPct, n.MemPct));
                list.RemoveAll(x => x.T < cutoff);
            }
        }

        /// <summary>Im Hintergrund-Thread: alle Gäste und Nodes des Proxmox-Clusters mit Speicherbelegung.</summary>
        static HostState LoadHost()
        {
            var h = new HostState();
            try
            {
                var json = Remote.Text("pvesh get /cluster/resources --output-format json", 20000);
                var start = json.IndexOf('[');
                if (start < 0) { h.Error = Remote.FirstLine(json) ?? "keine Antwort"; return h; }
                using var doc = JsonDocument.Parse(json.Substring(start));
                var env = Pk.ReadEnv(AppState.Cfg.ActiveConfig);
                env.TryGetValue("PROXMOX_NODE", out var wanted);
                foreach (var e in doc.RootElement.EnumerateArray())
                {
                    var type = S(e, "type");
                    if (type == "node")
                    {
                        var name = S(e, "node");
                        h.Nodes.Add(new PveNode { Name = name, Status = S(e, "status"), Mem = L(e, "mem"), MaxMem = L(e, "maxmem"), Cpu = D(e, "cpu"), MaxCpu = (int)L(e, "maxcpu") });
                        // mehrere Nodes: den aus der Konfiguration nehmen, sonst den ersten
                        if (h.Node.Length > 0 && name != wanted) continue;
                        h.Node = name;
                        h.Mem = L(e, "mem");
                        h.MaxMem = L(e, "maxmem");
                        h.Cpu = D(e, "cpu");
                        h.MaxCpu = (int)L(e, "maxcpu");
                    }
                    else if (type == "storage" && (S(e, "node") == h.Node || S(e, "node") == wanted || h.Node.Length == 0))
                    {
                        var st = new Storage { Name = S(e, "storage"), Type = S(e, "plugintype"), Used = L(e, "disk"), Total = L(e, "maxdisk") };
                        if (st.Total > 0 && !h.Storages.Any(x => x.Name == st.Name)) h.Storages.Add(st);
                    }
                    else if (type is "qemu" or "lxc")
                    {
                        h.Guests.Add(new Guest
                        {
                            Vmid = (int)L(e, "vmid"), Name = S(e, "name"), Type = type, Status = S(e, "status"), Node = S(e, "node"),
                            Mem = L(e, "mem"), MaxMem = L(e, "maxmem"),
                        });
                    }
                }
                h.Nodes = h.Nodes.OrderBy(n => n.Name).ToList();
                h.Guests = h.Guests.OrderByDescending(g => g.Status == "running").ThenByDescending(g => g.MaxMem).ToList();
            }
            catch (Exception ex)
            {
                h.Error = ex.Message;
            }
            return h;
        }

        /// <summary>kubelet-Statistik je Node: Root-Dateisystem und alle Volumes mit Belegung (Hintergrund-Thread).</summary>
        static List<DiskUse> LoadDisks(Topology t)
        {
            var list = new List<DiskUse>();
            foreach (var n in t.Nodes.Where(n => n.Ready))
            {
                try
                {
                    var (code, json) = WebUi.Run("get", "--raw", $"/api/v1/nodes/{n.Name}/proxy/stats/summary", "--request-timeout=15s");
                    var start = json.IndexOf('{');
                    if (code != 0 || start < 0) continue;
                    using var doc = JsonDocument.Parse(json.Substring(start));
                    var root = doc.RootElement;
                    if (root.TryGetProperty("node", out var node) && node.TryGetProperty("fs", out var fs))
                        list.Add(new DiskUse { Kind = "node", Name = n.Name, Node = n.Name, Used = L(fs, "usedBytes"), Capacity = L(fs, "capacityBytes") });
                    if (!root.TryGetProperty("pods", out var pods)) continue;
                    foreach (var p in pods.EnumerateArray())
                    {
                        if (!p.TryGetProperty("volume", out var vols)) continue;
                        foreach (var v in vols.EnumerateArray())
                        {
                            if (!v.TryGetProperty("pvcRef", out var pvc)) continue;
                            var name = S(pvc, "namespace") + "/" + S(pvc, "name");
                            if (list.Any(x => x.Kind == "pvc" && x.Name == name)) continue;
                            list.Add(new DiskUse { Kind = "pvc", Name = name, Node = n.Name, Used = L(v, "usedBytes"), Capacity = L(v, "capacityBytes") });
                        }
                    }
                }
                catch (Exception ex)
                {
                    App.Log("Disk", ex);
                }
            }
            return list.OrderByDescending(d => d.Pct).ToList();
        }

        /// <summary>proxkube cert-status (Hintergrund-Thread); null bei Fehler.</summary>
        static List<CertInfo> LoadCerts()
        {
            try
            {
                var (code, json) = Pk.RunQuick("cert-status", 180000);
                var start = json.IndexOf('{');
                if (code != 0 || start < 0) return null;
                using var doc = JsonDocument.Parse(json.Substring(start));
                var list = new List<CertInfo>();
                if (doc.RootElement.TryGetProperty("certs", out var arr) && arr.ValueKind == JsonValueKind.Array)
                    foreach (var c in arr.EnumerateArray())
                        list.Add(new CertInfo { Kind = S(c, "kind"), Name = S(c, "name"), Detail = S(c, "detail"), Error = S(c, "error"), Days = (int)(c.TryGetProperty("days", out var d) && d.TryGetInt32(out var dd) ? dd : -1) });
                return list;
            }
            catch (Exception ex)
            {
                App.Log("Certs", ex);
                return null;
            }
        }

        /// <summary>Für die Betrieb-Seite: Zertifikate sofort neu prüfen.</summary>
        public static async Task RefreshCerts()
        {
            var certs = await Task.Run(LoadCerts);
            if (certs != null) { Certs = certs; CertsTime = DateTime.Now; _lastCerts = DateTime.Now; }
            Changed?.Invoke();
        }

        static string S(JsonElement e, string p) => e.TryGetProperty(p, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";
        static long L(JsonElement e, string p) => e.TryGetProperty(p, out var v) && v.ValueKind == JsonValueKind.Number && v.TryGetInt64(out var x) ? x : 0;
        static double D(JsonElement e, string p) => e.TryGetProperty(p, out var v) && v.ValueKind == JsonValueKind.Number ? v.GetDouble() : 0;

        // ------------------------------------------------------------------ Benachrichtigungen

        /// <summary>Neue Probleme melden – jedes nur einmal, bis es behoben ist. Die erste Abfrage legt nur den Ausgangszustand fest.</summary>
        static void Evaluate(Topology t, HostState host)
        {
            var now = new Dictionary<string, (string title, string msg, bool error)>();
            if (!t.Ok)
            {
                // was vorher schon gemeldet war, ist es nach dem Ausfall auch noch
                foreach (var k in _active.Where(k => k != "cluster")) now[k] = ("", "", false);
                if (_hadCluster) now["cluster"] = ("Cluster nicht erreichbar", "Kubernetes antwortet mehrmals hintereinander nicht. Die Übersicht zeigt, woran es liegt.", true);
            }
            else
            {
                _hadCluster = true;
                foreach (var n in t.Nodes)
                {
                    if (!n.Ready) now["node-ready:" + n.Name] = ($"Node {n.Name} nicht bereit", "Kubernetes meldet den Node als NotReady.", true);
                    if (n.MemPct >= 90) now["node-mem:" + n.Name] = ($"{n.Name}: Arbeitsspeicher {n.MemPct} %", "Weitere Pods können nicht mehr starten oder werden beendet (OOM).", false);
                }
                foreach (var g in t.Pods.Where(p => p.State == "err").GroupBy(p => p.Ns + "/" + p.Owner))
                {
                    var p = g.First();
                    now["pod:" + g.Key] = ($"{p.Ns}: {p.Owner} fehlerhaft", $"{p.Name} · {p.Phase}{(p.Reason.Length > 0 ? " (" + p.Reason + ")" : "")}", true);
                }
                foreach (var p in t.Pods.Where(p => p.LastTerm == "OOMKilled" && p.LastTermAt > DateTime.Now.AddMinutes(-10)))
                    now[$"oom:{p.Ns}/{p.Name}:{p.LastTermAt:HHmm}"] = ($"{p.Ns}: {p.Name} wegen Speichermangel beendet", "OOMKilled – der Container hat sein Speicherlimit oder der Node seinen RAM überschritten.", true);
                var vault = t.Pods.FirstOrDefault(p => p.Ns == "vault" && p.Name == "vault-0");
                if (vault != null && vault.Phase == "Running" && vault.ReadyC < vault.TotalC)
                    now["vault"] = ("Vault ist versiegelt", "Sicherung → Vault → Jetzt entsiegeln (oder automatisch entsiegeln lassen).", false);
            }
            foreach (var d in Disks.Where(d => d.Pct >= 85))
                now["disk:" + d.Kind + ":" + d.Name] = ($"{(d.Kind == "node" ? "Platte von " + d.Name : "Volume " + d.Name)} zu {d.Pct:0} % voll",
                    d.Kind == "node" ? "Ist sie voll, verdrängt Kubernetes Pods (DiskPressure). Platte vergrößern oder alte Images/Logs aufräumen." : "Volume vergrößern oder Daten aufräumen, sonst schreibt die Anwendung nicht mehr.", false);
            foreach (var st in (host ?? Host)?.Storages.Where(x => x.Pct >= 85) ?? Enumerable.Empty<Storage>())
                now["storage:" + st.Name] = ($"Proxmox-Speicher {st.Name} zu {st.Pct:0} % voll", "Wird er voll, bleiben VMs stehen. Alte Snapshots/Backups löschen oder Speicher erweitern.", false);
            foreach (var c in Certs?.Where(c => c.Days >= 0 && c.Days < 30) ?? Enumerable.Empty<CertInfo>())
                now["cert:" + c.Name] = ($"Zertifikat läuft in {c.Days} Tagen ab", $"{c.Name}{(c.Detail.Length > 0 ? " (" + c.Detail + ")" : "")} – unter Zustand → Zertifikate erneuern.", c.Days < 7);
            // der Host wird seltener abgefragt als der Cluster, dazwischen gilt der letzte Stand
            var pve = host ?? Host;
            if (pve != null && pve.Error.Length == 0 && pve.MemPct >= 90)
                now["host-mem"] = ($"Proxmox-Host: Arbeitsspeicher {pve.MemPct:0} %", "Alle VMs teilen sich diesen Speicher – eine VM verkleinern oder ein Add-on entfernen.", false);

            // Während proxkube selbst am Cluster arbeitet (Ausfalltest, Upgrade …), sind Ausfälle erwartet.
            // Gemeldet wird danach, was dann noch besteht.
            var working = AppState.Main?.Busy == true;
            foreach (var (key, (title, msg, error)) in now)
            {
                if (!_baseline || title.Length == 0) { _active.Add(key); continue; }
                // erst beim zweiten Mal melden: ein einzelner Aussetzer ist kein Problem
                if (_active.Contains(key) || working || !_seen.Contains(key)) continue;
                _active.Add(key);
                if (AppState.Cfg.Notify) Tray.Notify(title, msg, error);
            }
            _active.RemoveWhere(k => !now.ContainsKey(k));
            _seen.Clear();
            if (!working) _seen.UnionWith(now.Keys);
            _baseline = true;
        }
    }
}
