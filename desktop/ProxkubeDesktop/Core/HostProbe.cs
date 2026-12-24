using System.Net;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Bestandsaufnahme des Proxmox-Hosts per SSH für den Einrichtungsassistenten und die Spielwiese: Node-Name, RAM,
    /// Kerne, Speicher, vorhandene VMs/Container, Netz. Daraus ein Größenvorschlag, der neben den laufenden Gästen Platz hat.
    /// </summary>
    public static class HostProbe
    {
        public class Storage
        {
            public string Name = "", Type = "";
            public long AvailBytes, TotalBytes;
        }

        public class Guest
        {
            public int Id;
            public string Name = "", Status = "", Kind = "";
            public long MemMiB;
        }

        public class Facts
        {
            public string Node = "", BridgeCidr = "", Gateway = "";
            public long MemTotal, MemAvail;
            public int Cores;
            public List<Storage> Storages = new();
            public List<Guest> Guests = new();
            public HashSet<string> TakenIps = new();

            public long AvailMiB => MemAvail / 1048576;
            public long TotalMiB => MemTotal / 1048576;
            /// <summary>Für neue VMs nutzbar: verfügbarer RAM minus 512 MB Reserve für Proxmox selbst.</summary>
            public long UsableMiB => Math.Max(0, AvailMiB - 512);

            public Storage BestStorage =>
                Storages.OrderByDescending(s => s.Type is "lvmthin" or "zfspool" ? 1 : 0).ThenByDescending(s => s.AvailBytes).FirstOrDefault();

            /// <summary>Erste freie VMID ab start (in Zehnerschritten), so dass count IDs am Stück frei sind.</summary>
            public int FreeVmid(int start, int count)
            {
                var used = Guests.Select(g => g.Id).ToHashSet();
                for (var b = start; b < 9000; b += 10)
                    if (Enumerable.Range(b, Math.Max(1, count)).All(id => !used.Contains(id) && id != 9000)) return b;
                return start;
            }

            /// <summary>Adresse im Netz der Bridge mit diesem letzten Oktett, oder "" ohne erkanntes Netz.</summary>
            public string Ip(int last)
            {
                var ip = BridgeCidr.Split('/')[0];
                var p = ip.Split('.');
                return p.Length == 4 ? $"{p[0]}.{p[1]}.{p[2]}.{last}" : "";
            }

            /// <summary>Erste Adresse ab from, unter der sich (laut ARP-Tabelle des Hosts) nichts meldet – count am Stück.</summary>
            public string FreeIp(int from, int to, int count = 1)
            {
                for (var last = from; last + count - 1 <= to; last++)
                    if (Enumerable.Range(last, count).All(l => Ip(l) is var a && a.Length > 0 && !TakenIps.Contains(a))) return Ip(last);
                return "";
            }
        }

        const string Script =
            "echo node=$(hostname); " +
            "awk '/MemTotal/{print \"memtotal=\"$2*1024} /MemAvailable/{print \"memavail=\"$2*1024}' /proc/meminfo; " +
            "echo cores=$(nproc); " +
            "ip -4 -o addr show vmbr0 2>/dev/null | awk '{print \"bridge=\"$4; exit}'; " +
            "ip route | awk '/^default/{print \"gateway=\"$3; exit}'; " +
            "pvesm status -content images 2>/dev/null | awk 'NR>1 && $3==\"active\"{print \"storage=\"$1\",\"$2\",\"$6\",\"$4}'; " +
            "qm list 2>/dev/null | awk 'NR>1{print \"vm=\"$1\",\"$2\",\"$3\",\"$4}'; " +
            "pct list 2>/dev/null | awk 'NR>1{print \"ct=\"$1\",\"$NF\",\"$2}'; " +
            "ip -4 neigh show dev vmbr0 2>/dev/null | awk '$NF!=\"FAILED\"{print \"neigh=\"$1}'";

        /// <summary>Host abfragen (blockiert – aus Task.Run aufrufen).</summary>
        public static Facts Probe()
        {
            var f = new Facts();
            foreach (var raw in Remote.Text(Script, 30000).Split('\n'))
            {
                var line = raw.Trim();
                var eq = line.IndexOf('=');
                if (eq < 1) continue;
                var (k, v) = (line[..eq], line[(eq + 1)..]);
                var p = v.Split(',');
                switch (k)
                {
                    case "node": f.Node = v; break;
                    case "memtotal": f.MemTotal = (long)double.Parse(v, System.Globalization.CultureInfo.InvariantCulture); break;
                    case "memavail": f.MemAvail = (long)double.Parse(v, System.Globalization.CultureInfo.InvariantCulture); break;
                    case "cores": int.TryParse(v, out f.Cores); break;
                    case "bridge": f.BridgeCidr = v; f.TakenIps.Add(v.Split('/')[0]); break;
                    case "gateway": f.Gateway = v; f.TakenIps.Add(v); break;
                    case "neigh": if (IPAddress.TryParse(v, out _)) f.TakenIps.Add(v); break;
                    case "storage" when p.Length >= 4:
                        f.Storages.Add(new Storage { Name = p[0], Type = p[1], AvailBytes = Num(p[2]) * 1024, TotalBytes = Num(p[3]) * 1024 });
                        break;
                    case "vm" when p.Length >= 4 && int.TryParse(p[0], out var id):
                        f.Guests.Add(new Guest { Id = id, Name = p[1], Status = p[2], MemMiB = Num(p[3]), Kind = "VM" });
                        break;
                    case "ct" when p.Length >= 3 && int.TryParse(p[0], out var cid):
                        f.Guests.Add(new Guest { Id = cid, Name = p[1], Status = p[2], Kind = "Container" });
                        break;
                }
            }
            if (f.MemTotal == 0) throw new InvalidOperationException("Keine Antwort vom Host – ist das ein Proxmox-Host?");
            return f;
        }

        /// <summary>
        /// API-Token für proxkube. proxkube legt darüber die VMs an (klonen, konfigurieren, starten, migrieren, Snapshots) –
        /// er bekommt deshalb dieselben Rechte wie root@pam (privsep 0), wie der Knopf auf der Konfig-Seite.
        /// Ein Token gleichen Namens wird ersetzt, weil Proxmox den geheimen Teil nur beim Anlegen zeigt.
        /// Liefert (id, secret) oder null, wenn es nicht ging.
        /// </summary>
        public static (string id, string secret)? CreateApiToken(string cluster)
        {
            var user = AppState.Cfg.User == "root" ? "root@pam" : null;
            if (user == null) throw new InvalidOperationException($"Token kann nur als root angelegt werden (verbunden als „{AppState.Cfg.User}“)");
            if (!Pk.SafeName(cluster)) throw new InvalidOperationException($"ungültiger Clustername „{cluster}“");
            var name = "proxkube-" + cluster;
            var full = $"{user}!{name}";
            var (code, raw, err) = Remote.Run(
                $"pveum user token remove {user} {name} >/dev/null 2>&1; " +
                $"pveum user token add {user} {name} --privsep 0 --comment 'proxkube Desktop' --output-format json && echo PKD_TOKEN_OK", null, 30000);
            var outp = Remote.Decode(raw);
            var m = System.Text.RegularExpressions.Regex.Match(outp, "\"value\"\\s*:\\s*\"([^\"]+)\"");
            if (m.Success && outp.Contains("PKD_TOKEN_OK")) return (full, m.Groups[1].Value);
            // Ohne Secret im Text: Proxmox-Meldung und Exitcode weitergeben, damit man sieht, woran es lag
            var why = string.Join(" | ", (err + "\n" + outp).Split('\n')
                .Select(l => new string(l.Where(ch => !char.IsControl(ch)).ToArray()).Trim())
                .Where(l => l.Length > 0 && !l.Contains("\"value\"")));
            throw new InvalidOperationException($"pveum auf {AppState.Cfg.Host} (Exitcode {code}): {(why.Length > 0 ? why : "keine Ausgabe")}");
        }

        static long Num(string s) => long.TryParse(s, out var n) ? n : 0;

        public record Plan(int CpMemory, int CpCores, int Workers, int WorkerMemory, int WorkerCores, string Note)
        {
            public int TotalMiB => CpMemory + Workers * WorkerMemory;
            /// <summary>Was nach Kubernetes selbst, Traefik, metrics-server und Homepage für Apps bleibt (grob).</summary>
            public int AppsMiB => Math.Max(0, TotalMiB - 1300 - Workers * 400);
        }

        /// <summary>Größenvorschlag: ein Node bis 12 GB nutzbar (spart RAM), darüber Control-Plane + Worker.</summary>
        public static Plan Recommend(Facts f)
        {
            var usable = (int)f.UsableMiB;
            var cores = Math.Max(1, Math.Min(f.Cores, 4));
            static int Round(int mib) => mib / 512 * 512;
            if (usable < 3072)
                return new Plan(3072, Math.Min(cores, 2), 0, 0, 0,
                    $"Auf dem Host sind nur {usable / 1024.0:0.0} GB frei – für Kubernetes werden mindestens 3 GB gebraucht. " +
                    "Andere VMs/Container verkleinern oder stoppen; der Vorschlag passt dann nicht ohne Weiteres.");
            if (usable < 12288)
            {
                var mem = Math.Min(Round(usable), 8192);
                return new Plan(mem, cores, 0, 0, 0,
                    $"Ein Node (Control-Plane und Apps zusammen) mit {mem / 1024.0:0.#} GB – passt neben den laufenden Gästen ({usable / 1024.0:0.0} GB frei).");
            }
            var worker = Math.Min(Round(usable - 4096), 12288);
            return new Plan(4096, Math.Min(cores, 2), 1, worker, cores,
                $"Control-Plane mit 4 GB und ein Worker mit {worker / 1024.0:0.#} GB für die Apps ({usable / 1024.0:0.0} GB frei).");
        }
    }
}
