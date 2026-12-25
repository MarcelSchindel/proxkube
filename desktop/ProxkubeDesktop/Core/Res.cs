using Microsoft.UI;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;
using Windows.UI;

namespace ProxkubeDesktop.Core
{
    /// <summary>Sicherer Zugriff auf Farben/Brushes aus den App-Ressourcen (mit Ersatzfarbe).</summary>
    public static class Res
    {
        /// <summary>Helles Design aktiv (setzt MainWindow).</summary>
        public static bool Light { get; set; }
        public static ElementTheme Theme => Light ? ElementTheme.Light : ElementTheme.Dark;
        /// <summary>Hell oder dunkel laut Windows.</summary>
        public static ElementTheme SystemTheme => Application.Current.RequestedTheme == ApplicationTheme.Light ? ElementTheme.Light : ElementTheme.Dark;

        public static Brush Brush(string key, Color fallback) => Brush(key, fallback, Light);

        static Brush Brush(string key, Color fallback, bool light)
        {
            try
            {
                if (Application.Current.Resources.ThemeDictionaries.TryGetValue(light ? "Light" : "Default", out var d)
                    && d is ResourceDictionary dict && dict.TryGetValue(key, out var t) && t is Brush tb)
                    return tb;
                if (Application.Current.Resources.TryGetValue(key, out var v) && v is Brush b)
                    return b;
            }
            catch { }
            return new SolidColorBrush(fallback);
        }

        public static Brush Accent => Brush("AccentBrush", ColorHelper.FromArgb(255, 0xA7, 0x8B, 0xFA));
        public static Brush Ok => Brush("OkBrush", ColorHelper.FromArgb(255, 0x3D, 0xD6, 0x8C));
        public static Brush Err => Brush("ErrBrush", ColorHelper.FromArgb(255, 0xFF, 0x6B, 0x6B));
        public static Brush Warn => Brush("WarnBrush", ColorHelper.FromArgb(255, 0xFF, 0xB5, 0x47));
        public static Brush Muted => Brush("MutedBrush", ColorHelper.FromArgb(255, 0x7A, 0x7F, 0x8A));
        /// <summary>Farben für die Konsole – sie ist in beiden Designs dunkel.</summary>
        public static Brush OnDark(string key) => Brush(key, ColorHelper.FromArgb(255, 0xCD, 0xC9, 0xF0), false);
        public static Brush Frame => Brush("FrameBrush", ColorHelper.FromArgb(255, 0x4A, 0x3F, 0xD0));
        public static Brush FrameDeep => Brush("FrameDeepBrush", ColorHelper.FromArgb(255, 0x3D, 0x33, 0xB4));
        public static Brush Text => Brush("TextFillColorPrimaryBrush", ColorHelper.FromArgb(255, 255, 255, 255));
        public static FontFamily Display => Application.Current.Resources.TryGetValue("DisplayFont", out var v) && v is FontFamily f ? f : new FontFamily("Segoe UI");
        public static Brush TextSecondary => Brush("TextFillColorSecondaryBrush", ColorHelper.FromArgb(200, 255, 255, 255));
        public static Brush CardStroke => Brush("CardStrokeColorDefaultBrush", ColorHelper.FromArgb(25, 255, 255, 255));
        public static Brush ConsoleBg => Brush("ConsoleBackgroundBrush", ColorHelper.FromArgb(200, 14, 16, 21));

        public static Brush ForState(string key) => key switch
        {
            "ok" => Ok,
            "err" => Err,
            "acc" => Accent,
            "warn" => Warn,
            _ => Muted,
        };
    }
}
