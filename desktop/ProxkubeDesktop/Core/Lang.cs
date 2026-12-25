using System.Globalization;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Englische Oberfläche. Die Texte der App sind deutsch im Code; Assets\en.json bildet sie auf Englisch ab
    /// (genaue Texte, Vorlagen mit {0}-Platzhaltern für zusammengesetzte Texte, längere Teilstücke). Übersetzt wird
    /// beim Anzeigen: <see cref="Translate"/> geht den sichtbaren Baum (Seite, Navigation, offene Dialoge) durch und
    /// ersetzt Texte, Überschriften, Platzhalter und Tooltips – Eingaben und Daten bleiben unberührt.
    /// </summary>
    public static class Lang
    {
        public static bool En { get; private set; }

        static readonly Dictionary<string, string> Exact = new(StringComparer.Ordinal);
        static readonly List<(Regex re, string en)> Patterns = new();
        static readonly List<(string de, string en)> Pieces = new();
        static readonly Dictionary<string, string> Memo = new(StringComparer.Ordinal);
        // Gegenrichtung für Texte der Engine (englisch) in der deutschen Oberfläche – dieselbe en.json, umgedreht
        static readonly Dictionary<string, string> DeExact = new(StringComparer.Ordinal);
        static readonly List<(Regex re, string de)> DePatterns = new();

        /// <summary>Gewählte Sprache: Einstellung, sonst die von Windows (Deutsch → Deutsch, alles andere → Englisch).</summary>
        public static string Resolve(string setting) =>
            setting is "de" or "en" ? setting : CultureInfo.CurrentUICulture.TwoLetterISOLanguageName == "de" ? "de" : "en";

        public static void Init(string setting)
        {
            En = Resolve(setting) == "en";
            if (!En)
            {
                LoadEngineTexts();
                return;
            }
            var ci = CultureInfo.GetCultureInfo("en-US");
            CultureInfo.DefaultThreadCurrentCulture = ci;
            CultureInfo.DefaultThreadCurrentUICulture = ci;
            CultureInfo.CurrentCulture = ci;
            CultureInfo.CurrentUICulture = ci;
            try
            {
                var file = Path.Combine(AppContext.BaseDirectory, "Assets", "en.json");
                using var doc = JsonDocument.Parse(File.ReadAllText(file));
                foreach (var p in doc.RootElement.EnumerateObject())
                {
                    var de = p.Name;
                    var en = p.Value.GetString() ?? de;
                    if (Regex.IsMatch(de, @"\{\d+\}")) Patterns.Add((ToRegex(de), en));
                    else
                    {
                        Exact[de] = en;
                        // Teilstücke für zusammengesetzte Texte – nur eindeutige (mit Leerzeichen bzw. lang genug)
                        if (de.Trim().Length >= 6 && (de.Contains(' ') || de.Length >= 12)) Pieces.Add((de, en));
                    }
                }
                Pieces.Sort((a, b) => b.de.Length.CompareTo(a.de.Length));
                // die genaueste Vorlage zuerst: „Stand {0} · alle 60 s“ vor „Stand {0}“
                Patterns.Sort((a, b) => b.re.ToString().Length.CompareTo(a.re.ToString().Length));
            }
            catch (Exception ex)
            {
                App.Log("Sprache", ex);
            }
        }

        /// <summary>en.json umgedreht laden: Englisch → Deutsch, für <see cref="FromEngine"/>.</summary>
        static void LoadEngineTexts()
        {
            try
            {
                var file = Path.Combine(AppContext.BaseDirectory, "Assets", "en.json");
                using var doc = JsonDocument.Parse(File.ReadAllText(file));
                foreach (var p in doc.RootElement.EnumerateObject())
                {
                    var en = p.Value.GetString();
                    if (string.IsNullOrEmpty(en)) continue;
                    if (!Regex.IsMatch(en, @"\{\d+\}")) DeExact.TryAdd(en, p.Name);
                    // nur Vorlagen mit genug festem Text – „{0} ({1})“ o. ä. würde sonst beliebige Texte treffen
                    else if (Regex.Replace(en, @"\{\d+\}", "").Trim().Length >= 12) DePatterns.Add((ToRegex(en), p.Name));
                }
                // die genaueste (längste) Vorlage zuerst
                DePatterns.Sort((a, b) => b.re.ToString().Length.CompareTo(a.re.ToString().Length));
            }
            catch (Exception ex)
            {
                App.Log("Sprache", ex);
            }
        }

        /// <summary>
        /// Text aus der Engine (englisch, z. B. HA-Analyse, App-Katalog) für die Oberfläche: auf Deutsch zurückübersetzt,
        /// in der englischen Oberfläche unverändert. Platzhalter werden selbst wieder übersetzt („Service web: …“).
        /// </summary>
        public static string FromEngine(string s)
        {
            if (En || string.IsNullOrWhiteSpace(s)) return s;
            if (DeExact.TryGetValue(s, out var de)) return de;
            foreach (var (re, tpl) in DePatterns)
            {
                var m = re.Match(s);
                if (!m.Success) continue;
                return Regex.Replace(tpl, @"\{(\d+)\}", x => m.Groups["p" + x.Groups[1].Value] is { Success: true } g ? FromEngine(g.Value) : x.Value);
            }
            return s;
        }

        static Regex ToRegex(string template)
        {
            var sb = new StringBuilder("^");
            var last = 0;
            foreach (Match m in Regex.Matches(template, @"\{(\d+)\}"))
            {
                sb.Append(Regex.Escape(template[last..m.Index]));
                sb.Append("(?<p").Append(m.Groups[1].Value).Append(">.*?)");
                last = m.Index + m.Length;
            }
            sb.Append(Regex.Escape(template[last..])).Append('$');
            return new Regex(sb.ToString(), RegexOptions.Singleline | RegexOptions.CultureInvariant);
        }

        /// <summary>Text übersetzen (Deutsch bleibt, wenn nichts passt).</summary>
        public static string T(string s)
        {
            if (!En || string.IsNullOrWhiteSpace(s)) return s;
            lock (Memo)
            {
                if (Memo.TryGetValue(s, out var hit)) return hit;
            }
            var r = Lookup(s);
            lock (Memo)
            {
                if (Memo.Count > 20000) Memo.Clear();
                Memo[s] = r;
            }
            return r;
        }

        static string Lookup(string s)
        {
            if (Exact.TryGetValue(s, out var en)) return en;
            foreach (var (re, tpl) in Patterns)
            {
                var m = re.Match(s);
                if (!m.Success) continue;
                // Platzhalter selbst können übersetzbare Teile enthalten (z. B. ein Status)
                return Regex.Replace(tpl, @"\{(\d+)\}", x => m.Groups["p" + x.Groups[1].Value] is { Success: true } g ? T(g.Value) : x.Value);
            }
            var res = s;
            foreach (var (de, enPiece) in Pieces)
                if (res.Contains(de, StringComparison.Ordinal)) res = res.Replace(de, enPiece, StringComparison.Ordinal);
            return res;
        }

        // ── sichtbaren Baum übersetzen ─────────────────────────────────────────

        /// <summary>Alle Texte unter root (und die offenen Popups/Dialoge) übersetzen.</summary>
        public static void Translate(DependencyObject root, XamlRoot xamlRoot)
        {
            if (!En || root == null) return;
            Walk(root);
            if (xamlRoot == null) return;
            try
            {
                foreach (var popup in VisualTreeHelper.GetOpenPopupsForXamlRoot(xamlRoot))
                    if (popup.Child != null) Walk(popup.Child);
            }
            catch { }
        }

        static void Walk(DependencyObject d)
        {
            Apply(d);
            // Elemente, die gerade abgebaut werden, werfen hier COMException (z. B. RPC_E_WRONG_THREAD) –
            // dann diesen Zweig überspringen, der nächste Durchlauf erwischt ihn
            int n;
            try { n = VisualTreeHelper.GetChildrenCount(d); }
            catch (System.Runtime.InteropServices.COMException) { return; }
            for (var i = 0; i < n; i++)
            {
                DependencyObject c;
                try { c = VisualTreeHelper.GetChild(d, i); }
                catch (System.Runtime.InteropServices.COMException) { return; }
                if (c != null) Walk(c);
            }
        }

        static void Set(string current, Action<string> set)
        {
            if (string.IsNullOrEmpty(current)) return;
            var t = T(current);
            if (!ReferenceEquals(t, current) && t != current) set(t);
        }

        static void Apply(DependencyObject d)
        {
            switch (d)
            {
                case TextBlock tb when tb.Inlines.Count <= 1:
                    Set(tb.Text, v => tb.Text = v);
                    break;
                case TextBox box:
                    if (box.Header is string h) Set(h, v => box.Header = v);
                    Set(box.PlaceholderText, v => box.PlaceholderText = v);
                    break;
                case PasswordBox pb:
                    if (pb.Header is string ph) Set(ph, v => pb.Header = v);
                    break;
                case NumberBox nb:
                    if (nb.Header is string nh) Set(nh, v => nb.Header = v);
                    break;
                case ComboBox cb:
                    if (cb.Header is string ch) Set(ch, v => cb.Header = v);
                    Set(cb.PlaceholderText, v => cb.PlaceholderText = v);
                    break;
                case ToggleSwitch ts:
                    if (ts.Header is string th) Set(th, v => ts.Header = v);
                    break;
                case NavigationViewItem ni:
                    if (ni.Content is string nc) Set(nc, v => ni.Content = v);
                    break;
                case ContentControl cc when cc.Content is string s:   // Button, CheckBox, RadioButton …
                    Set(s, v => cc.Content = v);
                    break;
                case SelectorBarItem sbi:
                    Set(sbi.Text, v => sbi.Text = v);
                    break;
                case InfoBar ib:
                    Set(ib.Title, v => ib.Title = v);
                    Set(ib.Message, v => ib.Message = v);
                    break;
            }
            if (d is FrameworkElement fe)
            {
                // Elemente, die gerade neu aufgebaut oder entfernt werden, werfen hier E_UNEXPECTED –
                // dann einfach überspringen, der nächste Durchlauf erwischt sie
                try
                {
                    if (ToolTipService.GetToolTip(fe) is string tip) Set(tip, v => ToolTipService.SetToolTip(fe, v));
                }
                catch (System.Runtime.InteropServices.COMException) { }
            }
        }

        /// <summary>
        /// Übersetzt eine Seite fortlaufend: nach jedem Layout-Durchlauf (gebündelt) – so werden auch neu
        /// aufgebaute Listen und Dialoge erfasst. Ohne Englisch passiert nichts.
        /// </summary>
        public static void Attach(FrameworkElement root, Microsoft.UI.Dispatching.DispatcherQueue queue)
        {
            if (!En) return;
            // gebündelt: höchstens alle 250 ms (Animationen lösen ständig Layout-Durchläufe aus)
            var timer = queue.CreateTimer();
            timer.Interval = TimeSpan.FromMilliseconds(250);
            timer.IsRepeating = false;
            timer.Tick += (_, _) =>
            {
                try { Translate(root, root.XamlRoot); }
                catch (Exception ex) { App.Log("Sprache", ex); }
            };
            root.LayoutUpdated += (_, _) => { if (!timer.IsRunning) timer.Start(); };
        }
    }
}
