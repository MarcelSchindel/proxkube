# Startet den GitHub-Actions-Runner (Aufgabe „GitHub Actions Runner“, bei jeder Anmeldung, volle Rechte).
# Liegt C:\runner-setup\token.json vor (vom Host-Skript in die VM kopiert), wird vorher registriert
# und die Datei gelöscht – das Token ist eine Stunde gültig und nur für diese Registrierung.
$dir = "C:\runner-setup"
$tok = Join-Path $dir "token.json"
Set-Location "C:\actions-runner"
if (Test-Path $tok) {
    $t = Get-Content $tok -Raw | ConvertFrom-Json
    Remove-Item $tok -Force
    & .\config.cmd --unattended --replace --url $t.url --token $t.token --name $t.name --labels $t.labels --work _work *>> (Join-Path $dir "register.log")
}
& .\run.cmd
