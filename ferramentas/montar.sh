#!/usr/bin/env bash
# Gera em pacote/ todos os arquivos de uma versão.
set -euo pipefail
cd "$(dirname "$0")/.."
export CGO_ENABLED=0
P=pacote; T=$(mktemp -d); mkdir -p $P "$T/Backup" "$T/Backup-Script"
b() { GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w" -o "$3" .; }
b windows amd64 $P/Backup-Windows.exe
b linux amd64 $P/Backup-Linux
b darwin amd64 "$T/intel"
b darwin arm64 "$T/arm"
python3 ferramentas/mac_universal.py "$T/intel" "$T/arm" $P/Backup-Mac
chmod 755 $P/Backup-Mac
cp script/Backup.bat $P/
grep -q $'\r$' $P/Backup.bat || { echo "Backup.bat precisa de CRLF"; exit 1; }
{ cat VERSAO; (cd $P && sha256sum Backup-Windows.exe Backup-Mac Backup-Linux Backup.bat); } | sed 's/ \*/  /; s/$/\r/' > "$T/versao.txt"
cp $P/Backup-{Windows.exe,Mac,Linux} LEIA-ME.txt "$T/Backup/"
cp script/* "$T/Backup-Script/"
R=$PWD
(cd "$T" && zip -qr "$R/$P/Backup-HD.zip" Backup && zip -qr "$R/$P/Backup-Script.zip" Backup-Script)
mv "$T/versao.txt" $P/
