using System.IO.Compression;
using System.Text;
using System.Text.RegularExpressions;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Fehlerbericht als ZIP: Versionen, Zustand, fehler.log, die letzten Aktions- und Job-Protokolle und die aktive
    /// Konfiguration. Passwörter, Tokens, Schlüssel und private Schlüsselblöcke werden vorher durch *** ersetzt.
    /// </summary>
    public static class DiagReport
    {
        static readonly Regex SecretLine = new(
            @"(?i)\b([\w.-]*(pass(word)?|passwort|token|secret|api[_-]?key|private[_-]?key|unseal|root[_-]?token|admin[_-]?token|credential)[\w.-]*)([ \t]*[:=][ \t]*)(""?)([^\s""]+)",
            RegexOptions.Compiled);
        static readonly Regex KeyBlock = new(@"-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----", RegexOptions.Compiled);
        static readonly Regex BearerLike = new(@"\b(eyJ[\w-]{10,}\.[\w-]{10,}\.[\w-]{10,}|hvs\.[\w-]{10,}|ghp_[\w]{20,}|github_pat_[\w]{20,})", RegexOptions.Compiled);

        /// <summary>Geheimnisse entfernen (Werte hinter password=/token: …, JWTs, Vault-/GitHub-Tokens, private Schlüssel).</summary>
        public static string Redact(string text)
        {
            if (string.IsNullOrEmpty(text)) return text ?? "";
            text = KeyBlock.Replace(text, "-----PRIVATE KEY ENTFERNT-----");
            text = SecretLine.Replace(text, m => m.Groups[1].Value + m.Groups[4].Value + m.Groups[5].Value + "***");
            return BearerLike.Replace(text, "***");
        }

        /// <summary>Bericht schreiben (Hintergrund-Thread). Rückgabe: Anzahl der Dateien im ZIP.</summary>
        public static int Create(string zipPath)
        {
            if (File.Exists(zipPath)) File.Delete(zipPath);
            using var zip = ZipFile.Open(zipPath, ZipArchiveMode.Create);
            int n = 0;
            void Add(string name, string text)
            {
                var e = zip.CreateEntry(name, CompressionLevel.Optimal);
                using var w = new StreamWriter(e.Open(), new UTF8Encoding(false));
                w.Write(Redact(text));
                n++;
            }
            void AddFile(string name, string path, int maxBytes = 2_000_000)
            {
                try
                {
                    if (!File.Exists(path)) return;
                    var text = EnvFile.Read(path);   // verschlüsselte .env im Klartext (danach geschwärzt)
                    if (text.Length > maxBytes) text = "[… gekürzt …]\n" + text[^maxBytes..];
                    Add(name, text);
                }
                catch (Exception ex) { Add(name + ".fehler.txt", ex.Message); }
            }

            Add("info.txt", Info());
            AddFile("fehler.log", Path.Combine(Config.Dir, "fehler.log"));
            AddFile("config.json", Config.FilePath);
            AddFile("cluster/" + Path.GetFileName(AppState.Cfg.ActiveConfig), AppState.Cfg.ActiveConfig);
            if (Directory.Exists(AppState.HistoryDir))
                foreach (var f in Directory.GetFiles(AppState.HistoryDir, "*.log").OrderByDescending(f => f).Take(15))
                    AddFile("aktionen/" + Path.GetFileName(f), f);
            if (Directory.Exists(Pk.JobDir))
                foreach (var f in Directory.GetFiles(Pk.JobDir, "*.log").OrderByDescending(File.GetLastWriteTime).Take(10))
                    AddFile("jobs/" + Path.GetFileName(f), f);
            if (Pk.EngineOk)
            {
                var (_, status) = Pk.RunQuick("status", 60000);
                Add("proxkube-status.txt", status);
            }
            return n;
        }

        static string Info()
        {
            var sb = new StringBuilder();
            sb.AppendLine($"proxkube Desktop {AppState.Version}");
            sb.AppendLine($"Erstellt: {DateTime.Now:yyyy-MM-dd HH:mm:ss}");
            sb.AppendLine($"Windows: {Environment.OSVersion} · .NET {Environment.Version} · {(Environment.Is64BitOperatingSystem ? "64" : "32")} Bit");
            sb.AppendLine($"Engine: {(Pk.EngineOk ? "vorhanden" : "FEHLT")} ({Pk.EngineDir})");
            if (Pk.EngineOk)
            {
                sb.AppendLine("proxkube: " + Pk.RunQuick("version", 15000, withConfig: false).output.Trim());
                var (_, kv) = Tools.RunQuick(Path.Combine(Pk.EngineDir, "kubectl.exe"), new[] { "version", "--client" }, 15000);
                sb.AppendLine("kubectl: " + kv.Trim().Replace("\n", " · "));
                var (_, hv) = Tools.RunQuick(Path.Combine(Pk.EngineDir, "helm.exe"), new[] { "version", "--short" }, 15000);
                sb.AppendLine("helm: " + hv.Trim());
            }
            sb.AppendLine($"Aktive Konfiguration: {AppState.Cfg.ActiveConfig} · Host: {(AppState.Cfg.HasHost ? AppState.Cfg.Host : "–")} · SSH-Schlüssel: {(AppState.Cfg.HasKey ? "ja" : "nein")}");
            var s = AppState.Snapshot;
            if (s != null)
                sb.AppendLine($"Snapshot {AppState.SnapshotTime:HH:mm:ss}: Host {(s.HostOk ? "ok" : "nicht erreichbar")} · {s.PveVersion} · K8s {(s.K8sReachable ? "erreichbar" : "nicht erreichbar: " + s.K8sError)} · {s.Nodes.Count} Nodes · {s.Vms.Count} VMs · {s.Addons.Count(a => a.Installed)} Add-ons");
            var t = ClusterWatch.Latest;
            if (t != null)
            {
                sb.AppendLine(t.Ok ? $"Cluster {t.Time:HH:mm:ss}: {t.Pods.Count} Pods, davon {t.Pods.Count(p => p.State != "ok")} nicht ok" : "Cluster nicht erreichbar: " + t.Error);
                foreach (var n in t.Nodes) sb.AppendLine($"  Node {n.Name}: {(n.Ready ? "Ready" : "NotReady")} · CPU {n.CpuPct} % · RAM {n.MemPct} % · {n.Version}");
                foreach (var p in t.Pods.Where(p => p.State != "ok").Take(30))
                    sb.AppendLine($"  Pod {p.Ns}/{p.Name}: {p.Phase} {p.Reason} · {p.ReadyC}/{p.TotalC} · {p.Restarts} Neustarts{(p.LastTerm.Length > 0 ? " · zuletzt " + p.LastTerm : "")}");
            }
            var h = ClusterWatch.Host;
            if (h != null) sb.AppendLine($"Proxmox-Host {h.Node}: RAM {h.MemPct:0} % · {h.Guests.Count} Gäste{(h.Error.Length > 0 ? " · Fehler: " + h.Error : "")}");
            foreach (var d in ClusterWatch.Disks.Where(d => d.Pct >= 70)) sb.AppendLine($"  Speicher {d.Kind} {d.Name}: {d.Pct:0} %");
            return sb.ToString();
        }
    }
}
