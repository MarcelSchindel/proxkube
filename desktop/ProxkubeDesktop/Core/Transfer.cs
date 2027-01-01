using System.IO.Compression;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Einstellungen auf einen anderen PC übertragen: Verbindung, Schalter, alle Cluster-Konfigurationen samt eigener Add-on-Werte
    /// und der SSH-Schlüssel – als eine Datei (*.pkbackup), verschlüsselt mit einem Passwort (AES-256-GCM, PBKDF2).
    /// </summary>
    public static class Transfer
    {
        static readonly byte[] Magic = Encoding.ASCII.GetBytes("PKDX1");
        const int Iterations = 300_000;

        public static void Export(string target, string password)
        {
            if (password.Length < 8) throw new ArgumentException("Das Passwort braucht mindestens 8 Zeichen.");
            var c = AppState.Cfg;
            using var ms = new MemoryStream();
            using (var zip = new ZipArchive(ms, ZipArchiveMode.Create, true))
            {
                var settings = new JsonObject
                {
                    ["Host"] = c.Host, ["User"] = c.User,
                    ["Theme"] = c.Theme, ["ActiveConfig"] = Path.GetFileName(c.ActiveConfig),
                    ["Notify"] = c.Notify, ["CloseToTray"] = c.CloseToTray, ["SnapshotBeforeRisky"] = c.SnapshotBeforeRisky,
                    ["MaintEnabled"] = c.MaintEnabled, ["MaintDay"] = c.MaintDay, ["MaintHour"] = c.MaintHour, ["MaintUpdates"] = c.MaintUpdates,
                };
                Text(zip, "settings.json", settings.ToJsonString(new JsonSerializerOptions { WriteIndented = true }));
                if (Directory.Exists(Config.ClustersDir))
                    // im Klartext ins (mit dem Passwort verschlüsselte) Backup: DPAPI gilt nur auf diesem PC/Konto
                    foreach (var f in Directory.GetFiles(Config.ClustersDir, "*.env"))
                        Text(zip, "clusters/" + Path.GetFileName(f), EnvFile.Read(f));
                // eigene Helm-Werte der Add-ons (clusters\<name>.addon-values\*.yaml)
                if (Directory.Exists(Config.ClustersDir))
                    foreach (var d in Directory.GetDirectories(Config.ClustersDir, "*.addon-values"))
                        foreach (var f in Directory.GetFiles(d, "*.yaml"))
                            zip.CreateEntryFromFile(f, $"clusters/{Path.GetFileName(d)}/{Path.GetFileName(f)}");
                if (File.Exists(c.ActiveConfig) && !Path.GetDirectoryName(c.ActiveConfig)!.Equals(Config.ClustersDir, StringComparison.OrdinalIgnoreCase))
                    Text(zip, "clusters/" + Path.GetFileName(c.ActiveConfig), EnvFile.Read(c.ActiveConfig));
                // Zugang zu den Clustern (kubeconfig), sonst müsste er dort erst wieder geholt werden
                if (Directory.Exists(Config.ClustersDir))
                    foreach (var f in Directory.GetFiles(Config.ClustersDir, "*.env"))
                        if (File.Exists(WebUi.KubeconfigPath(f))) zip.CreateEntryFromFile(WebUi.KubeconfigPath(f), "kube/" + Path.GetFileNameWithoutExtension(f));
                if (c.HasKey)
                {
                    zip.CreateEntryFromFile(c.Key, "ssh/id_proxkube");
                    if (File.Exists(c.Key + ".pub")) zip.CreateEntryFromFile(c.Key + ".pub", "ssh/id_proxkube.pub");
                }
            }
            File.WriteAllBytes(target, Encrypt(ms.ToArray(), password));
        }

        static void Text(ZipArchive zip, string name, string text)
        {
            using var w = new StreamWriter(zip.CreateEntry(name).Open(), new UTF8Encoding(false));
            w.Write(text);
        }

        /// <summary>Übernimmt eine Sicherung. Vorhandene Konfigurationen bleiben als Version erhalten, ein vorhandener Schlüssel als *.vor-import.</summary>
        public static string Import(string source, string password)
        {
            var plain = Decrypt(File.ReadAllBytes(source), password);
            using var zip = new ZipArchive(new MemoryStream(plain), ZipArchiveMode.Read);
            var c = AppState.Cfg;
            var settingsEntry = zip.GetEntry("settings.json") ?? throw new InvalidDataException("settings.json fehlt in der Sicherung.");
            JsonObject s;
            using (var r = new StreamReader(settingsEntry.Open())) s = JsonNode.Parse(r.ReadToEnd()) as JsonObject ?? new JsonObject();

            Directory.CreateDirectory(Config.ClustersDir);
            int clusters = 0;
            foreach (var e in zip.Entries.Where(e => e.FullName.StartsWith("clusters/") && e.Name.EndsWith(".env")))
            {
                var dest = Path.Combine(Config.ClustersDir, Path.GetFileName(e.Name));
                ConfigHistory.Backup(dest);
                using (var r = new StreamReader(e.Open())) EnvFile.Write(dest, r.ReadToEnd());
                clusters++;
            }
            int values = 0;
            foreach (var e in zip.Entries.Where(e => e.FullName.StartsWith("clusters/") && e.Name.EndsWith(".yaml")))
            {
                var parts = e.FullName.Split('/');
                // nur clusters/<name>.addon-values/<addon>.yaml – keine Pfade nach außen
                if (parts.Length != 3 || !parts[1].EndsWith(".addon-values") || !Pk.SafeName(Path.GetFileNameWithoutExtension(parts[2]))
                    || parts[1].Contains("..") || parts[1].IndexOfAny(Path.GetInvalidFileNameChars()) >= 0) continue;
                var dir = Path.Combine(Config.ClustersDir, parts[1]);
                Directory.CreateDirectory(dir);
                var dest = Path.Combine(dir, parts[2]);
                if (File.Exists(dest)) File.Copy(dest, dest + ".vor-import", true);
                e.ExtractToFile(dest, true);
                values++;
            }
            var key = zip.GetEntry("ssh/id_proxkube");
            if (key != null)
            {
                var dest = Path.Combine(Config.Dir, "id_proxkube");
                foreach (var f in new[] { dest, dest + ".pub" })
                    if (File.Exists(f)) File.Copy(f, f + ".vor-import", true);
                key.ExtractToFile(dest, true);
                zip.GetEntry("ssh/id_proxkube.pub")?.ExtractToFile(dest + ".pub", true);
                c.Key = dest;
            }
            foreach (var e in zip.Entries.Where(e => e.FullName.StartsWith("clusters/") && e.Name.EndsWith(".env")))
                Adapt(zip, Path.Combine(Config.ClustersDir, Path.GetFileName(e.Name)), key != null ? c.Key : null);
            string S(string k, string def) => s[k] is JsonValue v && v.TryGetValue<string>(out var x) ? x : def;
            bool B(string k, bool def) => s[k] is JsonValue v && v.TryGetValue<bool>(out var x) ? x : def;
            int I(string k, int def) => s[k] is JsonValue v && v.TryGetValue<int>(out var x) ? x : def;
            c.Host = S("Host", c.Host);
            c.User = S("User", c.User);
            c.Theme = S("Theme", c.Theme);
            c.Notify = B("Notify", c.Notify);
            c.CloseToTray = B("CloseToTray", c.CloseToTray);
            c.SnapshotBeforeRisky = B("SnapshotBeforeRisky", c.SnapshotBeforeRisky);
            c.MaintEnabled = B("MaintEnabled", c.MaintEnabled);
            c.MaintDay = I("MaintDay", c.MaintDay);
            c.MaintHour = I("MaintHour", c.MaintHour);
            c.MaintUpdates = B("MaintUpdates", c.MaintUpdates);
            var active = S("ActiveConfig", "");
            if (active.Length > 0 && File.Exists(Path.Combine(Config.ClustersDir, active))) c.ActiveConfig = Path.Combine(Config.ClustersDir, active);
            c.SetupDone = c.Ready;
            AppState.SaveConfig();
            return $"{clusters} Cluster-Konfiguration(en){(values > 0 ? $", {values} Add-on-Werte" : "")}{(key != null ? ", SSH-Schlüssel" : "")} und Einstellungen übernommen.";
        }

        /// <summary>Der Schlüssel liegt hier woanders, und der Zugang zum Cluster kommt mit. Ein vorhandener wird nie ersetzt.</summary>
        static void Adapt(ZipArchive zip, string config, string key)
        {
            var text = EnvFile.Read(config);
            var env = Pk.ParseEnvText(text);
            var old = env.GetValueOrDefault("PROXMOX_SSH_KEY", "");
            if (key != null && !File.Exists(old))
                EnvFile.Write(config, Pk.SetEnvValues(text, new Dictionary<string, string> { ["PROXMOX_SSH_KEY"] = key, ["TEMPLATE_SSH_KEY_FILE"] = key + ".pub" }));
            var entry = zip.GetEntry("kube/" + Path.GetFileNameWithoutExtension(config));
            if (entry == null) return;
            try
            {
                var kube = WebUi.KubeconfigPath(config);
                if (File.Exists(kube)) return;
                Directory.CreateDirectory(Path.GetDirectoryName(kube)!);
                entry.ExtractToFile(kube);
            }
            catch (Exception ex) { App.Log("Import kubeconfig", ex); }   // zum Beispiel ein Pfad, den es nur auf Linux gibt
        }

        static byte[] Encrypt(byte[] plain, string password)
        {
            var salt = RandomNumberGenerator.GetBytes(16);
            var nonce = RandomNumberGenerator.GetBytes(12);
            var key = Rfc2898DeriveBytes.Pbkdf2(password, salt, Iterations, HashAlgorithmName.SHA256, 32);
            var cipher = new byte[plain.Length];
            var tag = new byte[16];
            using (var aes = new AesGcm(key, 16)) aes.Encrypt(nonce, plain, cipher, tag, Magic);
            return Magic.Concat(salt).Concat(nonce).Concat(tag).Concat(cipher).ToArray();
        }

        static byte[] Decrypt(byte[] data, string password)
        {
            if (data.Length < Magic.Length + 44 || !data.AsSpan(0, Magic.Length).SequenceEqual(Magic))
                throw new InvalidDataException("Keine proxkube-Desktop-Sicherung.");
            var o = Magic.Length;
            var salt = data[o..(o + 16)];
            var nonce = data[(o + 16)..(o + 28)];
            var tag = data[(o + 28)..(o + 44)];
            var cipher = data[(o + 44)..];
            var key = Rfc2898DeriveBytes.Pbkdf2(password, salt, Iterations, HashAlgorithmName.SHA256, 32);
            var plain = new byte[cipher.Length];
            try
            {
                using var aes = new AesGcm(key, 16);
                aes.Decrypt(nonce, cipher, tag, plain, Magic);
            }
            catch (CryptographicException)
            {
                throw new InvalidDataException("Falsches Passwort oder beschädigte Datei.");
            }
            return plain;
        }
    }
}
