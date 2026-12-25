using System.Text.Json;
using Microsoft.UI.Xaml.Controls;

namespace ProxkubeDesktop.Core
{
    /// <summary>Auswahl „Apps dazu“ der Einrichtung: Pakete aus dem App-Katalog der Engine.</summary>
    public sealed class BundlePicker
    {
        const string Base = "Nur die Basis (Traefik, Speicher, Homepage)";

        public ComboBox Box { get; } = Ui.Combo("Apps dazu", new[] { Base }, 0, 560);
        public event Action Changed;

        List<(string name, string label, List<string> items)> _bundles = new();
        readonly Dictionary<string, (string label, long mem)> _catalog = new();

        public BundlePicker() => Box.SelectionChanged += (_, _) => Changed?.Invoke();

        public async void Load()
        {
            if (_catalog.Count > 0 || !Pk.EngineOk) return;
            var (code, json) = await Task.Run(() => Pk.RunQuick("app-catalog", 30000, withConfig: false));
            var start = json.IndexOf('{');
            if (code != 0 || start < 0) return;
            try
            {
                using var doc = JsonDocument.Parse(json.Substring(start));
                foreach (var a in doc.RootElement.GetProperty("apps").EnumerateArray())
                    _catalog[a.GetProperty("name").GetString() ?? ""] = (a.GetProperty("label").GetString() ?? "", a.GetProperty("memMiB").GetInt64());
                _bundles = doc.RootElement.GetProperty("bundles").EnumerateArray().Select(b => (
                    b.GetProperty("name").GetString() ?? "", Lang.FromEngine(b.GetProperty("label").GetString() ?? ""),
                    b.GetProperty("items").EnumerateArray().Select(i => i.GetString() ?? "").ToList())).ToList();
            }
            catch (JsonException) { return; }
            Box.Items.Clear();
            Box.Items.Add(Base);
            foreach (var b in _bundles) Box.Items.Add($"Paket {b.label}: {string.Join(", ", b.items.Select(Label))}");
            Box.SelectedIndex = _bundles.FindIndex(b => b.name == "homelab-basis") + 1;
            Changed?.Invoke();
        }

        public string Label(string item) => _catalog.TryGetValue(item, out var c) ? c.label : Pk.Catalog().FirstOrDefault(a => a.Name == item)?.Label ?? item;

        long MemOf(string item) =>
            _catalog.TryGetValue(item, out var c) && c.mem > 0 ? c.mem :
            AddonGraph.Cached != null && AddonGraph.Cached.TryGetValue(item, out var i) ? i.MemMiB :
            item switch { "homepage" => 150, "uptime-kuma" => 200, "gitea" => 600, "woodpecker" => 300, "harbor" => 1100, _ => 250 };

        /// <summary>Gewählte Apps; Homepage kommt schon mit der Basis.</summary>
        public List<string> Items => Box.SelectedIndex > 0 && Box.SelectedIndex - 1 < _bundles.Count
            ? _bundles[Box.SelectedIndex - 1].items.Where(i => i != "homepage").ToList()
            : new List<string>();

        public long MemMiB => Items.Sum(MemOf);

        public IEnumerable<Step> Steps(string config = null) =>
            Items.Select(i => Pk.JobStep($"{Label(i)} installieren", "app", $"app install {i}", config: config));
    }
}
