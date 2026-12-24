using System.ComponentModel;
using System.Diagnostics;
using System.Runtime.CompilerServices;
using System.Text;
using Microsoft.UI.Dispatching;

namespace ProxkubeDesktop.Core
{
    public enum StepStatus { Pending, Running, Ok, Failed, Skipped }

    /// <summary>Ein externer Prozess-Schritt (ssh, scp, tar, powershell ...), bindbar für die Schrittliste.</summary>
    public class Step : INotifyPropertyChanged
    {
        public Step(string title, string exe, List<string> args)
        {
            Title = title;
            Exe = exe;
            Args = args;
        }

        /// <summary>Schritt, der im proxkube Desktop selbst läuft (statt eines externen Prozesses). Ausgabe über log, Fehler als Ausnahme.</summary>
        public Step(string title, Func<Action<string>, CancellationToken, Task> work)
        {
            Title = title;
            Work = work;
            Args = new List<string>();
        }

        public string Title { get; }
        public Func<Action<string>, CancellationToken, Task> Work { get; }
        public string Exe { get; }
        public List<string> Args { get; }
        public string WorkDir { get; set; } = "";
        /// <summary>Zusätzliche Umgebungsvariablen für den Prozess.</summary>
        public Dictionary<string, string> Env { get; } = new();
        public bool Utf8 { get; set; } = true;
        /// <summary>Ausgabe nicht in die Konsole schreiben (Statusabfragen).</summary>
        public bool Quiet { get; set; }
        /// <summary>Nach Prozessende: true = Schritt ok. Läuft im UI-Thread.</summary>
        public Func<Step, bool> OnDone { get; set; }
        /// <summary>Wird direkt vor dem Start aufgerufen (UI-Thread), z.B. um Argumente zu ergänzen.</summary>
        public Action<Step> BeforeStart { get; set; }
        public List<string> Output { get; } = new();
        public int ExitCode { get; set; } = -1;

        StepStatus _status = StepStatus.Pending;
        public StepStatus Status
        {
            get => _status;
            set
            {
                if (_status == value) return;
                _status = value;
                OnChanged();
                OnChanged(nameof(Glyph));
                OnChanged(nameof(IsRunning));
                OnChanged(nameof(GlyphVisible));
                OnChanged(nameof(TitleOpacity));
                OnChanged(nameof(StateKey));
            }
        }

        // ---- Anzeige ----
        public string Glyph => _status switch
        {
            StepStatus.Ok => "",       // Häkchen
            StepStatus.Failed => "",   // X
            StepStatus.Skipped => "",  // Minus
            _ => "",                   // Kreis
        };
        public bool IsRunning => _status == StepStatus.Running;
        public Microsoft.UI.Xaml.Visibility GlyphVisible => _status == StepStatus.Running ? Microsoft.UI.Xaml.Visibility.Collapsed : Microsoft.UI.Xaml.Visibility.Visible;
        public double TitleOpacity => _status == StepStatus.Pending || _status == StepStatus.Skipped ? 0.55 : 1.0;
        /// <summary>"ok" | "err" | "muted" | "acc" – wird in der Seite in eine Farbe übersetzt.</summary>
        public string StateKey => _status switch
        {
            StepStatus.Ok => "ok",
            StepStatus.Failed => "err",
            StepStatus.Running => "acc",
            _ => "muted",
        };

        public event PropertyChangedEventHandler PropertyChanged;
        void OnChanged([CallerMemberName] string n = null) => PropertyChanged?.Invoke(this, new PropertyChangedEventArgs(n));
    }

    /// <summary>
    /// Führt Schritte nacheinander aus, streamt die Ausgabe zeilenweise in den UI-Thread.
    /// Bei einem Fehler werden die restlichen Schritte als übersprungen markiert.
    /// </summary>
    public class StepRunner
    {
        readonly DispatcherQueue _dq;
        Process _current;
        CancellationTokenSource _cts;
        volatile bool _cancel;

        public StepRunner(DispatcherQueue dq) { _dq = dq; }

        public bool Busy { get; private set; }
        public IReadOnlyList<Step> Steps { get; private set; } = Array.Empty<Step>();

        /// <summary>Konsolen-Ziel (Zeile). Kann je Lauf umgehängt werden.</summary>
        public Action<string> Console { get; set; }
        /// <summary>Zusätzlicher Mitleser (z. B. für das Protokoll im Verlauf).</summary>
        public Action<string> Tap { get; set; }

        public void Cancel()
        {
            _cancel = true;
            try { _cts?.Cancel(); } catch { }
            try { if (_current != null && !_current.HasExited) _current.Kill(true); } catch { }
        }

        void Write(string line)
        {
            var c = Console;
            if (c != null) c(line);
            Tap?.Invoke(line);
        }

        /// <summary>Startet die Schritte. Rückgabe false, wenn der Runner schon läuft.</summary>
        public bool Start(IList<Step> steps, Action<bool, string> onFinished = null)
        {
            if (Busy) return false;
            Busy = true;
            _cancel = false;
            Steps = steps.ToList();
            _ = RunAll(onFinished);
            return true;
        }

        async Task RunAll(Action<bool, string> onFinished)
        {
            bool ok = true;
            string failedAt = "";
            for (int i = 0; i < Steps.Count; i++)
            {
                var s = Steps[i];
                if (_cancel)
                {
                    ok = false; failedAt = "Abgebrochen";
                    MarkRest(i);
                    break;
                }

                try { s.BeforeStart?.Invoke(s); } catch (Exception ex) { Write("Vorbereitung fehlgeschlagen: " + ex.Message); }
                s.Status = StepStatus.Running;
                if (!s.Quiet)
                {
                    Write("");
                    Write(">>> " + s.Title);
                }

                bool stepOk;
                try
                {
                    stepOk = s.Work != null ? await RunNative(s) : await RunProcess(s);
                }
                catch (Exception ex)
                {
                    Write("Start fehlgeschlagen: " + ex.Message);
                    stepOk = false;
                }

                if (_cancel)
                    stepOk = false;

                if (s.OnDone != null)
                {
                    try { stepOk = s.OnDone(s) && stepOk; }
                    catch (Exception ex) { Write("Auswertung fehlgeschlagen: " + ex.Message); stepOk = false; }
                }

                s.Status = stepOk ? StepStatus.Ok : StepStatus.Failed;
                if (!stepOk)
                {
                    ok = false;
                    failedAt = _cancel ? "Abgebrochen" : s.Title;
                    if (!s.Quiet)
                        Write(_cancel ? "--- abgebrochen" : $"--- FEHLER (Exitcode {s.ExitCode})");
                    MarkRest(i + 1);
                    break;
                }
            }
            Busy = false;
            _current = null;
            try { onFinished?.Invoke(ok, failedAt); } catch (Exception ex) { Write("Fehler: " + ex.Message); }
        }

        void MarkRest(int from)
        {
            for (int j = from; j < Steps.Count; j++)
                if (Steps[j].Status == StepStatus.Pending)
                    Steps[j].Status = StepStatus.Skipped;
        }

        async Task<bool> RunNative(Step s)
        {
            _cts = new CancellationTokenSource();
            void Log(string line) => _dq.TryEnqueue(() =>
            {
                s.Output.Add(line);
                if (!s.Quiet) Write(line);
            });
            try
            {
                await Task.Run(() => s.Work(Log, _cts.Token));
                s.ExitCode = 0;
                return true;
            }
            catch (OperationCanceledException) when (_cancel)
            {
                s.ExitCode = -1;
                return false;
            }
            catch (Exception ex)
            {
                Log("FEHLER: " + ex.Message);
                s.ExitCode = 1;
                return false;
            }
            finally
            {
                _cts.Dispose();
                _cts = null;
            }
        }

        Task<bool> RunProcess(Step s)
        {
            var enc = s.Utf8 ? new UTF8Encoding(false) : Tools.OemEncoding();
            var psi = new ProcessStartInfo(s.Exe)
            {
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
                RedirectStandardInput = true,
                StandardOutputEncoding = enc,
                StandardErrorEncoding = enc,
            };
            if (!string.IsNullOrEmpty(s.WorkDir)) psi.WorkingDirectory = s.WorkDir;
            foreach (var kv in s.Env) psi.Environment[kv.Key] = kv.Value;
            foreach (var a in s.Args) psi.ArgumentList.Add(a);

            var tcs = new TaskCompletionSource<bool>();
            var p = new Process { StartInfo = psi, EnableRaisingEvents = true };
            int open = 2;
            void Done()
            {
                if (Interlocked.Decrement(ref open) == 0)
                {
                    // beide Streams zu -> auf Prozessende warten
                    Task.Run(() =>
                    {
                        try { p.WaitForExit(); } catch { }
                        int code = -1;
                        try { code = p.ExitCode; } catch { }
                        _dq.TryEnqueue(() =>
                        {
                            s.ExitCode = code;
                            tcs.TrySetResult(code == 0);
                            p.Dispose();
                        });
                    });
                }
            }
            DataReceivedEventHandler handler = (_, e) =>
            {
                if (e.Data == null) { Done(); return; }
                var line = e.Data;
                _dq.TryEnqueue(() =>
                {
                    s.Output.Add(line);
                    if (!s.Quiet) Write(line);
                });
            };
            p.OutputDataReceived += handler;
            p.ErrorDataReceived += handler;

            p.Start();
            try { p.StandardInput.Close(); } catch { }
            _current = p;
            p.BeginOutputReadLine();
            p.BeginErrorReadLine();
            return tcs.Task;
        }
    }
}
