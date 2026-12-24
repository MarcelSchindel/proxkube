using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using ProxkubeDesktop.Core;

namespace ProxkubeDesktop.Pages
{
    /// <summary>Neue Versionen der App (mit proxkube, kubectl und helm) und die mitgelieferten Werkzeuge.</summary>
    public sealed class UpdatesPage : ActionPage
    {
        readonly TextBlock _tools = new() { TextWrapping = TextWrapping.Wrap, IsTextSelectionEnabled = true, FontFamily = new Microsoft.UI.Xaml.Media.FontFamily("Cascadia Mono, Consolas"), FontSize = 12.5 };
        readonly TextBlock _appState = new() { TextWrapping = TextWrapping.Wrap };
        readonly TextBlock _notes = new() { Style = Ui.St("HintText"), IsTextSelectionEnabled = true, MaxHeight = 260 };
        readonly Button _appUpdate;

        public UpdatesPage() : base("Updates", "Die App bringt proxkube, kubectl und helm selbst mit – ein App-Update aktualisiert alles zusammen.")
        {
            _appUpdate = Ui.Btn("Jetzt aktualisieren", "", (_, _) => AppState.Window?.StartSelfUpdate(), true);
            _appUpdate.IsEnabled = false;
            Add(Ui.Card("proxkube Desktop", null,
                _appState,
                Ui.Row(3, Ui.Btn("Nach Updates suchen", "", (_, _) => CheckApp(true)), _appUpdate),
                _notes));

            Add(Ui.Card("Mitgelieferte Werkzeuge",
                "Liegen im Ordner Engine neben der App und laufen auf diesem PC. Auf dem Proxmox-Host muss nichts installiert werden.",
                _tools,
                Ui.Btn("Ordner öffnen", "", (_, _) => Tools.OpenUrl(Pk.EngineDir))));
        }

        public override void Shown()
        {
            base.Shown();
            CheckApp(false);
            ShowTools();
        }

        async void ShowTools()
        {
            _tools.Text = "…";
            _tools.Text = await Task.Run(() =>
            {
                string V(string exe, params string[] args)
                {
                    var path = Path.Combine(Pk.EngineDir, exe);
                    if (!File.Exists(path)) return "fehlt";
                    try
                    {
                        var (code, output) = Tools.RunQuick(path, args, 15000);
                        return (output ?? "").Trim().Split('\n').FirstOrDefault()?.Trim() ?? "?";
                    }
                    catch (Exception ex) { return ex.Message; }
                }
                return $"proxkube  {Pk.EngineVersion(V("proxkube.exe", "version"))}\n" +
                       $"kubectl   {V("kubectl.exe", "version", "--client")}\n" +
                       $"helm      {V("helm.exe", "version", "--short")}";
            });
        }

        async void CheckApp(bool verbose)
        {
            _appState.Text = $"Installiert: {GitHubUpdate.Current} · suche …";
            try
            {
                var rel = await GitHubUpdate.CheckAsync();
                if (rel == null) { _appState.Text = $"Installiert: {GitHubUpdate.Current} · noch kein Desktop-Release auf GitHub."; return; }
                var avail = GitHubUpdate.UpdateAvailable;
                _appState.Text = $"Installiert: {GitHubUpdate.Current} · neueste: {rel.Version}" + (avail ? " – Update verfügbar" : " – aktuell");
                _appState.Foreground = avail ? Res.Warn : Res.Ok;
                _appUpdate.IsEnabled = avail;
                _notes.Text = PlainNotes(rel.Body);
                if (verbose && !avail) AppState.Toast("proxkube Desktop ist aktuell.", InfoBarSeverity.Success);
            }
            catch (Exception ex)
            {
                _appState.Text = $"Installiert: {GitHubUpdate.Current} · Prüfung fehlgeschlagen: {ex.Message}";
                _appState.Foreground = Res.Err;
            }
        }

        /// <summary>Release-Notes (Markdown) als schlichten Text: ohne ##, **, _ – Listen mit •.</summary>
        static string PlainNotes(string md)
        {
            var lines = (md ?? "").Replace("\r", "").Split('\n').Select(l =>
            {
                l = System.Text.RegularExpressions.Regex.Replace(l, @"^\s*#{1,6}\s+", "");
                l = System.Text.RegularExpressions.Regex.Replace(l, @"^(\s*)[-*]\s+", "$1• ");
                l = l.Replace("**", "").Replace("`", "");
                l = System.Text.RegularExpressions.Regex.Replace(l, @"(?<!\w)_(.+?)_(?!\w)", "$1");
                return l;
            });
            return string.Join("\n", lines).Trim();
        }
    }
}
