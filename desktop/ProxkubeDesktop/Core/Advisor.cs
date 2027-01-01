namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Geführte Problemlösung: erkennt aus dem Live-Zustand typische Probleme (OOMKilled, Absturzschleife, Image fehlt,
    /// kein Platz, Volume fehlt, Vault versiegelt, Node weg, Platte voll …) und schlägt passende Schritte vor.
    /// </summary>
    public static class Advisor
    {
        /// <summary>Kind: logs | logs-prev | restart | retry | nav | run | unseal</summary>
        public record Fix(string Label, string Kind, string Ns = "", string Target = "", List<string> Pods = null);

        public record Issue(string Severity, string Ns, string Title, string Cause, string Advice, List<Fix> Fixes);

        /// <summary>
        /// Nicht bereite Nodes. Liegen sie alle auf einem Proxmox-Host, der offline ist oder dessen Cluster-VMs alle aus
        /// sind, wird daraus eine Meldung „Host ausgefallen“ (mit den betroffenen VMs) statt je Node einer.
        /// </summary>
        static void NodeIssues(Topology t, List<Issue> list)
        {
            var notReady = t.Nodes.Where(n => !n.Ready).Select(n => n.Name).ToList();
            if (notReady.Count == 0) return;
            var nav = new List<Fix> { new("Zur Architektur", "nav", Target: "arch"), new("Zustand", "nav", Target: "health") };
            var host = ClusterWatch.Host;
            var guests = host?.Guests ?? new List<ClusterWatch.Guest>();
            var handled = new HashSet<string>();
            if (host != null && host.Nodes.Count > 1)
            {
                foreach (var pve in host.Nodes)
                {
                    var onHost = guests.Where(g => g.Node == pve.Name && g.Type == "qemu").ToList();
                    var nodesHere = notReady.Where(n => onHost.Any(g => g.Name == n)).ToList();
                    if (nodesHere.Count == 0) continue;
                    var allDown = !pve.Online || onHost.Where(g => g.Name.Length > 0 && !g.Name.EndsWith("-template")).All(g => g.Status != "running");
                    if (!allDown) continue;
                    // Bei einem Host-Ausfall meldet Proxmox für seine VMs noch den letzten Stand („running“) –
                    // dann sind alle seine VMs betroffen.
                    var down = onHost.Where(g => (!pve.Online || g.Status != "running") && g.Name.Length > 0 && !g.Name.EndsWith("-template"))
                        .Select(g => g.Name).ToList();
                    var stillReady = t.Nodes.Count(n => n.Ready);
                    list.Add(new Issue("err", "", $"Proxmox-Host {pve.Name} ist ausgefallen",
                        (pve.Online ? "Alle Cluster-VMs auf diesem Host sind aus" : "Der Host ist offline") + ": " + string.Join(", ", down) + ".",
                        $"Der Cluster läuft mit {stillReady} von {t.Nodes.Count} Nodes weiter. Host wieder einschalten – " +
                        "die VMs starten mit ihm (Autostart) und treten dem Cluster von selbst wieder bei.", nav));
                    handled.UnionWith(nodesHere);
                }
            }
            foreach (var n in notReady.Where(n => !handled.Contains(n)))
            {
                var g = guests.FirstOrDefault(x => x.Name == n);
                if (g != null && g.Status != "running")
                    list.Add(new Issue("err", "", $"VM {n} ist ausgeschaltet",
                        $"Die VM steht auf {(g.Node.Length > 0 ? g.Node : "dem Proxmox-Host")} auf „{g.Status}“.",
                        "In Proxmox starten – der Node tritt dem Cluster danach von selbst wieder bei.", nav));
                else
                    list.Add(new Issue("err", "", $"Node {n} ist nicht bereit",
                        "Kubelet meldet sich nicht – VM hängt, Netzwerk weg oder Speicher voll.",
                        "Auf dem Proxmox-Host prüfen, ob die VM reagiert; sonst neu starten.", nav));
            }
        }

        public static List<Issue> Analyze(Topology t, string onlyNs = null)
        {
            var list = new List<Issue>();
            if (t == null || !t.Ok) return list;

            NodeIssues(t, list);

            var nodeMem = t.Nodes.Where(n => n.MemPct >= 0).ToDictionary(n => n.Name, n => n.MemPct);
            foreach (var g in t.Pods.Where(p => onlyNs == null || p.Ns == onlyNs).GroupBy(p => (p.Ns, p.OwnerKind, p.Owner)))
            {
                var pods = g.ToList();
                var names = pods.Select(p => p.Name).ToList();
                var (ns, kind, owner) = g.Key;
                var restartable = kind is "Deployment" or "StatefulSet" or "DaemonSet";
                var workload = (kind == "Deployment" ? "deployment/" : kind == "StatefulSet" ? "statefulset/" : "daemonset/") + owner;
                var p0 = pods.First();

                var oom = pods.FirstOrDefault(p => p.LastTerm == "OOMKilled" || p.Reason == "OOMKilled");
                if (oom != null && (oom.State != "ok" || oom.LastTermAt > DateTime.Now.AddHours(-1)))
                {
                    var mem = nodeMem.TryGetValue(oom.Node, out var m) ? m : -1;
                    var fixes = new List<Fix> { new("Logs vor dem Absturz", "logs-prev", ns, Pods: names) };
                    if (mem >= 85) fixes.Add(new Fix("VM vergrößern", "nav", Target: "cluster"));
                    list.Add(new Issue("err", ns, $"{owner} wird wegen Speichermangel beendet (OOMKilled)",
                        mem >= 85 ? $"Der Node {oom.Node} ist zu {mem} % belegt – es ist schlicht kein RAM mehr frei." : "Der Container überschreitet sein eigenes Speicherlimit.",
                        mem >= 85 ? "VM vergrößern oder ein anderes Add-on entfernen." : "Speicherlimit des Add-ons erhöhen (Helm-Werte) oder die Last verringern.",
                        fixes));
                    continue;
                }
                if (pods.Any(p => p.Reason == "CrashLoopBackOff"))
                {
                    var fixes = new List<Fix> { new("Logs vor dem Absturz", "logs-prev", ns, Pods: names) };
                    if (restartable) fixes.Add(new Fix("Neu starten", "restart", ns, workload));
                    list.Add(new Issue("err", ns, $"{owner} startet immer wieder neu",
                        $"Der Container beendet sich direkt nach dem Start ({p0.Restarts} Neustarts).",
                        "Die letzten Zeilen der Logs vor dem Absturz nennen meist den Grund (fehlende Einstellung, Datenbank nicht erreichbar …).",
                        fixes));
                    continue;
                }
                if (pods.Any(p => p.Reason is "ImagePullBackOff" or "ErrImagePull"))
                {
                    list.Add(new Issue("err", ns, $"{owner}: Container-Image kann nicht geladen werden",
                        "Name/Version des Images falsch, Registry nicht erreichbar oder Anmeldung fehlt (private Registry).",
                        "Internetverbindung der Nodes prüfen; bei einem Add-on hilft oft „Aktualisieren“ (neues Image).",
                        new List<Fix> { new("Erneut versuchen", "retry", ns, Pods: names), new("Zu den Add-ons", "nav", Target: "addons") }));
                    continue;
                }
                if (pods.Any(p => p.Reason == "CreateContainerConfigError"))
                {
                    var fixes = new List<Fix> { new("Ereignisse ansehen", "nav", ns, "arch") };
                    if (restartable) fixes.Add(new Fix("Neu starten", "restart", ns, workload));
                    list.Add(new Issue("err", ns, $"{owner}: Konfiguration fehlt",
                        "Ein Secret oder eine ConfigMap, die der Container braucht, existiert nicht (oft nach abgebrochener Installation).",
                        "Das Add-on erneut installieren bzw. aktualisieren; die Ereignisse nennen das fehlende Objekt.",
                        fixes));
                    continue;
                }
                var pending = pods.FirstOrDefault(p => p.Phase == "Pending" && p.SchedMsg.Length > 0);
                if (pending != null)
                {
                    var msg = pending.SchedMsg;
                    if (msg.Contains("Insufficient memory") || msg.Contains("Insufficient cpu"))
                        list.Add(new Issue("warn", ns, $"{owner} findet keinen Platz im Cluster",
                            msg.Contains("memory") ? "Kein Node hat genug freien RAM für die angeforderte Menge." : "Kein Node hat genug freie CPU.",
                            "VM vergrößern, einen Worker hinzufügen oder ein anderes Add-on entfernen.",
                            new List<Fix> { new("VM vergrößern / Worker", "nav", Target: "cluster") }));
                    else if (msg.Contains("ReadWriteOncePod"))
                        list.Add(new Issue("warn", ns, $"{owner} wartet auf ein Volume",
                            "Ein anderer Pod hat das Volume geöffnet, und es ist nur für einen gedacht.",
                            "Meist löst sich das von selbst, sobald der andere Pod beendet ist.",
                            new List<Fix>()));
                    else if (msg.Contains("PersistentVolumeClaim"))
                        list.Add(new Issue("warn", ns, $"{owner} wartet auf ein Volume",
                            "Für das Volume gibt es keine passende StorageClass, oder sie ist nicht als Standard markiert.",
                            "„Local Path Storage“ (kleine Cluster) oder Longhorn installieren.",
                            new List<Fix> { new("Zu den Add-ons", "nav", Target: "addons") }));
                    else if (msg.Contains("taint"))
                        list.Add(new Issue("warn", ns, $"{owner} darf auf keinem Node laufen",
                            "Die Nodes tragen einen Taint (z. B. control-plane), den der Pod nicht toleriert.",
                            "Bei nur einem Node unter Konfiguration CP_TAINTS so setzen, dass der Control-Plane-Taint entfernt wird – oder einen Worker hinzufügen.",
                            new List<Fix> { new("Zur Konfiguration", "nav", Target: "config") }));
                    else
                        list.Add(new Issue("warn", ns, $"{owner} wird nicht gestartet", msg, "Die Meldung oben nennt den Grund.", new List<Fix>()));
                    continue;
                }
                if (ns == "vault" && pods.Any(p => p.Name == "vault-0" && p.Phase == "Running" && p.ReadyC < p.TotalC))
                {
                    list.Add(new Issue("warn", ns, "Vault ist versiegelt",
                        "Nach jedem Neustart verschließt Vault seine Daten, bis es mit den Schlüsseln entsiegelt wird.",
                        "Entsiegeln und danach unter Sicherung „Automatisch entsiegeln“, dann passiert das künftig von selbst.",
                        new List<Fix> { new("Jetzt entsiegeln", "unseal"), new("Zur Sicherung", "nav", Target: "backup") }));
                    continue;
                }
                var notReady = pods.Where(p => p.Phase == "Running" && p.ReadyC < p.TotalC).ToList();
                if (notReady.Count > 0 && notReady.All(p => p.Restarts > 3))
                {
                    var fixes = new List<Fix> { new("Logs", "logs", ns, Pods: names) };
                    if (restartable) fixes.Add(new Fix("Neu starten", "restart", ns, workload));
                    list.Add(new Issue("warn", ns, $"{owner} läuft, ist aber nicht bereit",
                        "Die Bereitschaftsprüfung schlägt fehl – die Anwendung hängt oder wartet auf einen anderen Dienst.",
                        "In den Logs nach Verbindungsfehlern suchen.", fixes));
                }
            }

            if (onlyNs == null)
                foreach (var d in ClusterWatch.Disks.Where(d => d.Pct >= 90))
                    list.Add(new Issue("err", d.Kind == "pvc" ? d.Name.Split('/')[0] : "", $"{(d.Kind == "node" ? "Platte von " + d.Name : "Volume " + d.Name)} ist zu {d.Pct:0} % voll",
                        d.Kind == "node" ? "Bei voller Platte verdrängt Kubernetes Pods (DiskPressure) und startet keine neuen." : "Die Anwendung kann bald nichts mehr schreiben.",
                        d.Kind == "node" ? "Platte der VM in Proxmox vergrößern oder alte Images aufräumen (crictl rmi --prune auf dem Node)." : "Volume vergrößern oder Daten aufräumen.",
                        new List<Fix> { new("Speicherplatz ansehen", "nav", Target: "health") }));

            return list.OrderBy(i => i.Severity == "err" ? 0 : 1).ToList();
        }
    }
}
