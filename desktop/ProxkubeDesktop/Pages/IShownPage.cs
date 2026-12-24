namespace ProxkubeDesktop.Pages
{
    /// <summary>
    /// Seiten werden ohne Frame.Navigate angezeigt (im Code gebaute Seiten haben keine XAML-Typinfos –
    /// Frame.Navigate stürzt dann ab). MainWindow ruft Shown/Hidden beim Wechsel auf.
    /// </summary>
    public interface IShownPage
    {
        void Shown();
        void Hidden();
    }
}
