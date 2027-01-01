using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using Microsoft.UI.Dispatching;
using Microsoft.UI.Xaml.Controls;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Zugriff für Claude (Model Context Protocol). Claude startet „proxkube mcp --control &lt;Ordner&gt;“. Dieser Prozess liest
    /// selbst; alles, was etwas ändert, legt er hier als Anfrage ab. Die App prüft die erlaubte Stufe noch einmal, fragt bei
    /// Gefährlichem nach und führt aus – sichtbar und mit Eintrag im Verlauf.
    /// Dateien: state.json (App → Server), &lt;id&gt;.request.json (Server → App), &lt;id&gt;.status.json und &lt;id&gt;.log (App → Server).
    /// </summary>
    public static class McpBridge
    {
        public const int Off = 0, Read = 1, Change = 2, Confirm = 3;

        static string Dir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "ProxkubeDesktop", "mcp");
        /// <summary>Eine eigene Kopie: Claude hält sie offen, das Update der App könnte proxkube.exe sonst nicht austauschen.</summary>
        static string Exe => Path.Combine(Dir, "proxkube-mcp.exe");

        static DispatcherQueueTimer _timer;
        static bool _working;

        public static void Start(DispatcherQueue dq)
        {
            if (Demo.On) return;
            AppState.ConfigChanged += WriteState;
            _timer = dq.CreateTimer();
            _timer.Interval = TimeSpan.FromSeconds(1);
            _timer.Tick += (_, _) => Look();
            Apply();
        }

        /// <summary>Nach dem Start und nach jeder Änderung der Stufe.</summary>
        public static void Apply()
        {
            if (AppState.Cfg.McpLevel > Off || Directory.Exists(Dir))
            {
                CopyExe();
                CleanUp();
                WriteState();
            }
            if (AppState.Cfg.McpLevel > Off) _timer?.Start(); else _timer?.Stop();
        }

        static void CopyExe()
        {
            try
            {
                Directory.CreateDirectory(Dir);
                var (src, dst) = (new FileInfo(Pk.Exe), new FileInfo(Exe));
                if (src.Exists && (!dst.Exists || src.Length != dst.Length || src.LastWriteTimeUtc != dst.LastWriteTimeUtc)) File.Copy(src.FullName, dst.FullName, true);
            }
            catch (IOException) { }   // Claude benutzt sie gerade – beim nächsten Start der App
            catch (Exception ex) { App.Log("MCP", ex); }
        }

        static void CleanUp()
        {
            try
            {
                foreach (var f in Directory.GetFiles(Dir).Where(f => Regex.IsMatch(Path.GetFileName(f), @"^[0-9a-f]{12}\.") && File.GetLastWriteTime(f) < DateTime.Now.AddDays(-7))) File.Delete(f);
            }
            catch (Exception ex) { App.Log("MCP", ex); }
        }

        static void WriteState()
        {
            if (!Directory.Exists(Dir)) return;
            var env = new Dictionary<string, string>();
            Pk.ApplyEnv(env);
            env.Remove("PROXKUBE_EVENTS");
            Write("state.json", new JsonObject
            {
                ["level"] = AppState.Cfg.McpLevel, ["engine"] = Pk.Exe, ["config"] = AppState.Cfg.ActiveConfig,
                ["env"] = new JsonObject(env.Select(kv => KeyValuePair.Create(kv.Key, (JsonNode)kv.Value))),
            });
        }

        /// <summary>Erst vollständig schreiben, dann umbenennen: Der Server liest nie eine halbe Datei.</summary>
        static void Write(string name, JsonObject content)
        {
            try
            {
                var file = Path.Combine(Dir, name);
                File.WriteAllText(file + ".tmp", content.ToJsonString());
                File.Move(file + ".tmp", file, true);
            }
            catch (Exception ex) { App.Log("MCP", ex); }
        }

        static void Status(string id, string state, string text = "") => Write(id + ".status.json", new JsonObject { ["state"] = state, ["text"] = text });

        // ── Anfragen ────────────────────────────────────────────────────────

        /// <summary>Welche Stufe ein Befehl braucht. Was hier nicht steht, gibt es für Claude nicht.</summary>
        static int Needs(IReadOnlyList<string> args) => args.Contains("--force") ? int.MaxValue : string.Join(" ", args.Take(2)) switch
        {
            "etcd-snap create" or "etcd-snap verify" or "vm-snap create" or "app install" or "addon install" or "addon upgrade" or "scale add" => Change,
            "etcd-snap restore" or "ha test" or "cert-rotate --yes" or "upgrade --to" or "app remove" or "scale remove" => Confirm,
            _ => int.MaxValue,
        };

        static async void Look()
        {
            if (_working) return;
            _working = true;
            try
            {
                foreach (var file in Directory.GetFiles(Dir, "*.request.json").OrderBy(File.GetCreationTimeUtc))
                {
                    var id = Path.GetFileName(file).Split('.')[0];
                    string title;
                    List<string> args;
                    DateTimeOffset created;
                    try
                    {
                        using var doc = JsonDocument.Parse(File.ReadAllText(file));
                        title = doc.RootElement.GetProperty("title").GetString() ?? "";
                        args = doc.RootElement.GetProperty("args").EnumerateArray().Select(a => a.GetString() ?? "").ToList();
                        created = doc.RootElement.GetProperty("created").GetDateTimeOffset();
                    }
                    finally { File.Delete(file); }
                    if (Regex.IsMatch(id, "^[0-9a-f]{12}$")) await Handle(id, title, args, created);
                }
            }
            catch (Exception ex) { App.Log("MCP", ex); }
            finally { _working = false; }
        }

        static async Task Handle(string id, string title, List<string> args, DateTimeOffset created)
        {
            bool Old() => DateTimeOffset.UtcNow - created > TimeSpan.FromMinutes(10);
            var need = Needs(args);
            if (need > AppState.Cfg.McpLevel || Old() || !args.All(a => Regex.IsMatch(a, @"^[A-Za-z0-9._:-]{1,130}$"))) { Status(id, "denied"); return; }
            if (AppState.Main.Busy) { Status(id, "failed", "Another action is running in proxkube Desktop."); return; }
            var cluster = AppState.Cfg.ActiveConfig;
            if (need == Confirm)
            {
                Status(id, "waiting");
                Tray.ShowWindow?.Invoke();
                Tray.Info("Claude braucht deine Bestätigung", title);
                var ok = await Ui.Confirm(AppState.Window?.Root.XamlRoot, "Claude möchte etwas tun", $"{title}\n\nClaude hat das angefragt. Bestätige nur, wenn du es gerade selbst so willst.", "Erlauben", AppState.Cfg.ConfigLabel);
                if (!ok || Old() || cluster != AppState.Cfg.ActiveConfig || AppState.Cfg.McpLevel < need) { Status(id, "denied"); return; }
            }
            Execute(id, title, args);
        }

        static void Execute(string id, string title, List<string> args)
        {
            var log = Path.Combine(Dir, id + ".log");
            void Line(string l)
            {
                if (l.StartsWith("@@")) return;
                try { File.AppendAllText(log, l + "\n"); } catch (IOException) { }   // wird gerade gelesen
            }
            var job = args[0] switch { "app" or "addon" or "scale" or "ha" => args[0], _ => "maint" };
            Status(id, "running");
            var started = AppState.Run("Claude: " + title, new List<Step> { Pk.JobStep(title, job, string.Join(" ", args)) }, Line, ok => Status(id, ok ? "done" : "failed"));
            if (!started) Status(id, "failed", "proxkube Desktop could not start it.");
            else AppState.Toast($"Claude: {title} läuft. Das Protokoll steht danach im Verlauf.");
        }

        // ── Einrichten in Claude ────────────────────────────────────────────

        /// <summary>Befehl für Claude Code.</summary>
        public static string ClaudeCodeCommand => $"claude mcp add --scope user proxkube -- \"{Exe}\" mcp --control \"{Dir}\"";

        /// <summary>Trägt proxkube in die Konfiguration von Claude Desktop ein; false, wenn Claude Desktop nicht zu finden ist.</summary>
        public static bool AddToClaudeDesktop()
        {
            var local = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
            var folders = new List<string> { Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), "Claude") };
            var packages = Path.Combine(local, "Packages");
            if (Directory.Exists(packages)) folders.AddRange(Directory.GetDirectories(packages, "Claude_*").Select(d => Path.Combine(d, "LocalCache", "Roaming", "Claude")));
            folders = folders.Where(Directory.Exists).ToList();
            foreach (var folder in folders)
            {
                var file = Path.Combine(folder, "claude_desktop_config.json");
                var root = new JsonObject();
                if (File.Exists(file))
                {
                    root = JsonNode.Parse(File.ReadAllText(file)) as JsonObject ?? throw new InvalidOperationException(file + " ist nicht lesbar.");
                    File.Copy(file, file + ".vor-proxkube", true);
                }
                if (root["mcpServers"] is not JsonObject servers) root["mcpServers"] = servers = new JsonObject();
                servers["proxkube"] = new JsonObject { ["command"] = Exe, ["args"] = new JsonArray("mcp", "--control", Dir) };
                File.WriteAllText(file, root.ToJsonString(new JsonSerializerOptions { WriteIndented = true }));
            }
            return folders.Count > 0;
        }
    }
}
