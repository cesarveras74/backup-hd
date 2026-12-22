# Instala versões "antigas" e confere que elas se atualizam pelo GitHub.
$ErrorActionPreference = 'Stop'
$ver = (Get-Content VERSAO).Trim(); $t = Join-Path $env:RUNNER_TEMP 'upd'
New-Item -ItemType Directory -Force "$t\ref" | Out-Null
$url = "https://github.com/cesarveras74/backup-hd/releases/download/v$ver"
foreach ($n in 'Backup.bat', 'Backup-Windows.exe') { curl.exe -fsSL --retry 5 -o "$t\ref\$n" "$url/$n"; if ($LASTEXITCODE) { throw $n } }
function Igual($a, $b, $m) { if ((Get-FileHash $a).Hash -ne (Get-FileHash $b).Hash) { throw "FALHA: $m" }; Write-Host "OK $m" }

$env:BACKUP_TESTE = '1'
$bat = [IO.File]::ReadAllText("$PWD\script\Backup.bat").Replace("VERSAO=$ver", 'VERSAO=0.0.1')
[IO.File]::WriteAllText("$t\Backup.bat", $bat)
[IO.File]::WriteAllText("$t\in.txt", "6`r`nS`r`n")
cmd /d /c "cd /d $t && Backup.bat < in.txt"
Igual "$t\Backup.bat" "$t\ref\Backup.bat" 'script atualizado'

Set-Content VERSAO '0.0.1'; go build -o "$t\Backup-Windows.exe" .; if ($LASTEXITCODE) { throw 'build' }
$env:BACKUP_SEM_NAVEGADOR = '1'
$p = Start-Process "$t\Backup-Windows.exe" -PassThru
for ($i = 0; $i -lt 50 -and -not (Test-Path "$t\dados\aberto.txt"); $i++) { Start-Sleep -Milliseconds 200 }
Start-Sleep 1
$u = [Uri](Get-Content "$t\dados\aberto.txt" -Raw); $h = @{ 'X-Token' = $u.Query.Substring(3) }
$r = Invoke-RestMethod "http://$($u.Authority)/api/update" -Method Post -Headers $h -Body '{}'
if ($r.new -ne $ver) { throw 'versao errada' }
Invoke-RestMethod "http://$($u.Authority)/api/quit" -Method Post -Headers $h -Body '{}' | Out-Null
$p.WaitForExit(10000) | Out-Null
Igual "$t\Backup-Windows.exe" "$t\ref\Backup-Windows.exe" 'executavel atualizado'
