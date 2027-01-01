using System.Text;
using System.Text.RegularExpressions;
using Microsoft.UI.Dispatching;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Documents;
using Microsoft.UI.Xaml.Media;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Schnelle Ausgabe-Konsole: Zeilen werden gepuffert und alle 120 ms gesammelt angezeigt,
    /// damit lange Build-Logs die Oberfläche nicht ausbremsen. Fehler, Warnungen, OK-Meldungen und
    /// Abschnitts-Überschriften werden eingefärbt (normale Zeilen am Stück als ein Run, damit es schnell bleibt).
    /// </summary>
    public sealed class ConsoleView : UserControl
    {
        const int MaxChars = 400_000;

        readonly ScrollViewer _scroll;
        readonly TextBlock _text;
        readonly StringBuilder _all = new();
        readonly StringBuilder _pending = new();
        DispatcherQueueTimer _timer;
        bool _autoScroll = true, _scrolling;
        double _lastOffset;

        /// <summary>Höhe, wenn die Konsole in einer scrollbaren Seite unbegrenzt wachsen könnte – sie scrollt dann selbst.</summary>
        public double AutoHeight { get; set; } = 520;

        public ConsoleView()
        {
            _text = new TextBlock
            {
                FontFamily = new FontFamily("Cascadia Mono, Consolas"),
                FontSize = 12.5,
                TextWrapping = TextWrapping.Wrap,
                IsTextSelectionEnabled = true,
                Margin = new Thickness(14, 10, 14, 10),
                Foreground = Res.OnDark("TextFillColorSecondaryBrush"),
            };
            _scroll = new ScrollViewer
            {
                Content = _text,
                HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
                VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
            };
            // Mitlaufen nur abschalten, wenn der Benutzer nach oben scrollt; wieder ein, sobald er unten ist.
            // (Früher wurde bei jedem ViewChanged neu bewertet – wuchs der Text dazwischen, lief die Ausgabe nicht mehr mit.)
            _scroll.ViewChanged += (_, e) =>
            {
                var off = _scroll.VerticalOffset;
                if (off >= _scroll.ScrollableHeight - 24) _autoScroll = true;
                else if (off < _lastOffset - 4 && !_scrolling) _autoScroll = false;
                _lastOffset = off;
                if (!e.IsIntermediate) _scrolling = false;
            };
            Content = new Border
            {
                Child = _scroll,
                CornerRadius = new CornerRadius(12),
                Background = Res.ConsoleBg,
                BorderBrush = Res.CardStroke,
                BorderThickness = new Thickness(1),
            };
            Loaded += (_, _) =>
            {
                if (_timer != null) return;
                _timer = DispatcherQueue.CreateTimer();
                _timer.Interval = TimeSpan.FromMilliseconds(120);
                _timer.Tick += (_, _) => Flush();
                _timer.Start();
            };
            Unloaded += (_, _) => { _timer?.Stop(); _timer = null; Flush(); };
        }

        public string Text => _all.ToString() + _pending.ToString();

        static readonly Regex ErrRx = new(@"FEHLER|(?<!\b(?:no|0)\s)\b(?:error|failed)\b|fehlgeschlagen|nicht gefunden|not found|Exitcode [1-9]|✗|\bFAIL\b|CrashLoopBackOff|NotReady|(?-i:\bERR\b)",
            RegexOptions.IgnoreCase | RegexOptions.Compiled);
        static readonly Regex WarnRx = new(@"WARN|\[HINWEIS\]|Hinweis:|Achtung|⚠|(?-i:\bWRN\b)", RegexOptions.IgnoreCase | RegexOptions.Compiled);
        static readonly Regex OkRx = new(@"\[OK\]|^\s*(ok|fertig)\b|erfolgreich|bestanden|✓|\bPASS\b|\bReady\b|(?-i:\bRunning\b)", RegexOptions.IgnoreCase | RegexOptions.Compiled);
        static readonly Regex HeadRx = new(@"^\s*(==|>>>|---|──|▶)", RegexOptions.Compiled);

        static Brush BrushFor(string line)
        {
            if (line.Length == 0) return null;
            if (ErrRx.IsMatch(line)) return Res.OnDark("ErrBrush");
            if (WarnRx.IsMatch(line)) return Res.OnDark("WarnBrush");
            if (HeadRx.IsMatch(line)) return Res.OnDark("AccentBrush");
            if (OkRx.IsMatch(line)) return Res.OnDark("OkBrush");
            return null;
        }

        /// <summary>Zeilen als Runs anhängen; aufeinanderfolgende normale Zeilen werden zusammengefasst.</summary>
        void AppendRuns(string text)
        {
            var plain = new StringBuilder();
            void FlushPlain()
            {
                if (plain.Length == 0) return;
                _text.Inlines.Add(new Run { Text = plain.ToString() });
                plain.Clear();
            }
            foreach (var raw in text.Split('\n'))
            {
                var b = BrushFor(raw);
                if (b == null) { plain.Append(raw).Append('\n'); continue; }
                FlushPlain();
                _text.Inlines.Add(new Run { Text = raw + "\n", Foreground = b });
            }
            FlushPlain();
        }

        void Rebuild()
        {
            _text.Inlines.Clear();
            var t = _all.ToString();
            if (t.EndsWith('\n')) t = t.Substring(0, t.Length - 1);
            AppendRuns(t);
        }

        /// <summary>Es kommt Text an (evtl. aus einem Hintergrund-Thread).</summary>
        public event Action Written;

        public void AppendLine(string line)
        {
            Written?.Invoke();
            _pending.Append(line).Append('\n');
            if (_timer == null) Flush();
        }

        public void Clear()
        {
            _pending.Clear();
            _all.Clear();
            _text.Inlines.Clear();
            _autoScroll = true;
            _lastOffset = 0;
        }

        public void SetText(string text)
        {
            _pending.Clear();
            _all.Clear();
            _all.Append(text);
            Rebuild();
            _autoScroll = true;
            ScrollToEnd();
        }

        void Flush()
        {
            if (_pending.Length == 0) return;
            var chunk = _pending.ToString();
            _all.Append(chunk);
            _pending.Clear();
            if (_all.Length > MaxChars)
            {
                _all.Remove(0, _all.Length - MaxChars + 20_000);
                _all.Insert(0, "… (ältere Ausgabe gekürzt)\n");
                Rebuild();
            }
            else
            {
                AppendRuns(chunk.EndsWith('\n') ? chunk.Substring(0, chunk.Length - 1) : chunk);
            }
            if (_autoScroll) ScrollToEnd();
        }

        void ScrollToEnd()
        {
            _scroll.UpdateLayout();
            _scrolling = true;
            if (!_scroll.ChangeView(null, _scroll.ScrollableHeight, null, true)) _scrolling = false;
            _lastOffset = _scroll.ScrollableHeight;
        }

        /// <summary>
        /// In einer scrollbaren Seite (unbegrenzte Höhe) würde die Konsole mit jeder Zeile wachsen und nie selbst scrollen –
        /// dann auf AutoHeight (mindestens MinHeight) begrenzen, damit sie mitläuft.
        /// </summary>
        protected override Windows.Foundation.Size MeasureOverride(Windows.Foundation.Size available)
        {
            if (double.IsInfinity(available.Height) && double.IsNaN(Height))
                available = new Windows.Foundation.Size(available.Width, Math.Max(MinHeight, AutoHeight));
            var d = base.MeasureOverride(available);
            return d;
        }
    }
}
