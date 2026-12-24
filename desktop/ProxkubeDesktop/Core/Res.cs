using Microsoft.UI;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Media;
using Windows.UI;

namespace ProxkubeDesktop.Core
{
    /// <summary>Sicherer Zugriff auf Farben/Brushes aus den App-Ressourcen (mit Ersatzfarbe).</summary>
    public static class Res
    {
        public static Brush Brush(string key, Color fallback)
        {
            try
            {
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
