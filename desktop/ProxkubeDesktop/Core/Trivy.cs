using System.IO.Compression;
using System.Net.Http;
using System.Text.Json;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Sicherheits-Scan der Container-Images im Cluster mit Trivy (Aqua Security). trivy.exe wird beim ersten Scan
    /// nach %LOCALAPPDATA%\ProxkubeDesktop\tools geladen, die Schwachstellen-Datenbank (~70 MB) legt Trivy dort ab.
    /// Gescannt wird auf diesem PC – im Cluster wird nichts installiert.
    /// </summary>
    public static class Trivy
    {
        public class Vuln
        {
            public string Id = "", Pkg = "", Installed = "", Fixed = "", Severity = "", Title = "", Url = "";
            public bool Fixable => Fixed.Length > 0;
        }

        public class Finding
        {
            public string Image = "", Namespaces = "", Error = "";
            public int Critical, High;
            /// <summary>Kritisch/hoch mit bereits veröffentlichter Korrektur – nur diese senkt ein Update.</summary>
            public int Fixable;
            public List<string> Top = new();
            public List<Vuln> Vulns = new();
        }

        public static string ToolDir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "ProxkubeDesktop", "tools");
        static string Exe => Path.Combine(ToolDir, "trivy.exe");
        static string CacheDir => Path.Combine(ToolDir, "trivy-cache");

        /// <summary>Letzter Scan (null = noch keiner).</summary>
        public static List<Finding> Last { get; private set; }
        public static DateTime LastTime { get; private set; }

        /// <summary>trivy.exe laden, falls noch nicht vorhanden (neueste Version von GitHub).</summary>
        static async Task EnsureAsync(Action<string> progress)
        {
            if (File.Exists(Exe)) return;
            Directory.CreateDirectory(ToolDir);
            progress("Lade Trivy (einmalig) …");
            using var http = new HttpClient();
            http.DefaultRequestHeaders.UserAgent.ParseAdd("proxkube-desktop");
            var json = await http.GetStringAsync("https://api.github.com/repos/aquasecurity/trivy/releases/latest");
            using var doc = JsonDocument.Parse(json);
            var url = doc.RootElement.GetProperty("assets").EnumerateArray()
                .Select(a => a.GetProperty("browser_download_url").GetString() ?? "")
                .FirstOrDefault(u => u.EndsWith("windows-64bit.zip", StringComparison.OrdinalIgnoreCase))
                ?? throw new InvalidOperationException("Kein Windows-Download im aktuellen Trivy-Release gefunden.");
            var zip = Path.Combine(ToolDir, "trivy.zip");
            await using (var s = await http.GetStreamAsync(url))
            await using (var f = File.Create(zip))
                await s.CopyToAsync(f);
            using (var archive = ZipFile.OpenRead(zip))
            {
                var entry = archive.Entries.FirstOrDefault(e => e.Name.Equals("trivy.exe", StringComparison.OrdinalIgnoreCase))
                            ?? throw new InvalidOperationException("trivy.exe fehlt im Archiv.");
                entry.ExtractToFile(Exe, true);
            }
            File.Delete(zip);
        }

        /// <summary>Alle Images der laufenden Pods mit ihren Namespaces (Hintergrund-Thread).</summary>
        static Dictionary<string, SortedSet<string>> ClusterImages()
        {
            var (code, outp) = WebUi.Run("get", "pods", "-A", "-o",
                "jsonpath={range .items[*]}{.metadata.namespace}{\"\\t\"}{range .spec.containers[*]}{.image}{\" \"}{end}{\"\\n\"}{end}");
            if (code != 0) throw new InvalidOperationException(Remote.FirstLine(outp) ?? "kubectl get pods fehlgeschlagen");
            var map = new Dictionary<string, SortedSet<string>>();
            foreach (var line in outp.Split('\n', StringSplitOptions.RemoveEmptyEntries))
            {
                var parts = line.Split('\t');
                if (parts.Length < 2) continue;
                foreach (var img in parts[1].Split(' ', StringSplitOptions.RemoveEmptyEntries))
                {
                    if (!map.TryGetValue(img, out var set)) map[img] = set = new SortedSet<string>();
                    set.Add(parts[0].Trim());
                }
            }
            return map;
        }

        /// <summary>Scan aller Images; progress kommt auf einem Hintergrund-Thread.</summary>
        public static async Task<List<Finding>> ScanAsync(Action<string> progress)
        {
            await EnsureAsync(progress);
            var images = await Task.Run(ClusterImages);
            var results = new List<Finding>();
            int i = 0;
            foreach (var (image, nss) in images.OrderBy(kv => kv.Key))
            {
                i++;
                progress($"Scanne {i}/{images.Count}: {image}" + (i == 1 ? " (beim ersten Mal wird die Datenbank geladen)" : ""));
                var f = new Finding { Image = image, Namespaces = string.Join(", ", nss) };
                var (code, outp) = await Task.Run(() => Tools.RunQuick(Exe, new[]
                {
                    "image", "--quiet", "--scanners", "vuln", "--severity", "HIGH,CRITICAL", "--format", "json",
                    "--cache-dir", CacheDir, "--timeout", "10m", image,
                }, 15 * 60 * 1000));
                var start = outp.IndexOf('{');
                if (code != 0 || start < 0)
                {
                    f.Error = Remote.FirstLine(outp) ?? "Scan fehlgeschlagen";
                }
                else
                {
                    try
                    {
                        using var doc = JsonDocument.Parse(outp.Substring(start));
                        static string P(JsonElement e, string n) => e.TryGetProperty(n, out var x) && x.ValueKind == JsonValueKind.String ? x.GetString() ?? "" : "";
                        if (doc.RootElement.TryGetProperty("Results", out var res) && res.ValueKind == JsonValueKind.Array)
                            foreach (var r in res.EnumerateArray())
                                if (r.TryGetProperty("Vulnerabilities", out var vs) && vs.ValueKind == JsonValueKind.Array)
                                    foreach (var v in vs.EnumerateArray())
                                    {
                                        var id = P(v, "VulnerabilityID");
                                        var url = P(v, "PrimaryURL");
                                        f.Vulns.Add(new Vuln
                                        {
                                            Id = id, Pkg = P(v, "PkgName"), Installed = P(v, "InstalledVersion"), Fixed = P(v, "FixedVersion"),
                                            Severity = P(v, "Severity"), Title = P(v, "Title"),
                                            Url = url.Length > 0 ? url : "https://avd.aquasec.com/nvd/" + id.ToLowerInvariant(),
                                        });
                                    }
                        // dieselbe Lücke in mehreren Paketen/Ebenen nur einmal zählen
                        f.Vulns = f.Vulns.GroupBy(v => (v.Id, v.Pkg)).Select(g => g.First())
                            .OrderBy(v => v.Severity == "CRITICAL" ? 0 : 1).ThenBy(v => v.Fixable ? 0 : 1).ToList();
                        f.Critical = f.Vulns.Count(v => v.Severity == "CRITICAL");
                        f.High = f.Vulns.Count(v => v.Severity == "HIGH");
                        f.Fixable = f.Vulns.Count(v => v.Fixable);
                        f.Top = f.Vulns.Select(v => $"{v.Id} ({v.Pkg})").Distinct().Take(5).ToList();
                    }
                    catch (Exception ex)
                    {
                        f.Error = ex.Message;
                    }
                }
                results.Add(f);
            }
            Last = results.OrderByDescending(r => r.Critical).ThenByDescending(r => r.High).ToList();
            LastTime = DateTime.Now;
            return Last;
        }
    }
}
