namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Versionen der Cluster-Konfigurationen: vor jedem Speichern landet der bisherige Stand unter
    /// clusters\.history\&lt;name&gt;\JJJJMMTT-HHMMSS.env (die letzten 50). Ältere Sicherungen „*.bak_DATUM“
    /// neben der Datei werden mit angezeigt.
    /// </summary>
    public static class ConfigHistory
    {
        public readonly record struct Version(string File, DateTime Time);

        public readonly record struct Change(string Kind, string Key, string Old, string New);

        static string DirFor(string path) =>
            Path.Combine(Path.GetDirectoryName(path) ?? Config.ClustersDir, ".history", Path.GetFileNameWithoutExtension(path));

        /// <summary>Aktuellen Stand sichern, bevor die Datei überschrieben wird (nur wenn er sich von der letzten Version unterscheidet).</summary>
        public static void Backup(string path)
        {
            try
            {
                if (!File.Exists(path)) return;
                var text = File.ReadAllText(path);
                var latest = List(path).FirstOrDefault();
                if (latest.File != null && Norm(File.ReadAllText(latest.File)) == Norm(text)) return;
                var dir = DirFor(path);
                Directory.CreateDirectory(dir);
                File.WriteAllText(Path.Combine(dir, $"{DateTime.Now:yyyyMMdd-HHmmss}.env"), text);
                foreach (var old in Directory.GetFiles(dir, "*.env").OrderByDescending(f => f).Skip(50))
                    try { File.Delete(old); } catch { }
            }
            catch (Exception ex)
            {
                App.Log("ConfigHistory", ex);
            }
        }

        /// <summary>Alle Versionen, neueste zuerst.</summary>
        public static List<Version> List(string path)
        {
            var list = new List<Version>();
            var dir = DirFor(path);
            if (Directory.Exists(dir))
                foreach (var f in Directory.GetFiles(dir, "*.env"))
                    if (DateTime.TryParseExact(Path.GetFileNameWithoutExtension(f), "yyyyMMdd-HHmmss", null, System.Globalization.DateTimeStyles.None, out var t))
                        list.Add(new Version(f, t));
            var folder = Path.GetDirectoryName(path);
            if (folder != null && Directory.Exists(folder))
                foreach (var f in Directory.GetFiles(folder, Path.GetFileName(path) + ".bak_*"))
                    if (DateTime.TryParseExact(f[(f.LastIndexOf(".bak_", StringComparison.Ordinal) + 5)..], "yyyyMMdd_HHmmss", null, System.Globalization.DateTimeStyles.None, out var t))
                        list.Add(new Version(f, t));
            return list.OrderByDescending(v => v.Time).ToList();
        }

        static string Norm(string s) => (s ?? "").Replace("\r\n", "\n").TrimEnd();

        static bool IsSecret(string key) =>
            new[] { "PASSWORD", "TOKEN", "SECRET", "_KEY" }.Any(k => key.Contains(k, StringComparison.OrdinalIgnoreCase)) && !key.EndsWith("_KEY_FILE");

        /// <summary>Unterschiede zwischen zwei Ständen auf Schlüssel-Ebene; Geheimnisse werden nur als „geändert“ gezeigt.</summary>
        public static List<Change> Diff(string oldText, string newText)
        {
            var a = Pk.ParseEnvText(oldText);
            var b = Pk.ParseEnvText(newText);
            var list = new List<Change>();
            string Show(string k, string v) => IsSecret(k) && v.Length > 0 ? "••••" : v;
            foreach (var k in a.Keys.Union(b.Keys).OrderBy(k => k))
            {
                var hasA = a.TryGetValue(k, out var va);
                var hasB = b.TryGetValue(k, out var vb);
                if (hasA && !hasB) list.Add(new Change("entfernt", k, Show(k, va), ""));
                else if (!hasA && hasB) list.Add(new Change("neu", k, "", Show(k, vb)));
                else if (va != vb) list.Add(new Change("geändert", k, Show(k, va), Show(k, vb)));
            }
            return list;
        }
    }
}
