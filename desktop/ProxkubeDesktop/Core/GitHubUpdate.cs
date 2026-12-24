using System.Diagnostics;
using System.IO.Compression;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Text;
using System.Text.Json;

namespace ProxkubeDesktop.Core
{
    public class ReleaseAsset
    {
        public long Id;
        public string Name = "";
        public string ApiUrl = "";
        public long Size;
    }

    public class ReleaseInfo
    {
        public string Tag = "";
        public string Name = "";
        public string Body = "";
        public string Published = "";
        public List<ReleaseAsset> Assets = new();
        public Version Version => GitHubUpdate.ParseVersion(Tag);
    }

    /// <summary>
    /// Releases aus GitHub (Repo MarcelSchindel/proxkube): "desktop-v1.0.N" enthält diese App samt
    /// proxkube.exe, kubectl.exe und helm.exe (ProxkubeDesktop.zip), gebaut von .github/workflows/desktop.yml.
    /// </summary>
    public static class GitHubUpdate
    {
        public const string DesktopZip = "ProxkubeDesktop.zip";
        const string TagPrefix = "desktop-v";

        static readonly HttpClient Http = new(new HttpClientHandler { AllowAutoRedirect = true }) { Timeout = TimeSpan.FromMinutes(10) };

        public static ReleaseInfo Latest { get; private set; }

        public static Version Current
        {
            get
            {
                var v = typeof(GitHubUpdate).Assembly.GetName().Version ?? new Version(0, 0, 0);
                return new Version(v.Major, v.Minor, Math.Max(0, v.Build));
            }
        }

        public static Version ParseVersion(string tag)
        {
            var t = (tag ?? "");
            if (t.StartsWith(TagPrefix)) t = t.Substring(TagPrefix.Length);
            t = t.TrimStart('v', 'V');
            return System.Version.TryParse(t, out var v) ? new Version(v.Major, v.Minor, Math.Max(0, v.Build)) : new Version(0, 0, 0);
        }

        static string Repo => AppState.Cfg.GitHubRepo.Trim().Trim('/');
        public static bool Configured => !string.IsNullOrWhiteSpace(AppState.Cfg.GitHubRepo);
        public static bool UpdateAvailable => Latest != null && Latest.Version > Current && Latest.Assets.Any(a => a.Name == DesktopZip);

        static HttpRequestMessage Req(string url, string accept)
        {
            var r = new HttpRequestMessage(HttpMethod.Get, url);
            r.Headers.UserAgent.Add(new ProductInfoHeaderValue("ProxkubeDesktop", Current.ToString()));
            r.Headers.Accept.Add(new MediaTypeWithQualityHeaderValue(accept));
            r.Headers.Add("X-GitHub-Api-Version", "2022-11-28");
            var token = AppState.Cfg.GitHubToken;
            if (!string.IsNullOrWhiteSpace(token)) r.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token.Trim());
            return r;
        }

        static async Task<JsonDocument> GetJson(string url)
        {
            using var resp = await Http.SendAsync(Req(url, "application/vnd.github+json"));
            if ((int)resp.StatusCode == 404)
                throw new InvalidOperationException(string.IsNullOrWhiteSpace(AppState.Cfg.GitHubToken)
                    ? "Nicht gefunden – für ein privates Repo wird ein Token gebraucht (Einstellungen)."
                    : "Nicht gefunden (Repo-Name/Token prüfen oder es wurde noch nichts gebaut).");
            if ((int)resp.StatusCode == 401) throw new InvalidOperationException("Token ungültig oder abgelaufen (Einstellungen).");
            resp.EnsureSuccessStatusCode();
            return JsonDocument.Parse(await resp.Content.ReadAsStringAsync());
        }

        static ReleaseInfo ReadRelease(JsonElement root)
        {
            var info = new ReleaseInfo
            {
                Tag = Str(root, "tag_name"),
                Name = Str(root, "name"),
                Body = Str(root, "body"),
                Published = Str(root, "published_at"),
            };
            if (root.TryGetProperty("assets", out var assets))
                foreach (var a in assets.EnumerateArray())
                    info.Assets.Add(new ReleaseAsset
                    {
                        Id = a.GetProperty("id").GetInt64(),
                        Name = Str(a, "name"),
                        ApiUrl = Str(a, "url"),
                        Size = a.TryGetProperty("size", out var s) ? s.GetInt64() : 0,
                    });
            return info;
        }

        /// <summary>Neueste Desktop-Version suchen (Releases mit Tag desktop-v…).</summary>
        public static async Task<ReleaseInfo> CheckAsync()
        {
            using var doc = await GetJson($"https://api.github.com/repos/{Repo}/releases?per_page=40");
            ReleaseInfo best = null;
            foreach (var r in doc.RootElement.EnumerateArray())
            {
                if (r.TryGetProperty("draft", out var d) && d.GetBoolean()) continue;
                if (!Str(r, "tag_name").StartsWith(TagPrefix)) continue;
                var info = ReadRelease(r);
                if (!info.Assets.Any(a => a.Name == DesktopZip)) continue;
                if (best == null || info.Version > best.Version) best = info;
            }
            Latest = best;
            return best;
        }

        static string Str(JsonElement e, string name) =>
            e.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";

        /// <summary>Datei eines Releases nach path laden (erst .part, dann umbenennen).</summary>
        public static async Task DownloadAsset(ReleaseAsset a, string path, IProgress<double> progress = null)
        {
            var part = path + ".part";
            using var resp = await Http.SendAsync(Req(a.ApiUrl, "application/octet-stream"), HttpCompletionOption.ResponseHeadersRead);
            resp.EnsureSuccessStatusCode();
            var total = resp.Content.Headers.ContentLength ?? a.Size;
            long done = 0;
            await using (var src = await resp.Content.ReadAsStreamAsync())
            await using (var dst = File.Create(part))
            {
                var buf = new byte[81920];
                int n;
                while ((n = await src.ReadAsync(buf)) > 0)
                {
                    await dst.WriteAsync(buf.AsMemory(0, n));
                    done += n;
                    if (total > 0) progress?.Report((double)done / total);
                }
            }
            if (total > 0 && done != total) throw new IOException($"Download unvollständig ({done:N0} von {total:N0} Bytes).");
            File.Move(part, path, true);
        }

        /// <summary>
        /// Neue Version herunterladen, entpacken und ein kleines Skript starten, das nach dem Beenden
        /// der App die Dateien austauscht und sie neu startet. Danach muss die App sich beenden.
        /// </summary>
        public static async Task PrepareSelfUpdate(IProgress<double> progress)
        {
            var a = Latest?.Assets.FirstOrDefault(x => x.Name == DesktopZip) ?? throw new InvalidOperationException(DesktopZip + " fehlt im Release.");
            var dir = Path.Combine(Path.GetTempPath(), "pkd_download");
            Directory.CreateDirectory(dir);
            var zip = Path.Combine(dir, a.Name);
            await DownloadAsset(a, zip, progress);
            var stage = Path.Combine(Path.GetTempPath(), "pkd_update_" + Latest.Version);
            if (Directory.Exists(stage)) Directory.Delete(stage, true);
            ZipFile.ExtractToDirectory(zip, stage);
            var exe = Directory.GetFiles(stage, "ProxkubeDesktop.exe", SearchOption.AllDirectories).FirstOrDefault()
                      ?? throw new InvalidOperationException("ProxkubeDesktop.exe fehlt im Update.");
            var src = Path.GetDirectoryName(exe);
            var dst = AppContext.BaseDirectory.TrimEnd('\\');
            int pid = Environment.ProcessId;

            var cmd = Path.Combine(Path.GetTempPath(), "pkd_update.cmd");
            var sb = new StringBuilder();
            sb.AppendLine("@echo off");
            sb.AppendLine("title proxkube Desktop wird aktualisiert");
            sb.AppendLine(":wait");
            sb.AppendLine($"tasklist /fi \"PID eq {pid}\" 2>nul | find \"{pid}\" >nul && (timeout /t 1 /nobreak >nul & goto wait)");
            // Noch laufende Engine-Prozesse (Statusabfrage, Port-Forward …) sperren ihre .exe – robocopy hätte sie
            // sonst nach den Wiederholungen stillschweigend übersprungen und die alte Engine behalten
            sb.AppendLine($"powershell -NoProfile -Command \"Get-Process proxkube,kubectl,helm -ErrorAction SilentlyContinue | Where-Object {{ $_.Path -like '{dst}\\*' }} | Stop-Process -Force\" >nul 2>nul");
            // /IS /IT: auch gleich große Dateien ersetzen (proxkube.exe ändert sich oft nur in der Versionsangabe)
            var log = Path.Combine(Path.GetTempPath(), "pkd_update.log");
            var copy = $"robocopy \"{src}\" \"{dst}\" /E /IS /IT /R:10 /W:2 /NP /LOG:\"{log}\" >nul";
            sb.AppendLine(copy);
            // Exitcode ab 8 = Dateien nicht kopiert: kurz warten und noch einmal
            sb.AppendLine($"if errorlevel 8 (timeout /t 5 /nobreak >nul & {copy.Replace("/LOG:", "/LOG+:")})");
            sb.AppendLine($"start \"\" \"{dst}\\ProxkubeDesktop.exe\"");
            sb.AppendLine($"rmdir /s /q \"{stage}\" >nul 2>nul");
            File.WriteAllText(cmd, sb.ToString(), Encoding.Default);
            Process.Start(new ProcessStartInfo("cmd.exe", $"/c \"{cmd}\"") { UseShellExecute = false, CreateNoWindow = true });
        }
    }
}
