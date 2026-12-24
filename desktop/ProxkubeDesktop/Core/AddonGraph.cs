using System.Text.Json;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Abhängigkeiten der Add-ons laut proxkube (`proxkube addon-deps`) – dieselbe Liste, die auch die
    /// Installationsprüfung verwendet. Wird pro Cluster-Konfiguration einmal geladen.
    /// </summary>
    public static class AddonGraph
    {
        public class Dep
        {
            public string Addon = "", Env = "", Reason = "";
            public bool Hard;
            /// <summary>Kurzname für Linien: Speicher, Ingress, LoadBalancer …</summary>
            public string Kind =>
                Reason.Contains("storage", StringComparison.OrdinalIgnoreCase) ? "Speicher"
                : Reason.Contains("LoadBalancer", StringComparison.OrdinalIgnoreCase) ? "LoadBalancer"
                : Reason.Contains("OAuth", StringComparison.OrdinalIgnoreCase) ? "Login (OAuth)"
                : Reason.Contains("ACME", StringComparison.OrdinalIgnoreCase) ? "ACME-Challenge"
                : Reason.Contains("ingress", StringComparison.OrdinalIgnoreCase) ? "Ingress"
                : "benötigt";
        }

        public class Info
        {
            public string Name = "", Namespace = "", Category = "";
            /// <summary>Geschätzter RAM-Bedarf (MiB) laut proxkube, 0 = nicht geschätzt.</summary>
            public long MemMiB;
            public List<Dep> Deps = new();
        }

        static Dictionary<string, Info> _cache;
        static string _cacheKey;
        public static string Error { get; private set; } = "";

        /// <summary>Nach Änderung der Konfiguration neu laden (z. B. MONITORING_PROFILE ändert den Speicherbedarf).</summary>
        public static void Invalidate() => _cache = null;

        public static Dictionary<string, Info> Cached => _cacheKey == AppState.Cfg.ActiveConfig ? _cache : null;

        /// <summary>Im Hintergrund-Thread aufrufen.</summary>
        public static Dictionary<string, Info> Load()
        {
            var key = AppState.Cfg.ActiveConfig;
            if (_cache != null && _cacheKey == key) return _cache;
            var map = new Dictionary<string, Info>();
            try
            {
                var (code, json) = Pk.RunQuick("addon-deps", 30000);
                var start = json.IndexOf('{');
                if (code != 0 || start < 0)
                {
                    Error = "proxkube addon-deps: " + (Remote.FirstLine(json) ?? "keine Ausgabe") + " (Engine zu alt? Update installieren)";
                    return map;
                }
                using var doc = JsonDocument.Parse(json.Substring(start));
                foreach (var a in doc.RootElement.GetProperty("addons").EnumerateArray())
                {
                    var info = new Info
                    {
                        Name = S(a, "name"),
                        Namespace = S(a, "namespace"),
                        Category = S(a, "category"),
                        MemMiB = a.TryGetProperty("memMiB", out var m) && m.TryGetInt64(out var mm) ? mm : 0,
                    };
                    if (a.TryGetProperty("deps", out var deps) && deps.ValueKind == JsonValueKind.Array)
                        foreach (var d in deps.EnumerateArray())
                            info.Deps.Add(new Dep
                            {
                                Addon = S(d, "addon"),
                                Env = S(d, "env"),
                                Reason = S(d, "reason"),
                                Hard = d.TryGetProperty("hard", out var h) && h.ValueKind == JsonValueKind.True,
                            });
                    map[info.Name] = info;
                }
                Error = "";
                _cache = map;
                _cacheKey = key;
            }
            catch (Exception ex)
            {
                Error = ex.Message;
            }
            return map;
        }

        static string S(JsonElement e, string p) => e.TryGetProperty(p, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";
    }
}
