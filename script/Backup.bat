@echo off
setlocal EnableExtensions DisableDelayedExpansion
title Backup no HD
set "VERSAO=1.1.0"
set "SITE=https://github.com/cesarveras74/backup-hd/releases"
rem Usa so o Robocopy, que ja vem no Windows. Nao pede administrador,
rem nao instala nada e nunca apaga arquivos do computador nem do backup.

set "BASE=%~dp0"
if "%BASE:~-1%"=="\" set "BASE=%BASE:~0,-1%"
set "LISTA=%BASE%\pastas-%COMPUTERNAME%.txt"
set "DEST=%BASE%\Backups\%COMPUTERNAME%"
set "VAZIOS=0"

:menu
echo.
echo ================ BACKUP NO HD %VERSAO% ================
echo Pastas escolhidas:
if exist "%LISTA%" (type "%LISTA%") else (echo   nenhuma ainda)
echo.
echo  1 - Adicionar uma pasta
echo  2 - Fazer backup (copia so o que mudou)
echo  3 - Fazer copia completa separada, com a data
echo  4 - Abrir a pasta do backup
echo  5 - Limpar a lista de pastas (nao apaga arquivos)
echo  6 - Atualizar este programa pelo GitHub
echo  0 - Sair
echo.
set "OP="
set /p "OP=Digite o numero e tecle Enter: "
if not defined OP (
  set /a VAZIOS+=1
  goto vazio
)
set "VAZIOS=0"
set "OP=%OP:"=%"
if "%OP%"=="1" goto adicionar
if "%OP%"=="2" goto atual
if "%OP%"=="3" goto completa
if "%OP%"=="4" goto abrir
if "%OP%"=="5" goto limpar
if "%OP%"=="6" goto atualizar
if "%OP%"=="0" goto fim
goto menu

:vazio
if %VAZIOS% GEQ 10 goto fim
goto menu

:adicionar
echo.
echo Arraste a pasta para dentro desta janela e tecle Enter.
set "P="
set /p "P=Pasta: "
if not defined P goto menu
set "P=%P:"=%"
if not defined P goto menu
if "%P:~-1%"=="\" set "P=%P:~0,-1%"
if "%P:~2%"=="" (
  echo Escolha uma pasta, nao o disco inteiro.
  goto menu
)
if not exist "%P%\" (
  echo Pasta nao encontrada: "%P%"
  goto menu
)
if /i "%P%"=="%BASE%" (
  echo Essa e a pasta do proprio backup.
  goto menu
)
>>"%LISTA%" (echo "%P%")
if errorlevel 1 echo Nao consegui gravar no HD.
goto menu

:atual
set "ALVO=%DEST%\Atual"
goto copiar

:completa
call :agora
set "ALVO=%DEST%\Copia completa %AGORA%"
goto copiar

:copiar
if not exist "%LISTA%" (
  echo Adicione uma pasta primeiro.
  goto menu
)
call :agora
if not exist "%BASE%\Registros" md "%BASE%\Registros"
set "LOG=%BASE%\Registros\%AGORA%.txt"
set "FALHAS=0"
set "FEITAS=0"
for /f "usebackq delims=" %%P in ("%LISTA%") do (
  set "O=%%~P"
  call :uma
)
echo.
echo ----------------------------------------------
if "%FALHAS%"=="0" (
  echo BACKUP CONCLUIDO SEM FALHAS. Pastas copiadas: %FEITAS%
) else (
  echo ATENCAO: pastas com falha: %FALHAS%. O backup NAO esta completo.
  echo Feche os programas abertos e tente de novo.
)
echo Relatorio: "%LOG%"
echo Antes de tirar o HD, saia do programa e ejete o disco.
goto menu

:uma
set "R=%O::=%"
if "%O:~0,2%"=="\\" set "R=Rede\%O:~2%"
echo.
echo Copiando "%O%"
if not exist "%O%\" (
  echo   FALHA: pasta nao encontrada. A copia antiga foi mantida.
  >>"%LOG%" echo FALHA: pasta nao encontrada: "%O%"
  set /a FALHAS+=1
  exit /b
)
rem /E subpastas   /XJ ignora atalhos de sistema   /FFT tolera a hora do FAT
rem /R:1 /W:1 tenta de novo uma vez   /XD nao copia o backup dentro dele mesmo
robocopy "%O%" "%ALVO%\%R%" /E /XJ /FFT /R:1 /W:1 /COPY:DAT /DCOPY:T /NP /NDL /XD "%BASE%" /XF Thumbs.db desktop.ini "~$*" /LOG+:"%LOG%" /TEE
if errorlevel 8 (
  set /a FALHAS+=1
  echo   FALHA: alguns arquivos nao foram copiados.
) else (
  set /a FEITAS+=1
)
exit /b

:agora
set "HORA=%TIME:~0,8%"
set "HORA=%HORA: =0%"
set "AGORA=%DATE% %HORA::=-%"
set "AGORA=%AGORA:/=-%"
exit /b

:abrir
if not exist "%DEST%" (
  echo Ainda nao ha backup deste computador.
  goto menu
)
explorer "%DEST%"
goto menu

:limpar
if exist "%LISTA%" del "%LISTA%"
goto menu

:atualizar
rem Troca so este arquivo .bat. Nao mexe nos backups nem na lista de pastas.
set "INFO=%BASE%\versao.tmp"
set "NOVO=%BASE%\Backup.novo"
where curl.exe >nul 2>nul
if errorlevel 1 (
  echo Este Windows nao tem o curl. Baixe a versao nova em:
  echo   %SITE%
  goto menu
)
echo Procurando versao nova...
curl.exe -fsSL --max-time 30 -o "%INFO%" "%SITE%/latest/download/versao.txt"
if errorlevel 1 goto semrede
set "NOVA="
for /f "usebackq delims=" %%V in ("%INFO%") do if not defined NOVA set "NOVA=%%V"
del "%INFO%"
if not defined NOVA goto defeito
if "%NOVA%"=="%VERSAO%" (
  echo Voce ja tem a versao mais recente.
  goto menu
)
echo Versao disponivel: "%NOVA%". A sua: "%VERSAO%".
set "SIM="
set /p "SIM=Atualizar agora? Digite S e tecle Enter: "
if not defined SIM goto menu
set "SIM=%SIM:"=%"
if /i not "%SIM%"=="S" goto menu
curl.exe -fsSL --max-time 120 -o "%NOVO%" "%SITE%/download/v%NOVA%/Backup.bat"
if errorlevel 1 goto semrede
rem Confere se veio inteiro: a versao certa no comeco e a marca no final.
findstr /c:"VERSAO=%NOVA%" "%NOVO%" >nul || goto defeito
findstr /b /c:"rem FIM-DO-ARQUIVO" "%NOVO%" >nul || goto defeito
copy /y "%~f0" "%BASE%\Backup-anterior.txt" >nul || goto defeito
rem Tudo em um bloco: o arquivo muda enquanto roda, entao nada mais pode ser lido dele.
(
  move /y "%NOVO%" "%~f0" >nul && echo Atualizado para "%NOVA%". Abra o Backup.bat de novo.
  if not defined BACKUP_TESTE pause
  exit
)

:semrede
echo Nao consegui acessar o GitHub. Pode ser a internet ou um bloqueio da rede.
echo Nada foi alterado. Voce tambem pode baixar em:
echo   %SITE%
goto limpatmp

:defeito
echo O download veio com defeito. Nada foi alterado.
:limpatmp
if exist "%INFO%" del "%INFO%"
if exist "%NOVO%" del "%NOVO%"
goto menu

:fim
endlocal
exit /b
rem FIM-DO-ARQUIVO
