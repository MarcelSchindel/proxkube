using System.Text.Json;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Live-Zustand des Clusters für das Architekturdiagramm: ein kubectl-Aufruf für Nodes, Pods, Services,
    /// Ingresses, Volumes und StorageClasses, dazu (falls metrics-server läuft) kubectl top nodes.
    /// </summary>
    public class Topology
    {
        public class KNode
        {
            public string Name = "", Ip = "", Version = "", Roles = "", Os = "";
            public bool Ready;
            public string CpuCap = "", MemCap = "";
            public int CpuPct = -1, MemPct = -1;
            /// <summary>Allokierbarer und (laut metrics-server) belegter Arbeitsspeicher in Bytes; -1 = unbekannt.</summary>
            public long AllocBytes = -1, UsedBytes = -1;
        }

        public class KPod
        {
            public string Ns = "", Name = "", Node = "", Phase = "", Reason = "";
            public int ReadyC, TotalC, Restarts;
            /// <summary>Workload (Deployment/StatefulSet/DaemonSet/Job), aus ownerReferences abgeleitet.</summary>
            public string OwnerKind = "", Owner = "";
            public Dictionary<string, string> Labels = new();
            public List<string> Claims = new();
            /// <summary>Grund des letzten Container-Abbruchs (z. B. OOMKilled) und Zeitpunkt.</summary>
            public string LastTerm = "";
            /// <summary>Warum der Pod nicht eingeplant wird (PodScheduled=False), z. B. „0/1 nodes are available: 1 Insufficient memory“.</summary>
            public string SchedMsg = "";
            public DateTime? LastTermAt;
            /// <summary>"ok", "warn" oder "err".</summary>
            public string State => Reason is "CrashLoopBackOff" or "ImagePullBackOff" or "ErrImagePull" or "CreateContainerConfigError" or "Error" || Phase == "Failed"
                ? "err"
                : Phase == "Succeeded" || (Phase == "Running" && ReadyC == TotalC) ? "ok" : "warn";
        }

        public class KSvc
        {
            public string Ns = "", Name = "", Type = "", Ports = "", External = "";
            public Dictionary<string, string> Selector = new();
            public bool Selects(KPod p) => p.Ns == Ns && Selector.Count > 0 && Selector.All(kv => p.Labels.TryGetValue(kv.Key, out var v) && v == kv.Value);
        }
        public class KIngress
        {
            public string Ns = "", Name = "", Class = "";
            public bool Tls, CertManager;
            public List<string> Hosts = new();
            public List<string> Backends = new();
        }
        public class KPvc { public string Ns = "", Name = "", Status = "", Size = "", Class = ""; }
        public class KStorageClass { public string Name = "", Provisioner = ""; public bool Default; }

        public List<KNode> Nodes = new();
        public List<KPod> Pods = new();
        public List<KSvc> Services = new();
        public List<KIngress> Ingresses = new();
        public List<KPvc> Pvcs = new();
        public List<KStorageClass> StorageClasses = new();
        public string Error = "";
        public bool Ok => Error.Length == 0;
        public DateTime Time = DateTime.Now;

        /// <summary>Im Hintergrund-Thread aufrufen.</summary>
        public static Topology Load()
        {
            var t = new Topology();
            try
            {
                if (!File.Exists(WebUi.KubeconfigPath()))
                {
                    t.Error = "Keine kubeconfig für diesen Cluster gefunden (" + WebUi.KubeconfigPath() + ").";
                    return t;
                }
                var (code, json) = WebUi.Run("get", "nodes,pods,services,ingresses,persistentvolumeclaims,storageclasses",
                    "-A", "-o", "json", "--request-timeout=15s");
                var start = json.IndexOf('{');
                if (code != 0 || start < 0)
                {
                    t.Error = ErrorLine(json) ?? "kubectl get fehlgeschlagen";
                    return t;
                }
                using (var doc = JsonDocument.Parse(json.Substring(start)))
                    foreach (var item in doc.RootElement.GetProperty("items").EnumerateArray())
                        t.Add(item);

                var (tc, top) = WebUi.Run("top", "nodes", "--no-headers", "--request-timeout=8s");
                if (tc == 0)
                    foreach (var line in top.Split('\n', StringSplitOptions.RemoveEmptyEntries))
                    {
                        var f = line.Split(' ', StringSplitOptions.RemoveEmptyEntries);
                        if (f.Length < 5) continue;
                        var n = t.Nodes.FirstOrDefault(x => x.Name == f[0]);
                        if (n == null) continue;
                        n.CpuPct = Pct(f[2]);
                        n.MemPct = Pct(f[4]);
                        n.UsedBytes = Bytes(f[3]);
                    }
            }
            catch (Exception ex)
            {
                t.Error = ex.Message;
            }
            return t;
        }

        /// <summary>Die Fehlermeldung von kubectl; davor steht oft noch angefangenes JSON.</summary>
        static string ErrorLine(string output)
        {
            var lines = (output ?? "").Split('\n').Select(l => l.TrimEnd()).Where(l => l.Length > 0 && !" {}[]\t".Contains(l[0])).ToList();
            string[] starts = { "Unable to connect", "The connection to the server", "error:", "Error from server" };
            return lines.FirstOrDefault(l => starts.Any(l.StartsWith)) ?? lines.LastOrDefault();
        }

        public class KEvent
        {
            public string Type = "", Reason = "", Message = "", Object = "";
            public int Count = 1;
            public DateTime Time;
            public bool Warning => Type == "Warning";
        }

        /// <summary>Kubernetes-Ereignisse eines Namespace, neueste zuerst (Hintergrund-Thread).</summary>
        public static List<KEvent> LoadEvents(string ns)
        {
            var list = new List<KEvent>();
            var (code, json) = WebUi.Run("get", "events", "-n", ns, "-o", "json", "--request-timeout=10s");
            var start = json.IndexOf('{');
            if (code != 0 || start < 0) return list;
            using var doc = JsonDocument.Parse(json.Substring(start));
            foreach (var e in doc.RootElement.GetProperty("items").EnumerateArray())
            {
                var when = Str(e, "lastTimestamp");
                if (when.Length == 0) when = Str(e, "eventTime");
                if (when.Length == 0) when = Str(e, "metadata", "creationTimestamp");
                DateTime.TryParse(when, null, System.Globalization.DateTimeStyles.AdjustToUniversal, out var t);
                list.Add(new KEvent
                {
                    Type = Str(e, "type"),
                    Reason = Str(e, "reason"),
                    Message = Str(e, "message"),
                    Object = Str(e, "involvedObject", "kind") + "/" + Str(e, "involvedObject", "name"),
                    Count = int.TryParse(Str(e, "count"), out var c) && c > 0 ? c : 1,
                    Time = DateTime.SpecifyKind(t, DateTimeKind.Utc).ToLocalTime(),
                });
            }
            return list.OrderByDescending(x => x.Time).ToList();
        }

        static int Pct(string s) => int.TryParse(s.TrimEnd('%'), out var v) ? v : -1;

        static string Str(JsonElement e, params string[] path)
        {
            foreach (var p in path)
            {
                if (e.ValueKind != JsonValueKind.Object || !e.TryGetProperty(p, out e)) return "";
            }
            return e.ValueKind == JsonValueKind.String ? e.GetString() ?? "" : e.ValueKind == JsonValueKind.Number ? e.GetRawText() : "";
        }

        static IEnumerable<JsonElement> Arr(JsonElement e, params string[] path)
        {
            foreach (var p in path)
            {
                if (e.ValueKind != JsonValueKind.Object || !e.TryGetProperty(p, out e)) return Array.Empty<JsonElement>();
            }
            return e.ValueKind == JsonValueKind.Array ? e.EnumerateArray().ToList() : Array.Empty<JsonElement>();
        }

        static Dictionary<string, string> Map(JsonElement e, params string[] path)
        {
            var d = new Dictionary<string, string>();
            foreach (var p in path)
            {
                if (e.ValueKind != JsonValueKind.Object || !e.TryGetProperty(p, out e)) return d;
            }
            if (e.ValueKind == JsonValueKind.Object)
                foreach (var kv in e.EnumerateObject())
                    if (kv.Value.ValueKind == JsonValueKind.String) d[kv.Name] = kv.Value.GetString() ?? "";
            return d;
        }

        void Add(JsonElement item)
        {
            var ns = Str(item, "metadata", "namespace");
            var name = Str(item, "metadata", "name");
            switch (Str(item, "kind"))
            {
                case "Node":
                {
                    var n = new KNode
                    {
                        Name = name,
                        Version = Str(item, "status", "nodeInfo", "kubeletVersion"),
                        Os = Str(item, "status", "nodeInfo", "osImage"),
                        CpuCap = Str(item, "status", "capacity", "cpu"),
                        MemCap = Mem(Str(item, "status", "capacity", "memory")),
                        AllocBytes = Bytes(Str(item, "status", "allocatable", "memory")),
                        Ready = Arr(item, "status", "conditions").Any(c => Str(c, "type") == "Ready" && Str(c, "status") == "True"),
                        Ip = Arr(item, "status", "addresses").Where(a => Str(a, "type") == "InternalIP").Select(a => Str(a, "address")).FirstOrDefault() ?? "",
                    };
                    var roles = new List<string>();
                    if (item.TryGetProperty("metadata", out var md) && md.TryGetProperty("labels", out var labels))
                        foreach (var l in labels.EnumerateObject())
                            if (l.Name.StartsWith("node-role.kubernetes.io/")) roles.Add(l.Name.Substring(24));
                    n.Roles = roles.Count == 0 ? "worker" : string.Join(", ", roles);
                    Nodes.Add(n);
                    break;
                }
                case "Pod":
                {
                    var p = new KPod { Ns = ns, Name = name, Node = Str(item, "spec", "nodeName"), Phase = Str(item, "status", "phase") };
                    p.Labels = Map(item, "metadata", "labels");
                    var owner = Arr(item, "metadata", "ownerReferences").FirstOrDefault();
                    if (owner.ValueKind == JsonValueKind.Object)
                    {
                        p.OwnerKind = Str(owner, "kind");
                        p.Owner = Str(owner, "name");
                        // ReplicaSet "app-5d4f8c7b9" gehört zum Deployment "app"
                        if (p.OwnerKind == "ReplicaSet")
                        {
                            var dash = p.Owner.LastIndexOf('-');
                            if (dash > 0) p.Owner = p.Owner[..dash];
                            p.OwnerKind = "Deployment";
                        }
                    }
                    else { p.OwnerKind = "Pod"; p.Owner = name; }
                    p.Claims.AddRange(Arr(item, "spec", "volumes").Select(v => Str(v, "persistentVolumeClaim", "claimName")).Where(c => c.Length > 0));
                    p.TotalC = Arr(item, "spec", "containers").Count();
                    foreach (var cs in Arr(item, "status", "containerStatuses"))
                    {
                        if (cs.TryGetProperty("ready", out var r) && r.ValueKind == JsonValueKind.True) p.ReadyC++;
                        if (cs.TryGetProperty("restartCount", out var rc) && rc.TryGetInt32(out var rci)) p.Restarts += rci;
                        var why = Str(cs, "state", "waiting", "reason");
                        if (why.Length == 0) why = Str(cs, "state", "terminated", "reason");
                        if (why.Length > 0 && why != "Completed") p.Reason = why;
                        var last = Str(cs, "lastState", "terminated", "reason");
                        if (last.Length > 0 && last != "Completed")
                        {
                            p.LastTerm = last;
                            if (DateTime.TryParse(Str(cs, "lastState", "terminated", "finishedAt"), null, System.Globalization.DateTimeStyles.AdjustToUniversal, out var at))
                                p.LastTermAt = DateTime.SpecifyKind(at, DateTimeKind.Utc).ToLocalTime();
                        }
                    }
                    if (p.Reason.Length == 0) p.Reason = Str(item, "status", "reason");
                    foreach (var cond in Arr(item, "status", "conditions"))
                        if (Str(cond, "type") == "PodScheduled" && Str(cond, "status") == "False") p.SchedMsg = Str(cond, "message");
                    Pods.Add(p);
                    break;
                }
                case "Service":
                {
                    var s = new KSvc { Ns = ns, Name = name, Type = Str(item, "spec", "type") };
                    s.Ports = string.Join(", ", Arr(item, "spec", "ports").Select(p => Str(p, "port")).Where(x => x.Length > 0).Take(3));
                    s.External = Arr(item, "status", "loadBalancer", "ingress").Select(i => Str(i, "ip")).FirstOrDefault(x => x.Length > 0) ?? "";
                    s.Selector = Map(item, "spec", "selector");
                    Services.Add(s);
                    break;
                }
                case "Ingress":
                {
                    var i = new KIngress { Ns = ns, Name = name };
                    i.Hosts.AddRange(Arr(item, "spec", "rules").Select(r => Str(r, "host")).Where(h => h.Length > 0).Distinct());
                    i.Class = Str(item, "spec", "ingressClassName");
                    i.Tls = Arr(item, "spec", "tls").Any();
                    i.CertManager = Str(item, "metadata", "annotations", "cert-manager.io/cluster-issuer").Length > 0
                                    || Str(item, "metadata", "annotations", "cert-manager.io/issuer").Length > 0;
                    foreach (var r in Arr(item, "spec", "rules"))
                        foreach (var path in Arr(r, "http", "paths"))
                            i.Backends.Add(Str(path, "backend", "service", "name"));
                    i.Backends.Add(Str(item, "spec", "defaultBackend", "service", "name"));
                    i.Backends = i.Backends.Where(b => b.Length > 0).Distinct().ToList();
                    Ingresses.Add(i);
                    break;
                }
                case "PersistentVolumeClaim":
                    Pvcs.Add(new KPvc
                    {
                        Ns = ns, Name = name, Status = Str(item, "status", "phase"),
                        Size = Str(item, "status", "capacity", "storage"), Class = Str(item, "spec", "storageClassName"),
                    });
                    break;
                case "StorageClass":
                    StorageClasses.Add(new KStorageClass
                    {
                        Name = name,
                        Provisioner = Str(item, "provisioner"),
                        Default = Str(item, "metadata", "annotations", "storageclass.kubernetes.io/is-default-class") == "true",
                    });
                    break;
            }
        }

        /// <summary>Kubernetes-Mengenangabe ("8039216Ki", "1234Mi", "2Gi", "512M", "1048576") in Bytes; -1 wenn unlesbar.</summary>
        public static long Bytes(string q)
        {
            if (string.IsNullOrWhiteSpace(q)) return -1;
            q = q.Trim();
            var units = new (string suf, double mul)[]
            {
                ("Ki", 1024d), ("Mi", 1024d * 1024), ("Gi", 1024d * 1024 * 1024), ("Ti", 1024d * 1024 * 1024 * 1024),
                ("k", 1e3), ("K", 1e3), ("M", 1e6), ("G", 1e9), ("T", 1e12),
            };
            foreach (var (suf, mul) in units)
                if (q.EndsWith(suf) && double.TryParse(q[..^suf.Length], System.Globalization.NumberStyles.Float, System.Globalization.CultureInfo.InvariantCulture, out var v))
                    return (long)(v * mul);
            return long.TryParse(q, out var b) ? b : -1;
        }

        /// <summary>"8039216Ki" → "7.7 GiB".</summary>
        static string Mem(string q)
        {
            if (q.EndsWith("Ki") && double.TryParse(q[..^2], out var ki)) return $"{ki / 1024 / 1024:0.#} GiB";
            if (q.EndsWith("Mi") && double.TryParse(q[..^2], out var mi)) return $"{mi / 1024:0.#} GiB";
            return q;
        }
    }
}
