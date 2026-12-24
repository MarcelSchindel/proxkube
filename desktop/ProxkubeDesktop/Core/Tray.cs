using System.Runtime.InteropServices;

namespace ProxkubeDesktop.Core
{
    /// <summary>
    /// Symbol im Infobereich (Shell_NotifyIcon) mit Menü „Öffnen / Beenden“ und Sprechblasen-Benachrichtigungen,
    /// die Windows 10/11 als normale Benachrichtigung anzeigt. Die Fenster-Nachrichten kommen über eine
    /// Unterklasse des Hauptfensters (SetWindowSubclass).
    /// </summary>
    public static class Tray
    {
        const int WM_APP_TRAY = 0x8000 + 0x51;
        const int WM_LBUTTONUP = 0x0202, WM_RBUTTONUP = 0x0205, WM_LBUTTONDBLCLK = 0x0203, NIN_BALLOONUSERCLICK = 0x0405;
        const uint NIM_ADD = 0, NIM_MODIFY = 1, NIM_DELETE = 2;
        const uint NIF_MESSAGE = 0x1, NIF_ICON = 0x2, NIF_TIP = 0x4, NIF_INFO = 0x10;
        const uint NIIF_INFO = 1, NIIF_WARNING = 2, NIIF_ERROR = 3;
        const uint MF_STRING = 0, MF_SEPARATOR = 0x800;
        const uint TPM_RETURNCMD = 0x100, TPM_RIGHTBUTTON = 0x2, TPM_BOTTOMALIGN = 0x20;
        const uint IMAGE_ICON = 1, LR_LOADFROMFILE = 0x10;

        [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
        struct NOTIFYICONDATAW
        {
            public uint cbSize;
            public IntPtr hWnd;
            public uint uID;
            public uint uFlags;
            public uint uCallbackMessage;
            public IntPtr hIcon;
            [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 128)] public string szTip;
            public uint dwState;
            public uint dwStateMask;
            [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 256)] public string szInfo;
            public uint uTimeoutOrVersion;
            [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 64)] public string szInfoTitle;
            public uint dwInfoFlags;
            public Guid guidItem;
            public IntPtr hBalloonIcon;
        }

        [StructLayout(LayoutKind.Sequential)]
        struct POINT { public int X, Y; }

        delegate IntPtr SubclassProc(IntPtr hWnd, uint msg, IntPtr wParam, IntPtr lParam, UIntPtr id, UIntPtr refData);

        [DllImport("shell32.dll", CharSet = CharSet.Unicode)] static extern bool Shell_NotifyIconW(uint msg, ref NOTIFYICONDATAW data);
        [DllImport("comctl32.dll")] static extern bool SetWindowSubclass(IntPtr hWnd, SubclassProc proc, UIntPtr id, UIntPtr refData);
        [DllImport("comctl32.dll")] static extern IntPtr DefSubclassProc(IntPtr hWnd, uint msg, IntPtr wParam, IntPtr lParam);
        [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern IntPtr LoadImageW(IntPtr hInst, string name, uint type, int cx, int cy, uint load);
        [DllImport("user32.dll")] static extern IntPtr CreatePopupMenu();
        [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern bool AppendMenuW(IntPtr menu, uint flags, UIntPtr id, string text);
        [DllImport("user32.dll")] static extern int TrackPopupMenu(IntPtr menu, uint flags, int x, int y, int reserved, IntPtr hWnd, IntPtr rect);
        [DllImport("user32.dll")] static extern bool DestroyMenu(IntPtr menu);
        [DllImport("user32.dll")] static extern bool GetCursorPos(out POINT p);
        [DllImport("user32.dll")] static extern bool SetForegroundWindow(IntPtr hWnd);
        [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern uint RegisterWindowMessageW(string name);

        static IntPtr _hwnd, _icon;
        static SubclassProc _proc;   // Referenz halten, sonst sammelt der GC den Delegaten ein
        static uint _taskbarCreated;
        static bool _added;

        /// <summary>Wird beim Klick auf das Symbol bzw. eine Benachrichtigung aufgerufen.</summary>
        public static Action ShowWindow;
        /// <summary>Menüpunkt „Beenden“.</summary>
        public static Action ExitApp;

        public static void Init(IntPtr hwnd, string iconPath)
        {
            try
            {
                _hwnd = hwnd;
                _icon = File.Exists(iconPath) ? LoadImageW(IntPtr.Zero, iconPath, IMAGE_ICON, 16, 16, LR_LOADFROMFILE) : IntPtr.Zero;
                _taskbarCreated = RegisterWindowMessageW("TaskbarCreated");
                _proc = WndProc;
                SetWindowSubclass(hwnd, _proc, (UIntPtr)0x504B, UIntPtr.Zero);
                Add();
            }
            catch (Exception ex)
            {
                App.Log("Tray", ex);
            }
        }

        static NOTIFYICONDATAW Data(uint flags) => new()
        {
            cbSize = (uint)Marshal.SizeOf<NOTIFYICONDATAW>(),
            hWnd = _hwnd,
            uID = 1,
            uFlags = flags,
            uCallbackMessage = WM_APP_TRAY,
            hIcon = _icon,
            szTip = "proxkube Desktop",
            szInfo = "",
            szInfoTitle = "",
        };

        static void Add()
        {
            var d = Data(NIF_MESSAGE | NIF_ICON | NIF_TIP);
            _added = Shell_NotifyIconW(NIM_ADD, ref d);
        }

        public static void Remove()
        {
            if (!_added) return;
            var d = Data(0);
            Shell_NotifyIconW(NIM_DELETE, ref d);
            _added = false;
        }

        /// <summary>Benachrichtigung (Windows zeigt sie als Toast an).</summary>
        public static void Notify(string title, string message, bool error = false)
        {
            try
            {
                if (!_added) return;
                var d = Data(NIF_INFO);
                d.szInfoTitle = Trim(Lang.T(title), 63);
                d.szInfo = Trim(message.Length == 0 ? " " : Lang.T(message), 255);
                d.dwInfoFlags = error ? NIIF_ERROR : NIIF_WARNING;
                Shell_NotifyIconW(NIM_MODIFY, ref d);
            }
            catch (Exception ex)
            {
                App.Log("Tray", ex);
            }
        }

        /// <summary>Hinweis ohne Warnsymbol (z. B. „läuft im Hintergrund weiter“).</summary>
        public static void Info(string title, string message)
        {
            if (!_added) return;
            var d = Data(NIF_INFO);
            d.szInfoTitle = Trim(Lang.T(title), 63);
            d.szInfo = Trim(Lang.T(message), 255);
            d.dwInfoFlags = NIIF_INFO;
            Shell_NotifyIconW(NIM_MODIFY, ref d);
        }

        static string Trim(string s, int max) => s.Length <= max ? s : s[..(max - 1)] + "…";

        static IntPtr WndProc(IntPtr hWnd, uint msg, IntPtr wParam, IntPtr lParam, UIntPtr id, UIntPtr refData)
        {
            if (msg == WM_APP_TRAY)
            {
                switch ((int)lParam.ToInt64() & 0xFFFF)
                {
                    case WM_LBUTTONUP:
                    case WM_LBUTTONDBLCLK:
                    case NIN_BALLOONUSERCLICK:
                        ShowWindow?.Invoke();
                        break;
                    case WM_RBUTTONUP:
                        Menu();
                        break;
                }
                return IntPtr.Zero;
            }
            if (_taskbarCreated != 0 && msg == _taskbarCreated) Add();   // Explorer neu gestartet
            return DefSubclassProc(hWnd, msg, wParam, lParam);
        }

        static void Menu()
        {
            var menu = CreatePopupMenu();
            AppendMenuW(menu, MF_STRING, (UIntPtr)1, "proxkube Desktop öffnen");
            AppendMenuW(menu, MF_SEPARATOR, UIntPtr.Zero, null);
            AppendMenuW(menu, MF_STRING, (UIntPtr)2, "Beenden");
            GetCursorPos(out var p);
            SetForegroundWindow(_hwnd);
            var cmd = TrackPopupMenu(menu, TPM_RETURNCMD | TPM_RIGHTBUTTON | TPM_BOTTOMALIGN, p.X, p.Y, 0, _hwnd, IntPtr.Zero);
            DestroyMenu(menu);
            if (cmd == 1) ShowWindow?.Invoke();
            else if (cmd == 2) ExitApp?.Invoke();
        }
    }
}
