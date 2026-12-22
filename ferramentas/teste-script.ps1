# Testa o Backup.bat no Windows de verdade, com o Robocopy real.
$ErrorActionPreference = 'Stop'
$t = Join-Path $env:RUNNER_TEMP 'bat'; $hd = "$t\HD & meu"; $o = "$t\Meus Docs & Cia (1)"
New-Item -ItemType Directory -Force $hd, "$o\sub 100%" | Out-Null
Copy-Item script\Backup.bat $hd
Set-Content "$o\a.txt" 'v1'; Set-Content "$o\sub 100%\ação.txt" 'b'; Set-Content "$o\~`$aberto.docx" 'x'
cmd /c mklink /J "$o\laco" "$o" | Out-Null
$env:BACKUP_TESTE = '1'
function Rodar($linhas) {
  [IO.File]::WriteAllText("$t\in.txt", (($linhas -join "`r`n") + "`r`n"))
  $p = Start-Process cmd.exe -ArgumentList '/d /c ""Backup.bat" < ..\in.txt > ..\out.txt 2>&1"' -WorkingDirectory $hd -PassThru -NoNewWindow
  if (-not $p.WaitForExit(60000)) { $p.Kill($true); Get-Content "$t\out.txt" -Tail 60; throw 'o script travou' }
  $s = Get-Content "$t\out.txt" -Raw; Write-Host $s; $s
}
function Conferir($c, $m) { if (-not $c) { throw "FALHA: $m" }; Write-Host "OK $m" }
$atual = "$hd\Backups\$env:COMPUTERNAME\Atual\" + $o.Replace(':', '')
$s = Rodar @('1', "`"$o`"", '1', 'C:\naoexiste', '2', '3', '0')
Conferir ($s -match 'CONCLUIDO SEM FALHAS') 'concluiu'
Conferir ($s -match 'nao encontrada') 'recusa pasta inexistente'
Conferir ((Get-Content "$atual\a.txt") -eq 'v1') 'copiou'
Conferir (Test-Path -LiteralPath "$atual\sub 100%\ação.txt") 'acentos e simbolos'
Conferir (-not (Test-Path "$atual\laco")) 'ignora atalho em circulo'
Conferir (@(Get-ChildItem "$hd\Backups\$env:COMPUTERNAME" -Filter 'Copia completa*').Count -eq 1) 'copia com data'
Set-Content "$o\a.txt" 'versao 2'; Remove-Item -LiteralPath "$o\sub 100%\ação.txt"
$s = Rodar @('2', '0')
Conferir ((Get-Content "$atual\a.txt") -eq 'versao 2') 'atualizou o alterado'
Conferir (Test-Path -LiteralPath "$atual\sub 100%\ação.txt") 'manteve o apagado'
Set-Content "$o\a.txt" 'versao 3, com outro tamanho'
$f = [IO.File]::Open("$o\a.txt", 'Open', 'ReadWrite', 'None')
$s = Rodar @('2', '0'); $f.Close()
Conferir ($s -match 'NAO esta completo') 'avisa arquivo em uso'
Conferir ((Get-Content "$atual\a.txt") -eq 'versao 2') 'copia antiga continua inteira'
