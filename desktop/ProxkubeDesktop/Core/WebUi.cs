using System.Diagnostics;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Text.Json;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Weboberfläche eines Add-ons öffnen – auch ohne Domain/Ingress: kubectl port-forward (mitgeliefertes kubectl,
    /// kubeconfig des Clusters) auf einen freien Port auf 127.0.0.1, dann den Browser starten.
    /// Die Weiterleitungen laufen, bis die App beendet wird.
    /// </summary>
    public static class WebUi
    {
        /// <summary>Namespace (falls proxkube keinen meldet), Service-Name (Teilstring) und Pfad der Oberfläche.</summary>
        static readonly Dictionary<string, (string ns, string svc, string path)> Known = new()
        {
            ["headlamp"] = ("headlamp", "headlamp", "/"),
            ["monitoring"] = ("monitoring", "grafana", "/"),
            ["argocd"] = ("argocd", "argocd-server", "/"),
            ["gitea"] = ("gitea", "gitea-http", "/"),
            ["longhorn"] = ("longhorn-system", "longhorn-frontend", "/"),
            ["authentik"] = ("authentik", "authentik-server", "/"),
            ["vault"] = ("vault", "vault-ui", "/ui/"),
            ["uptime-kuma"] = ("uptime-kuma", "uptime-kuma", "/"),
            ["mobile"] = ("proxkube-mobile", "proxkube-mobile", "/"),
            ["homepage"] = ("homepage", "homepage", "/"),
            ["vaultwarden"] = ("vaultwarden", "vaultwarden", "/"),
            ["harbor"] = ("harbor", "harbor", "/"),
            ["woodpecker"] = ("woodpecker", "woodpecker-server", "/"),
            ["hubble-ui"] = ("kube-system", "hubble-ui", "/"),
            // Dashboard hängt am internen Entrypoint "traefik" (8080), nicht am Service
            ["traefik"] = ("traefik", "traefik", "/dashboard/"),
        };

        static readonly Dictionary<string, (Process proc, string url)> Running = new();

        public static bool HasUi(string addon) => Known.ContainsKey(addon);

        static string Kubectl => Path.Combine(Pk.EngineDir, "kubectl.exe");

        /// <summary>kubeconfig des aktiven Clusters (KUBECONFIG_LOCAL, sonst %USERPROFILE%\.kube\config-&lt;cluster&gt;).</summary>
        public static string KubeconfigPath() => KubeconfigPath(AppState.Cfg.ActiveConfig);

        /// <summary>kubeconfig einer beliebigen Cluster-Konfiguration.</summary>
        public static string KubeconfigPath(string envFile)
        {
            var env = Pk.ReadEnv(envFile);
            var home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
            if (env.TryGetValue("KUBECONFIG_LOCAL", out var p) && p.Length > 0)
                return Path.GetFullPath(p.Replace("$HOME", home).Replace("~/", home + "/"));
            var name = env.TryGetValue("CLUSTER_NAME", out var n) && n.Length > 0 ? n : "k8s";
            return Path.Combine(home, ".kube", "config-" + name);
        }

        /// <summary>Mitgeliefertes kubectl mit der kubeconfig des aktiven Clusters (Hintergrund-Thread).</summary>
        public static (int code, string output) Run(params string[] args)
        {
            var all = new List<string> { "--kubeconfig", KubeconfigPath() };
            all.AddRange(args);
            return Tools.RunQuick(Kubectl, all, 30000);
        }

        /// <summary>Service und Port finden: Name passend zum Add-on, Port bevorzugt http/https/web.</summary>
        static (string target, int port, bool https) FindTarget(string addon, string ns, string svcHint)
        {
            if (addon == "traefik") return ("deployment/traefik", 8080, false);
            var (code, json) = Run("get", "svc", "-n", ns, "-o", "json");
            if (code != 0) throw new InvalidOperationException(Remote.FirstLine(json) ?? "kubectl get svc fehlgeschlagen");
            using var doc = JsonDocument.Parse(json.Substring(Math.Max(0, json.IndexOf('{'))));
            var services = new List<(string name, List<(string pname, int port)> ports)>();
            var headless = new List<(string name, List<(string pname, int port)> ports)>();   // nur wenn es nichts anderes gibt, z. B. Gitea
            foreach (var item in doc.RootElement.GetProperty("items").EnumerateArray())
            {
                var name = item.GetProperty("metadata").GetProperty("name").GetString() ?? "";
                var spec = item.GetProperty("spec");
                var target = spec.TryGetProperty("clusterIP", out var cip) && cip.GetString() == "None" ? headless : services;
                var ports = new List<(string, int)>();
                if (spec.TryGetProperty("ports", out var ps))
                    foreach (var p in ps.EnumerateArray())
                        ports.Add((p.TryGetProperty("name", out var pn) ? pn.GetString() ?? "" : "", p.GetProperty("port").GetInt32()));
                if (ports.Count > 0) target.Add((name, ports));
            }
            var svc = services.Where(s => s.name == svcHint).Concat(
                      services.Where(s => s.name.Contains(svcHint, StringComparison.OrdinalIgnoreCase)).OrderBy(s => s.name.Length)).Concat(
                      headless.Where(s => s.name == svcHint)).FirstOrDefault();
            if (svc.name == null && svcHint == "vault-ui") svc = services.FirstOrDefault(s => s.name == "vault");
            if (svc.name == null) throw new InvalidOperationException($"Kein passender Service in Namespace {ns} gefunden.");

            string[] prefer = { "http", "http-web", "web", "https", "ui", "service" };
            var port = svc.ports.OrderBy(p => { var i = Array.IndexOf(prefer, p.pname.ToLowerInvariant()); return i < 0 ? 99 : i; })
                                .ThenBy(p => p.port is 80 or 443 or 8080 or 3000 ? 0 : 1).First();
            var https = port.port == 443 || port.pname.Contains("https", StringComparison.OrdinalIgnoreCase);
            return ("svc/" + svc.name, port.port, https);
        }

        /// <summary>
        /// Feste lokale Ports, wo die Oberfläche den Host prüft: Homepage lässt ohne Konfiguration nur
        /// localhost:3000 / 127.0.0.1:3000 zu („Host validation failed“ bei anderen Ports); Harbor ist ohne Domain
        /// auf externalURL http://localhost:8080 eingestellt (Weiterleitungen beim Login).
        /// </summary>
        static readonly Dictionary<string, int> PreferredPort = new() { ["homepage"] = 3000, ["harbor"] = 8080 };

        static int FreePort(int preferred = 0)
        {
            if (preferred > 0)
            {
                try
                {
                    var p = new TcpListener(IPAddress.Loopback, preferred);
                    p.Start();
                    p.Stop();
                    return preferred;
                }
                catch (SocketException) { }   // belegt -> beliebiger freier Port
            }
            var l = new TcpListener(IPAddress.Loopback, 0);
            l.Start();
            var port = ((IPEndPoint)l.LocalEndpoint).Port;
            l.Stop();
            return port;
        }

        /// <summary>Weiterleitung starten (oder wiederverwenden) und die lokale Adresse liefern. Blockiert – aus Task.Run aufrufen.</summary>
        public static string Start(string addon, string reportedNs)
        {
            lock (Running)
            {
                if (Running.TryGetValue(addon, out var r) && !r.proc.HasExited) return r.url;
            }
            if (!File.Exists(Kubectl)) throw new InvalidOperationException("kubectl.exe fehlt im Ordner Engine.");
            if (!File.Exists(KubeconfigPath())) throw new InvalidOperationException("kubeconfig nicht gefunden: " + KubeconfigPath());
            var k = Known[addon];
            var ns = string.IsNullOrEmpty(reportedNs) ? k.ns : reportedNs;
            var (target, port, https) = FindTarget(addon, ns, k.svc);
            return Forward(addon, ns, target, port, https, k.path, PreferredPort.TryGetValue(addon, out var pp) ? pp : 0);
        }

        /// <summary>Weiterleitung zu einem App-Service (Seite Apps: Namespace = App-Name). Blockiert – aus Task.Run aufrufen.</summary>
        public static string StartService(string app, string service, int port)
        {
            var key = "app:" + app;
            lock (Running)
            {
                if (Running.TryGetValue(key, out var r) && !r.proc.HasExited) return r.url;
            }
            if (!File.Exists(Kubectl)) throw new InvalidOperationException("kubectl.exe fehlt im Ordner Engine.");
            if (!File.Exists(KubeconfigPath())) throw new InvalidOperationException("kubeconfig nicht gefunden: " + KubeconfigPath());
            return Forward(key, app, "svc/" + service, port, port == 443, "/", 0);
        }

        static string Forward(string key, string ns, string target, int port, bool https, string path, int preferredLocal)
        {
            var local = FreePort(preferredLocal);

            var psi = new ProcessStartInfo(Kubectl)
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
                StandardOutputEncoding = Encoding.UTF8,
                StandardErrorEncoding = Encoding.UTF8,
            };
            foreach (var a in new[] { "--kubeconfig", KubeconfigPath(), "port-forward", "-n", ns, target, $"{local}:{port}", "--address", "127.0.0.1" })
                psi.ArgumentList.Add(a);
            var proc = Process.Start(psi);
            var ready = new TaskCompletionSource<bool>();
            var err = new StringBuilder();
            proc.OutputDataReceived += (_, e) => { if (e.Data?.Contains("Forwarding from") == true) ready.TrySetResult(true); };
            proc.ErrorDataReceived += (_, e) => { if (e.Data != null) lock (err) err.AppendLine(e.Data); };
            proc.BeginOutputReadLine();
            proc.BeginErrorReadLine();
            if (!ready.Task.Wait(20000) || proc.HasExited)
            {
                try { proc.Kill(true); } catch { }
                string msg;
                lock (err) msg = err.ToString().Trim();
                if (msg.Contains("tls: internal error"))
                    throw new InvalidOperationException("Das kubelet-Zertifikat des Nodes ist noch nicht freigegeben. " +
                        "Ein beliebiges Add-on installieren oder aktualisieren gibt es frei – danach erneut „Öffnen“.");
                throw new InvalidOperationException("Portweiterleitung kam nicht zustande" + (msg.Length > 0 ? ": " + Remote.FirstLine(msg) : "."));
            }
            var url = $"{(https ? "https" : "http")}://localhost:{local}{path}";
            lock (Running) Running[key] = (proc, url);
            return url;
        }

        /// <summary>Login-Token für Headlamp (ServiceAccount headlamp, von proxkube angelegt) oder null.</summary>
        public static string HeadlampToken()
        {
            var (code, b64) = Run("get", "secret", "headlamp-token", "-n", "headlamp", "-o", "jsonpath={.data.token}");
            if (code != 0 || string.IsNullOrWhiteSpace(b64)) return null;
            try { return Encoding.UTF8.GetString(Convert.FromBase64String(b64.Trim())); }
            catch { return null; }
        }

        public static void StopAll()
        {
            lock (Running)
            {
                foreach (var r in Running.Values) { try { if (!r.proc.HasExited) r.proc.Kill(true); } catch { } }
                Running.Clear();
            }
        }
    }
}
