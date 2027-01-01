using System.Text.Json;
using System.Text.RegularExpressions;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;

namespace ProxkubeDesktop.Core
{
    // ------------------------------------------------------------------ Anzeige-Modelle

    public class VmRow
    {
        public int Vmid { get; set; }
        public string Name { get; set; } = "";
        public string Status { get; set; } = "";
        /// <summary>Proxmox-Host, auf dem die VM läuft ("" = unbekannt, ältere Engine).</summary>
        public string Node { get; set; } = "";
        public string VmidText => Vmid.ToString();
        public Brush StateBrush => Status.StartsWith("running") ? Res.Ok : Status.StartsWith("stopped") ? Res.Err : Res.Warn;
    }

    public class NodeRow
    {
        public string Name { get; set; } = "";
        public string Ready { get; set; } = "";
        public string Role { get; set; } = "";
        public string Ip { get; set; } = "";
        public string Version { get; set; } = "";
        public string Cpu { get; set; } = "";
        public string Mem { get; set; } = "";
        public string Pods { get; set; } = "";
        public bool IsReady => Ready == "Ready";
        public Brush StateBrush => IsReady ? Res.Ok : Res.Err;
        public string Sub => $"{Role} · {Ip} · {Version}";
        /// <summary>Auslastung laut metrics-server, sonst die Größe des Nodes.</summary>
        public string ResText
        {
            get
            {
                var live = ClusterWatch.Latest?.Nodes.FirstOrDefault(n => n.Name == Name);
                return live == null ? "" : live.CpuPct >= 0 ? $"CPU {live.CpuPct} % · RAM {live.MemPct} %" : live.MemCap.Length > 0 ? $"{live.CpuCap} vCPU · {live.MemCap}" : "";
            }
        }
    }

    public class PodRow
    {
        public string Name { get; set; } = "";
        public string Ready { get; set; } = "";
        public string Phase { get; set; } = "";
        public string Restarts { get; set; } = "";
        public string Node { get; set; } = "";
        public Brush StateBrush => Phase == "Running" || Phase == "Succeeded" ? Res.Ok : Phase == "Pending" ? Res.Warn : Res.Err;
        public string Sub => $"{Ready} bereit · {Restarts} Neustarts · {Node}";
    }

    public class AddonRow
    {
        public string Name { get; set; } = "";
        public string Label { get; set; } = "";
        public string Category { get; set; } = "";
        public string Description { get; set; } = "";
        public string DomainPrefix { get; set; } = "";
        public bool Exposable { get; set; }
        public bool Dangerous { get; set; }
        public int Order { get; set; }
        public string Status { get; set; } = "";
        public string Chart { get; set; } = "";
        public string Namespace { get; set; } = "";
        public string Url { get; set; } = "";

        public bool Installed => Status == "installed";
        public string StatusText => Status switch
        {
            "installed" => "installiert",
            "not installed" => "nicht installiert",
            "n/a" => "–",
            "" => "unbekannt",
            _ => Status,
        };
        public Brush StateBrush => Installed ? Res.Ok : Res.Muted;
        public string Sub => Installed
            ? string.Join(" · ", new[] { Chart, Namespace }.Where(s => !string.IsNullOrEmpty(s)))
            : Description;
        public Visibility UrlVisible => Installed && Url.Length > 0 ? Visibility.Visible : Visibility.Collapsed;
        public Visibility InstallVisible => Installed ? Visibility.Collapsed : Visibility.Visible;
        public Visibility InstalledVisible => Installed ? Visibility.Visible : Visibility.Collapsed;
    }

    public class AuditCheck
    {
        public string Section { get; set; } = "";
        public string Name { get; set; } = "";
        public string Status { get; set; } = "";
        public string Message { get; set; } = "";
        public List<string> Details { get; set; } = new();
        public Brush StateBrush => Status switch { "PASS" => Res.Ok, "WARN" => Res.Warn, "FAIL" => Res.Err, _ => Res.Muted };
        public string Glyph => Status switch { "PASS" => "", "WARN" => "", "FAIL" => "", _ => "" };
        public string Sub => Details.Count == 0 ? Message : Message + (Message.Length > 0 ? "\n" : "") + string.Join("\n", Details.Take(6));
    }

    public class ClusterSnapshot
    {
        /// <summary>proxkube.exe liegt im Engine-Ordner.</summary>
        public bool BinaryOk;
        /// <summary>Proxmox-Host per SSH erreichbar.</summary>
        public bool HostOk;
        public string Version = "";
        public bool ConfigOk;
        public Dictionary<string, string> Env = new();
        public string HostInfo = "";
        public string PveVersion = "";
        public List<VmRow> Vms = new();
        public string VmHint = "";
        public bool K8sReachable;
        public string K8sError = "";
        public List<NodeRow> Nodes = new();
        public List<PodRow> Pods = new();
        public int PodsTrimmed;
        public List<AddonRow> Addons = new();
        public bool AddonsOk;
        public string ClusterName => Env.TryGetValue("CLUSTER_NAME", out var n) && n.Length > 0 ? n : AppState.Cfg.ConfigLabel;
    }

    // ------------------------------------------------------------------ Befehle

    /// <summary>
    /// Aufrufe des mitgelieferten proxkube.exe (Ordner Engine neben der App, zusammen mit kubectl.exe und helm.exe).
    /// proxkube läuft auf diesem PC und spricht selbst per SSH/API mit Proxmox und den Cluster-VMs –
    /// auf dem Server muss nichts installiert sein.
    /// </summary>
    public static class Pk
    {
        static Config C => AppState.Cfg;

        public static string EngineDir => Path.Combine(AppContext.BaseDirectory, "Engine");
        public static string Exe => Path.Combine(EngineDir, "proxkube.exe");
        public static bool EngineOk => File.Exists(Exe);
        /// <summary>Ausgaben der Hintergrund-Jobs (Installation, Add-ons …).</summary>
        public static string JobDir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "ProxkubeDesktop", "jobs");

        /// <summary>Umgebung für proxkube: HOME (Windows kennt es nicht), Engine-Ordner vorn im PATH (kubectl, helm), keine Farben.</summary>
        public static void ApplyEnv(IDictionary<string, string> env)
        {
            env["HOME"] = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
            env["NO_COLOR"] = "1";
            env["TERM"] = "dumb";
            env["PKGO_TUI"] = "false";
            // proxkube install meldet zusätzlich „@@EV {json}“-Zeilen für die Installationsansicht
            env["PROXKUBE_EVENTS"] = "1";
            // was im Cluster zu sehen ist (Dashboard in Grafana), in der Sprache der App
            env["PROXKUBE_LANG"] = Lang.En ? "en" : "de";
            env["PATH"] = EngineDir + ";" + (Environment.GetEnvironmentVariable("PATH") ?? "");
        }

        /// <summary>Befehlszeile ("addon install traefik", "--schedule '0 3 * * *'") in Argumente zerlegen (POSIX-artige Quotes).</summary>
        public static List<string> Split(string args)
        {
            var list = new List<string>();
            var cur = new System.Text.StringBuilder();
            bool any = false, inS = false, inD = false;
            for (int i = 0; i < (args ?? "").Length; i++)
            {
                var ch = args[i];
                if (inS) { if (ch == '\'') inS = false; else cur.Append(ch); continue; }
                if (inD) { if (ch == '"') inD = false; else cur.Append(ch); continue; }
                if (ch == '\'') { inS = true; any = true; continue; }
                if (ch == '"') { inD = true; any = true; continue; }
                if (ch == '\\' && i + 1 < args.Length) { cur.Append(args[++i]); any = true; continue; }
                if (char.IsWhiteSpace(ch))
                {
                    if (any || cur.Length > 0) { list.Add(cur.ToString()); cur.Clear(); any = false; }
                    continue;
                }
                cur.Append(ch);
            }
            if (any || cur.Length > 0) list.Add(cur.ToString());
            return list;
        }

        public static List<string> Argv(string args, string config = null)
        {
            var a = new List<string> { "--config", config ?? C.ActiveConfig };
            a.AddRange(Split(args));
            return a;
        }

        /// <summary>Sichtbarer Schritt (Ausgabe in der Konsole).</summary>
        public static Step Step(string title, string args)
        {
            var st = new Step(title, Exe, Argv(args)) { Utf8 = true };
            ApplyEnv(st.Env);
            return st;
        }

        /// <summary>proxkube kurz ausführen und die Ausgabe zurückgeben (im Hintergrund-Thread aufrufen).</summary>
        public static (int code, string output) RunQuick(string args, int timeoutMs = 120000, bool withConfig = true, string config = null,
                                                          IDictionary<string, string> extraEnv = null)
        {
            using var p = StartQuiet(withConfig ? Argv(args, config) : Split(args), extraEnv);
            p.StandardInput.Close();
            var o = p.StandardOutput.ReadToEndAsync();
            var e = p.StandardError.ReadToEndAsync();
            if (!p.WaitForExit(timeoutMs))
            {
                try { p.Kill(true); } catch { }
                return (-1, o.Result + e.Result + "\nZeitüberschreitung");
            }
            p.WaitForExit();
            return (p.ExitCode, (o.Result + e.Result).Replace("\r\n", "\n"));
        }

        /// <summary>proxkube ohne Fenster starten, mit umgeleiteter Ein- und Ausgabe.</summary>
        public static System.Diagnostics.Process StartQuiet(IEnumerable<string> argv, IDictionary<string, string> extraEnv = null)
        {
            var psi = new System.Diagnostics.ProcessStartInfo(Exe)
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
                RedirectStandardInput = true,
                StandardOutputEncoding = System.Text.Encoding.UTF8,
                StandardErrorEncoding = System.Text.Encoding.UTF8,
            };
            foreach (var a in argv) psi.ArgumentList.Add(a);
            var env = new Dictionary<string, string>();
            ApplyEnv(env);
            if (extraEnv != null) foreach (var kv in extraEnv) env[kv.Key] = kv.Value;
            foreach (var kv in env) psi.Environment[kv.Key] = kv.Value;
            return System.Diagnostics.Process.Start(psi);
        }

        static string CmdQuote(string a) =>
            a.Length > 0 && a.IndexOfAny(new[] { ' ', '\t', '"', '&', '|', '<', '>', '^', '(', ')', '%' }) < 0 ? a : "\"" + a.Replace("\"", "\\\"") + "\"";

        /// <summary>Läuft der Job noch? (PID + Startzeit gegen wiederverwendete PIDs)</summary>
        static System.Diagnostics.Process AliveJob(string pidFile)
        {
            try
            {
                var parts = File.ReadAllText(pidFile).Trim().Split('|');
                var p = System.Diagnostics.Process.GetProcessById(int.Parse(parts[0]));
                if (!p.HasExited && p.StartTime.Ticks.ToString() == parts[1]) return p;
            }
            catch { }
            return null;
        }

        /// <summary>
        /// Lange Aktion (Installation, Add-on, Abbau …) als eigener Prozess: läuft weiter, auch wenn die App geschlossen wird.
        /// Die Ausgabe landet in jobs\&lt;job&gt;.log und wird live mitgelesen; erfolgreich, wenn proxkube mit 0 endet.
        /// Läuft der Job schon, wird nur angehängt. stdinText beantwortet Rückfragen (z.B. Clustername bei destroy).
        /// </summary>
        public static Step JobStep(string title, string job, string args, string stdinText = null, string config = null,
                                   IDictionary<string, string> extraEnv = null)
        {
            config ??= C.ActiveConfig;   // jetzt festhalten: Der Schritt läuft vielleicht erst, wenn längst ein anderer Cluster aktiv ist
            return new(title, async (log, ct) =>
            {
                Directory.CreateDirectory(JobDir);
                var logFile = Path.Combine(JobDir, job + ".log");
                var pidFile = Path.Combine(JobDir, job + ".pid");
                var p = AliveJob(pidFile);
                if (p != null) log(">>> Läuft bereits – zeige die laufende Ausgabe");
                else
                {
                    var argv = Argv(args, config);
                    if (argv.Any(a => a.Contains('!'))) throw new InvalidOperationException("Argumente dürfen kein ! enthalten.");
                    var inFile = Path.Combine(JobDir, job + ".in");
                    File.WriteAllText(inFile, (stdinText ?? "") + "\n");
                    File.WriteAllText(logFile, "");
                    // cmd übernimmt die Umleitung in die Datei; !errorlevel! (verzögerte Expansion) = Exitcode von proxkube
                    var line = $"{CmdQuote(Exe)} {string.Join(" ", argv.Select(CmdQuote))} < {CmdQuote(inFile)} >> {CmdQuote(logFile)} 2>&1 & echo @@EXIT !errorlevel!>> {CmdQuote(logFile)}";
                    var psi = new System.Diagnostics.ProcessStartInfo("cmd.exe", "/d /v:on /s /c \"" + line + "\"") { UseShellExecute = false, CreateNoWindow = true };
                    var env = new Dictionary<string, string>();
                    ApplyEnv(env);
                    if (extraEnv != null) foreach (var kv in extraEnv) env[kv.Key] = kv.Value;
                    foreach (var kv in env) psi.Environment[kv.Key] = kv.Value;
                    p = System.Diagnostics.Process.Start(psi);
                    File.WriteAllText(pidFile, $"{p.Id}|{p.StartTime.Ticks}");
                }

                long pos = 0;
                var rest = "";
                string last = "";
                void Pump()
                {
                    using var fs = new FileStream(logFile, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete);
                    if (fs.Length <= pos) return;
                    fs.Seek(pos, SeekOrigin.Begin);
                    var buf = new byte[fs.Length - pos];
                    var n = fs.Read(buf, 0, buf.Length);
                    pos += n;
                    var text = rest + new System.Text.UTF8Encoding(false).GetString(buf, 0, n);
                    var lines = text.Replace("\r", "").Split('\n');
                    rest = lines[^1];
                    foreach (var l in lines.Take(lines.Length - 1)) { log(l); if (l.Trim().Length > 0) last = l.Trim(); }
                }
                while (true)
                {
                    Pump();
                    if (p.HasExited) break;
                    try { await Task.Delay(400, ct); }
                    catch (OperationCanceledException)
                    {
                        log(">>> Mitlesen beendet – der Job läuft im Hintergrund weiter (\"Letzte Ausgabe\" zeigt ihn wieder).");
                        throw;
                    }
                }
                await Task.Delay(300);
                Pump();
                if (rest.Trim().Length > 0) { log(rest); last = rest.Trim(); }
                if (last != "@@EXIT 0") throw new InvalidOperationException("proxkube ist mit einem Fehler beendet worden" + (last.StartsWith("@@EXIT") ? $" ({last.Substring(2)})." : "."));
            });
        }

        /// <summary>Ausgabe eines (laufenden oder beendeten) Jobs anzeigen.</summary>
        public static Step JobAttachStep(string title, string job) =>
            new(title, async (log, ct) =>
            {
                var logFile = Path.Combine(JobDir, job + ".log");
                if (!File.Exists(logFile)) { log("Noch kein Lauf auf diesem PC."); return; }
                var p = AliveJob(Path.Combine(JobDir, job + ".pid"));
                long pos = 0;
                do
                {
                    using (var fs = new FileStream(logFile, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete))
                    {
                        if (fs.Length > pos)
                        {
                            fs.Seek(pos, SeekOrigin.Begin);
                            var buf = new byte[fs.Length - pos];
                            var n = fs.Read(buf, 0, buf.Length);
                            pos += n;
                            foreach (var l in new System.Text.UTF8Encoding(false).GetString(buf, 0, n).Replace("\r", "").TrimEnd('\n').Split('\n')) log(l);
                        }
                    }
                    if (p == null || p.HasExited) break;
                    await Task.Delay(400, ct);
                } while (true);
            });

        /// <summary>proxkube-TUI in einem eigenen Konsolenfenster öffnen.</summary>
        public static void OpenTui()
        {
            var psi = new System.Diagnostics.ProcessStartInfo(Exe) { UseShellExecute = false, CreateNoWindow = false, WorkingDirectory = EngineDir };
            psi.ArgumentList.Add("--config");
            psi.ArgumentList.Add(C.ActiveConfig);
            var env = new Dictionary<string, string>();
            ApplyEnv(env);
            env.Remove("NO_COLOR");
            env.Remove("TERM");
            env.Remove("PKGO_TUI");
            foreach (var kv in env) psi.Environment[kv.Key] = kv.Value;
            System.Diagnostics.Process.Start(psi);
        }

        /// <summary>Gültiger Add-on-/Node-Name.</summary>
        /// <summary>Kennung ohne Sonderzeichen (z. B. Bestellnummer), sicher auf der Befehlszeile.</summary>
        public static bool SafeId(string s) => Regex.IsMatch(s ?? "", @"^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$");

        public static bool SafeName(string s) => Regex.IsMatch(s ?? "", @"^[a-z0-9][a-z0-9._-]{0,62}$");

        // -------------------------------------------------------------- Konfiguration (.env)

        /// <summary>KEY=wert-Zeilen der .env lesen (Kommentare und Anführungszeichen entfernt).</summary>
        public static Dictionary<string, string> ReadEnv(string path)
        {
            var env = new Dictionary<string, string>();
            if (!File.Exists(path)) return env;
            foreach (var l in EnvFile.Read(path).Replace("\r\n", "\n").Split('\n'))
                if (Regex.IsMatch(l, @"^[A-Z_][A-Z0-9_]*=")) ParseEnvLine(l, env);
            return env;
        }

        /// <summary>KEY=wert-Zeilen aus einem .env-Text; mit commented=true auch auskommentierte („# KEY=…“, Vorgaben der Vorlage).</summary>
        public static Dictionary<string, string> ParseEnvText(string text, bool commented = false)
        {
            var env = new Dictionary<string, string>();
            foreach (var raw in (text ?? "").Replace("\r\n", "\n").Replace("\r", "\n").Split('\n'))
            {
                var l = raw.TrimStart();
                if (commented && l.StartsWith("#")) l = l.TrimStart('#', ' ');
                else if (l.StartsWith("#")) continue;
                if (Regex.IsMatch(l, @"^[A-Z_][A-Z0-9_]*=")) { var key = l.Substring(0, l.IndexOf('=')); if (!env.ContainsKey(key)) ParseEnvLine(l, env); }
            }
            return env;
        }

        /// <summary>Wert setzen – oder bei leerem Wert die aktive Zeile auskommentieren (dann gilt die Vorgabe von proxkube).</summary>
        public static string SetOrUnsetEnv(string text, string key, string value)
        {
            if (!string.IsNullOrEmpty(value)) return SetEnvValues(text, new Dictionary<string, string> { [key] = value });
            var lines = text.Replace("\r\n", "\n").Replace("\r", "\n").Split('\n').ToList();
            var idx = lines.FindIndex(l => l.StartsWith(key + "="));
            if (idx >= 0) lines[idx] = "# " + lines[idx];
            return string.Join("\n", lines);
        }

        /// <summary>Werte in der .env setzen (vorhandene Zeile ersetzen, auch auskommentierte, sonst anhängen).</summary>
        public static string SetEnvValues(string text, IDictionary<string, string> values)
        {
            var lines = text.Replace("\r\n", "\n").Split('\n').ToList();
            foreach (var kv in values)
            {
                var line = $"{kv.Key}=\"{kv.Value}\"";
                int idx = lines.FindIndex(l => l.StartsWith(kv.Key + "="));
                if (idx < 0) idx = lines.FindIndex(l => Regex.IsMatch(l, @"^#\s*" + kv.Key + "="));
                if (idx >= 0)
                {
                    // Kommentar hinter dem Wert behalten
                    var m = Regex.Match(lines[idx], @"\s+#.*$");
                    lines[idx] = line + (m.Success && !lines[idx].TrimStart().StartsWith("#") ? m.Value : "");
                }
                else lines.Add(line);
            }
            return string.Join("\n", lines);
        }

        /// <summary>
        /// Eigene Änderungen (von alt nach neu) auf den Stand der Datei übertragen, den inzwischen jemand anderes geschrieben hat, etwa
        /// proxkube beim Übernehmen der Vorlage. Was ich nicht angefasst habe, bleibt so, wie es in der Datei steht.
        /// </summary>
        public static string MergeEnv(string old, string mine, string disk)
        {
            var (o, m) = (ParseEnvText(old), ParseEnvText(mine));
            var changed = m.Where(kv => !o.TryGetValue(kv.Key, out var v) || v != kv.Value).ToDictionary(kv => kv.Key, kv => kv.Value);
            var removed = o.Keys.Where(k => !m.ContainsKey(k)).ToHashSet();
            var lines = disk.Replace("\r\n", "\n").Split('\n').Where(l => !removed.Any(k => l.StartsWith(k + "=")));
            return SetEnvValues(string.Join("\n", lines), changed);
        }

        /// <summary>Cluster-Konfigurationen auf diesem PC.</summary>
        public static List<string> FindConfigs()
        {
            Directory.CreateDirectory(Config.ClustersDir);
            var list = Directory.GetFiles(Config.ClustersDir, "*.env").OrderBy(f => f).ToList();
            if (File.Exists(C.ActiveConfig) && !list.Contains(C.ActiveConfig, StringComparer.OrdinalIgnoreCase)) list.Insert(0, C.ActiveConfig);
            return list;
        }

        // -------------------------------------------------------------- Übersicht

        /// <summary>„proxkube 1.4.10 (7fe28ea)“ → „1.4.10 (7fe28ea)“ (Anzeige setzt „proxkube“ selbst davor).</summary>
        public static string EngineVersion(string output)
        {
            var line = (output ?? "").Trim().Split('\n').FirstOrDefault()?.Trim() ?? "";
            return line.StartsWith("proxkube ", StringComparison.Ordinal) ? line["proxkube ".Length..] : line;
        }

        public static ClusterSnapshot Snapshot()
        {
            var s = new ClusterSnapshot { BinaryOk = EngineOk, ConfigOk = C.HasConfig };
            if (s.ConfigOk) s.Env = ReadEnv(C.ActiveConfig);
            if (!s.BinaryOk) return s;

            var ver = Task.Run(() => RunQuick("version", 20000, withConfig: false));
            // Proxmox-Host direkt per SSH (nur Anzeige: Name, PVE-Version) – darf fehlschlagen
            var host = Task.Run(() =>
            {
                try { return C.Ready ? Remote.Text("hostname; pveversion 2>/dev/null | head -1", 15000) : ""; }
                catch { return null; }
            });
            Task<(int, string)> status = null, addons = null;
            if (s.ConfigOk)
            {
                status = Task.Run(() => RunQuick("status --json", 120000));
                addons = Task.Run(() => RunQuick("addon list --json", 120000));
            }

            s.Version = EngineVersion(ver.Result.output);
            var h = host.Result;
            s.HostOk = h != null;
            if (!string.IsNullOrEmpty(h))
            {
                var hl = h.Split('\n');
                s.HostInfo = hl.FirstOrDefault()?.Trim() ?? "";
                s.PveVersion = hl.FirstOrDefault(l => l.StartsWith("pve-manager"))?.Trim() ?? "";
            }
            if (status != null && !ParseStatusJson(status.Result.Item2, s)) ParseStatus(status.Result.Item2.Split('\n').ToList(), s);
            s.Addons = Catalog();
            if (addons != null) s.AddonsOk = MergeAddonJson(addons.Result.Item2, s.Addons, s.Env);
            return s;
        }

        static void ParseEnvLine(string l, Dictionary<string, string> env)
        {
            var i = l.IndexOf('=');
            if (i <= 0) return;
            var v = l.Substring(i + 1).Trim();
            var hash = v.StartsWith("\"") ? -1 : v.IndexOf(" #", StringComparison.Ordinal);
            if (hash >= 0) v = v.Substring(0, hash).Trim();
            if (v.StartsWith("\"")) { var e = v.IndexOf('"', 1); v = e > 0 ? v.Substring(1, e - 1) : v.Trim('"'); }
            env[l.Substring(0, i).Trim()] = v;
        }

        static readonly Regex VmRx = new(@"^\s*VMID\s+(\d+)\s+(\S+)(?:\s+\(([^)]*)\))?(?:\s+@(\S+))?", RegexOptions.Compiled);
        static readonly Regex ResRx = new(@"^\s*(\S+)\s+(\S+ / \S+)\s+(\S+ / \S+)\s+(\S+)", RegexOptions.Compiled);

        /// <summary>
        /// Ausgabe von "proxkube status --json" übernehmen (internal/cluster/status.Data). false, wenn die Ausgabe kein
        /// passendes JSON ist – dann wertet ParseStatus den Text aus.
        /// </summary>
        public static bool ParseStatusJson(string output, ClusterSnapshot s)
        {
            var start = (output ?? "").IndexOf('{');
            if (start < 0) return false;
            JsonElement d;
            try { d = JsonDocument.Parse(output[start..]).RootElement; }
            catch (JsonException) { return false; }
            if (d.ValueKind != JsonValueKind.Object || !d.TryGetProperty("vm_api_ok", out _)) return false;

            string S(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";
            int I(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.Number ? v.GetInt32() : 0;
            bool B(JsonElement e, string k) => e.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.True;
            IEnumerable<JsonElement> A(string k) => d.TryGetProperty(k, out var v) && v.ValueKind == JsonValueKind.Array ? v.EnumerateArray() : Enumerable.Empty<JsonElement>();

            var apiOk = B(d, "vm_api_ok");
            s.VmHint = S(d, "vm_hint");
            foreach (var v in A("vms"))
                s.Vms.Add(new VmRow
                {
                    Vmid = I(v, "vmid"),
                    // ohne API-Token kennt proxkube nur die VMIDs – der Grund steht dann in VmHint
                    Status = apiOk ? S(v, "status") : "unknown",
                    Name = apiOk ? S(v, "name") : "",
                    Node = S(v, "node"),
                });
            s.K8sReachable = B(d, "k8s_reachable");
            s.K8sError = S(d, "k8s_error");
            foreach (var n in A("nodes"))
                s.Nodes.Add(new NodeRow { Name = S(n, "name"), Ready = S(n, "ready"), Role = S(n, "role"), Ip = S(n, "ip"), Version = S(n, "version") });
            foreach (var p in A("pods"))
                s.Pods.Add(new PodRow { Name = S(p, "name"), Ready = S(p, "ready"), Phase = S(p, "phase"), Restarts = I(p, "restarts").ToString(), Node = S(p, "node") });
            s.PodsTrimmed = I(d, "pods_trimmed");
            foreach (var r in A("node_resources"))
            {
                var n = s.Nodes.FirstOrDefault(x => x.Name == S(r, "name"));
                if (n != null) { n.Cpu = S(r, "cpu"); n.Mem = S(r, "mem"); n.Pods = S(r, "pods"); }
            }
            return true;
        }

        /// <summary>Text von "proxkube status" auswerten (Abschnitte VM-Status, Kubernetes Nodes, System pods, Node resources).</summary>
        public static void ParseStatus(List<string> lines, ClusterSnapshot s)
        {
            string section = "";
            var res = new Dictionary<string, (string cpu, string mem, string pods)>();
            foreach (var raw in lines)
            {
                var l = raw.TrimEnd();
                if (l.StartsWith("VM-Status")) { section = "vm"; continue; }
                if (l.StartsWith("Kubernetes Nodes")) { section = "nodes"; s.K8sReachable = true; continue; }
                if (l.StartsWith("System pods")) { section = "pods"; continue; }
                if (l.StartsWith("Node resources")) { section = "res"; continue; }
                if (l.StartsWith("Inventory:") || l.StartsWith("Cluster status")) { section = ""; continue; }
                var t = l.Trim();
                if (t.Length == 0 || t.StartsWith("NAME ")) continue;
                if (t.StartsWith("Not reachable"))
                {
                    if (section == "nodes")
                    {
                        s.K8sReachable = false;
                        var m0 = Regex.Match(t, @"\((.*)\)");
                        s.K8sError = m0.Success ? m0.Groups[1].Value : t;
                    }
                    continue;
                }
                switch (section)
                {
                    case "vm":
                        var m = VmRx.Match(l);
                        if (m.Success)
                        {
                            // "VMID 200  running (homelab-cp-1)" – ohne API-Token steht statt Status/Name ein Hinweis:
                            // "VMID 200  unknown (set PROXMOX_API_TOKEN_ID/SECRET)" (VM-Namen enthalten keine Leerzeichen)
                            var name = m.Groups[3].Success ? m.Groups[3].Value : "";
                            var status = m.Groups[2].Value;
                            if (name.Contains(' ') || !m.Groups[3].Success)
                            {
                                s.VmHint = t.Substring(t.IndexOf(m.Groups[1].Value, StringComparison.Ordinal) + m.Groups[1].Value.Length).Trim();
                                name = "";
                            }
                            s.Vms.Add(new VmRow { Vmid = int.Parse(m.Groups[1].Value), Status = status, Name = name, Node = m.Groups[4].Value });
                        }
                        else if (t.StartsWith("(")) s.VmHint = t.Trim('(', ')');
                        break;
                    case "nodes":
                        var p = t.Split(' ', StringSplitOptions.RemoveEmptyEntries);
                        if (p.Length >= 5) s.Nodes.Add(new NodeRow { Name = p[0], Ready = p[1], Role = p[2], Ip = p[3], Version = p[4] });
                        break;
                    case "pods":
                        if (t.StartsWith("..."))
                        {
                            var mm = Regex.Match(t, @"(\d+)");
                            if (mm.Success) s.PodsTrimmed = int.Parse(mm.Groups[1].Value);
                            break;
                        }
                        var q = t.Split(' ', StringSplitOptions.RemoveEmptyEntries);
                        if (q.Length >= 4) s.Pods.Add(new PodRow { Name = q[0], Ready = q[1], Phase = q[2], Restarts = q[3], Node = q.Length > 4 ? q[4] : "" });
                        break;
                    case "res":
                        var r = ResRx.Match(l);
                        if (r.Success) res[r.Groups[1].Value] = (r.Groups[2].Value, r.Groups[3].Value, r.Groups[4].Value);
                        break;
                }
            }
            foreach (var n in s.Nodes)
                if (res.TryGetValue(n.Name, out var v)) { n.Cpu = v.cpu; n.Mem = v.mem; n.Pods = v.pods; }
        }

        // -------------------------------------------------------------- Add-ons

        /// <summary>Alle Add-ons, die proxkube kennt (aus internal/addon/registry.go), mit kurzer Beschreibung.</summary>
        public static List<AddonRow> Catalog()
        {
            AddonRow A(string name, string label, string cat, int order, string desc, string prefix = "", bool expose = false, bool danger = false) =>
                new() { Name = name, Label = label, Category = cat, Order = order == 0 ? 100 : order, Description = desc, DomainPrefix = prefix, Exposable = expose, Dangerous = danger };
            return new List<AddonRow>
            {
                A("metrics-server", "Metrics Server", "Infrastruktur", 1, "kubectl top und HPA-Autoscaling"),
                A("metallb", "MetalLB", "Infrastruktur", 2, "Echte IPs für LoadBalancer-Services"),
                A("cert-manager", "Cert-Manager", "Infrastruktur", 3, "TLS-Zertifikate von Let's Encrypt (DNS-01/HTTP-01)"),
                A("local-path", "Local Path Storage", "Speicher", 4, "Einfacher lokaler Speicher für Volumes – ideal für kleine Cluster und einen einzelnen Node", "", false, true),
                A("longhorn", "Longhorn", "Speicher", 4, "Verteilter, replizierter Block-Speicher (ab 3 Nodes)", "longhorn", true, true),
                A("traefik", "Traefik", "Infrastruktur", 5, "Ingress-Controller mit Dashboard", "traefik", true),
                A("external-dns", "External-DNS", "Infrastruktur", 6, "Cloudflare-DNS-Einträge automatisch anlegen"),
                A("tailscale", "Tailscale", "Infrastruktur", 7, "Zugriff über das Tailnet ohne offene Ports"),
                A("hubble-ui", "Hubble UI", "Beobachtung", 8, "Netzwerkflüsse sichtbar machen – nur mit Cilium als Netzwerk-Plugin", "hubble", true),
                A("gitea", "Gitea", "GitOps & Entwicklung", 9, "Eigener Git-Server (Authentik-OIDC)", "git", true, true),
                A("argocd", "ArgoCD", "GitOps & Entwicklung", 10, "GitOps-Controller, App-of-Apps aus Gitea", "argocd", true),
                A("flux", "Flux", "GitOps & Entwicklung", 11, "Flux-CD-GitOps-Operator"),
                A("woodpecker", "Woodpecker", "GitOps & Entwicklung", 12, "CI/CD über Gitea-OAuth2", "ci", true),
                A("renovate", "Renovate", "GitOps & Entwicklung", 13, "Automatische Abhängigkeits-Updates als PRs"),
                A("authentik", "Authentik", "Sicherheit", 14, "SSO/Identity-Provider für alle Oberflächen", "auth", true, true),
                A("vault", "Vault", "Sicherheit", 15, "Secrets-Verwaltung mit OIDC-Login", "vault", true, true),
                A("external-secrets", "External-Secrets", "Sicherheit", 16, "Secrets aus Vault in Kubernetes spiegeln"),
                A("monitoring", "Monitoring", "Beobachtung", 17, "Prometheus, Grafana, Loki, Alertmanager", "grafana", true, true),
                A("harbor", "Harbor", "Anwendungen", 18, "Eigene Container-Registry", "harbor", true, true),
                A("vaultwarden", "Vaultwarden", "Sicherheit", 19, "Bitwarden-kompatibler Passwort-Manager", "vaultwarden", true),
                A("uptime-kuma", "Uptime Kuma", "Beobachtung", 20, "Statusseite, überwacht jedes Add-on", "status", true),
                A("headlamp", "Headlamp", "Anwendungen", 21, "Kubernetes-Weboberfläche", "headlamp", true),
                A("homepage", "Homepage", "Anwendungen", 22, "Startseite mit allen Add-on-Oberflächen", "home", true),
                A("mobile", "proxkube Mobile", "Anwendungen", 23, "iPhone-App für den Home-Bildschirm: Status, Logs und Mitteilungen – braucht Tailscale"),
                A("falco", "Falco", "Sicherheit", 0, "eBPF-Laufzeitschutz und Angriffserkennung"),
                A("velero", "Velero", "Speicher", 0, "Backup von Cluster-Zustand und Volumes"),
                A("kyverno", "Kyverno", "Sicherheit", 0, "Richtlinien prüfen und durchsetzen"),
                A("loki", "Loki", "Beobachtung", 0, "Log-Sammlung (Teil von Monitoring)"),
                A("alertmanager", "Alertmanager", "Beobachtung", 0, "Alarme an Discord/Slack (Teil von Monitoring)"),
            };
        }

        /// <summary>Ausgabe von "proxkube addon list --json" in den Katalog übernehmen. false = keine gültige Antwort.</summary>
        public static bool MergeAddonJson(string json, List<AddonRow> rows, Dictionary<string, string> env)
        {
            var start = json.IndexOf('{');
            if (start < 0) return false;
            try
            {
                using var doc = JsonDocument.Parse(json.Substring(start));
                var domain = env != null && env.TryGetValue("CLOUDFLARE_DOMAIN", out var d) ? d : "";
                void Take(string prop)
                {
                    if (!doc.RootElement.TryGetProperty(prop, out var arr) || arr.ValueKind != JsonValueKind.Array) return;
                    foreach (var e in arr.EnumerateArray())
                    {
                        var name = Str(e, "name");
                        var row = rows.FirstOrDefault(r => r.Name == name);
                        if (row == null) { row = new AddonRow { Name = name, Label = name, Category = "Sonstige", Order = 200 }; rows.Add(row); }
                        row.Status = Str(e, "status");
                        row.Chart = Str(e, "chart");
                        row.Namespace = Str(e, "namespace");
                        if (row.Installed && domain.Length > 0 && row.DomainPrefix.Length > 0)
                            row.Url = $"https://{row.DomainPrefix}.{domain}";
                    }
                }
                Take("installed");
                Take("not_installed");
                return true;
            }
            catch { return false; }
        }

        // -------------------------------------------------------------- Audit

        public class AuditReport
        {
            public string Cluster = "";
            public string Timestamp = "";
            public int Pass, Warn, Fail, Skip;
            public List<AuditCheck> Checks = new();
        }

        public static AuditReport ParseAudit(string json)
        {
            var start = json.IndexOf('{');
            if (start < 0) throw new InvalidOperationException("Keine Audit-Daten erhalten:\n" + json.Trim());
            using var doc = JsonDocument.Parse(json.Substring(start));
            var root = doc.RootElement;
            var r = new AuditReport { Cluster = Str(root, "cluster"), Timestamp = Str(root, "timestamp") };
            if (root.TryGetProperty("summary", out var sum))
            {
                r.Pass = Int(sum, "pass"); r.Warn = Int(sum, "warn"); r.Fail = Int(sum, "fail"); r.Skip = Int(sum, "skip");
            }
            if (root.TryGetProperty("checks", out var checks) && checks.ValueKind == JsonValueKind.Array)
                foreach (var c in checks.EnumerateArray())
                {
                    var ch = new AuditCheck { Section = Str(c, "section"), Name = Str(c, "name"), Status = Str(c, "status"), Message = Str(c, "message") };
                    if (c.TryGetProperty("details", out var det) && det.ValueKind == JsonValueKind.Array)
                        foreach (var x in det.EnumerateArray()) if (x.ValueKind == JsonValueKind.String) ch.Details.Add(x.GetString());
                    r.Checks.Add(ch);
                }
            return r;
        }

        static string Str(JsonElement e, string name) =>
            e.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";

        static int Int(JsonElement e, string name) =>
            e.TryGetProperty(name, out var v) && v.TryGetInt32(out var i) ? i : 0;
    }
}
