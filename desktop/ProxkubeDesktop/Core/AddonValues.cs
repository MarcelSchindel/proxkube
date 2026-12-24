using System.Text.Json;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Eigene Helm-Werte je Add-on. proxkube liest sie aus &lt;Cluster&gt;.addon-values\&lt;addon&gt;.yaml neben der
    /// Cluster-Konfiguration (clusters\homelab.env → clusters\homelab.addon-values\harbor.yaml) und übergibt sie als
    /// letzte Werte-Datei – sie gewinnen also gegen alles, was proxkube selbst erzeugt.
    /// Vor jedem Speichern landet der alte Stand unter clusters\.history\homelab.addon-values\&lt;addon&gt;\ (die letzten 30).
    /// </summary>
    public static class AddonValues
    {
        public sealed class Report
        {
            public string Addon = "";
            public bool Helm;
            public string Release = "", Namespace = "", Chart = "";
            public string Generated = "", GeneratedError = "";
            public string Override = "", OverridePath = "", OverrideError = "";
            public string Deployed = "", DeployedError = "";
        }

        /// <summary>Wird statt Geheimnissen angezeigt – darf nie als eigener Wert gespeichert werden.</summary>
        public const string Masked = "••••••";

        public static string DirFor(string config) =>
            Path.Combine(Path.GetDirectoryName(config) ?? Config.ClustersDir, Path.GetFileNameWithoutExtension(config) + ".addon-values");

        public static string PathFor(string config, string addon) => Path.Combine(DirFor(config), addon + ".yaml");

        static string HistoryDir(string config, string addon) =>
            Path.Combine(Path.GetDirectoryName(config) ?? Config.ClustersDir, ".history", Path.GetFileNameWithoutExtension(config) + ".addon-values", addon);

        /// <summary>proxkube addon values &lt;name&gt; --json (im Hintergrund-Thread aufrufen).</summary>
        public static Report Load(string addon)
        {
            var (code, output) = Pk.RunQuick($"addon values {addon} --json", 60000);
            // stderr ist mit in der Ausgabe – nur den JSON-Teil nehmen
            int a = output.IndexOf('{'), b = output.LastIndexOf('}');
            if (a < 0 || b < a) throw new InvalidOperationException(code == 0 ? "Keine Antwort von proxkube." : output.Trim());
            using var doc = JsonDocument.Parse(output[a..(b + 1)]);
            var r = doc.RootElement;
            string S(string k) => r.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";
            return new Report
            {
                Addon = S("addon"),
                Helm = r.TryGetProperty("helm", out var h) && h.ValueKind == JsonValueKind.True,
                Release = S("release"), Namespace = S("namespace"), Chart = S("chart"),
                Generated = S("generated"), GeneratedError = S("generated_error"),
                Override = S("override"), OverridePath = S("override_path"), OverrideError = S("override_error"),
                Deployed = S("deployed"), DeployedError = S("deployed_error"),
            };
        }

        /// <summary>
        /// Eigene Werte prüfen und speichern lassen (proxkube validiert das YAML). Leerer Text entfernt sie.
        /// Gibt null zurück oder die Fehlermeldung.
        /// </summary>
        public static string Save(string addon, string text)
        {
            if (text.Contains(Masked)) return "Der Text enthält maskierte Geheimnisse (" + Masked + "). Bitte echte Werte eintragen oder die Zeile entfernen.";
            var tmp = Path.Combine(Path.GetTempPath(), $"pkd-values-{Guid.NewGuid():N}.yaml");
            try
            {
                File.WriteAllText(tmp, text.Replace("\r\n", "\n"), new System.Text.UTF8Encoding(false));
                Backup(AppState.Cfg.ActiveConfig, addon);
                var (code, output) = Pk.RunQuick($"addon values {addon} --save \"{tmp}\"", 30000);
                return code == 0 ? null : output.Trim();
            }
            finally
            {
                try { File.Delete(tmp); } catch { }
            }
        }

        static void Backup(string config, string addon)
        {
            try
            {
                var cur = PathFor(config, addon);
                if (!File.Exists(cur)) return;
                var dir = HistoryDir(config, addon);
                Directory.CreateDirectory(dir);
                var text = File.ReadAllText(cur);
                var latest = Versions(config, addon).FirstOrDefault();
                if (latest.File != null && File.ReadAllText(latest.File) == text) return;
                File.WriteAllText(Path.Combine(dir, $"{DateTime.Now:yyyyMMdd-HHmmss}.yaml"), text);
                foreach (var old in Directory.GetFiles(dir, "*.yaml").OrderByDescending(f => f).Skip(30))
                    try { File.Delete(old); } catch { }
            }
            catch (Exception ex)
            {
                App.Log("AddonValues", ex);
            }
        }

        /// <summary>Frühere Stände der eigenen Werte, neueste zuerst.</summary>
        public static List<ConfigHistory.Version> Versions(string config, string addon)
        {
            var list = new List<ConfigHistory.Version>();
            var dir = HistoryDir(config, addon);
            if (Directory.Exists(dir))
                foreach (var f in Directory.GetFiles(dir, "*.yaml"))
                    if (DateTime.TryParseExact(Path.GetFileNameWithoutExtension(f), "yyyyMMdd-HHmmss", null, System.Globalization.DateTimeStyles.None, out var t))
                        list.Add(new ConfigHistory.Version(f, t));
            return list.OrderByDescending(v => v.Time).ToList();
        }

        /// <summary>Die erzeugten Werte als auskommentierte Vorlage – zum Abschreiben einzelner Zeilen, ohne maskierte Geheimnisse zu übernehmen.</summary>
        public static string AsCommentedTemplate(string generated)
        {
            var lines = (generated ?? "").Replace("\r\n", "\n").TrimEnd().Split('\n');
            return "# Von proxkube erzeugte Werte – zum Ändern die Zeile (samt übergeordneter Schlüssel) ohne # übernehmen.\n" +
                   "# Mit •••••• maskierte Geheimnisse kannst du hier nicht übernehmen – dafür echte Werte eintragen.\n" +
                   string.Join("\n", lines.Select(l => "# " + l)) + "\n";
        }
    }
}
