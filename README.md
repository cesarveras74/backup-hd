# Backup no HD

Programa de backup que fica no próprio HD externo. Não precisa instalar nem de senha de administrador.

**[Baixar a versão mais recente](https://github.com/cesarveras74/backup-hd/releases/latest)**

| Arquivo | Para quem |
|---|---|
| `Backup-Script.zip` | Windows, sem executável: um `.bat` que usa o Robocopy do próprio Windows |
| `Backup-HD.zip` | Windows, Mac e Linux, com tela no navegador, versões anteriores e restauração |

Extraia o ZIP, copie a pasta para o HD e siga o `LEIA-ME.txt`.

## Atualizar

- No script: opção **6**.
- No programa com tela: **Procurar atualização**.

A atualização só acontece quando você pede e não mexe nos backups. Os seus arquivos nunca são enviados para o GitHub.

## Publicar uma versão nova

1. Mude o número em `VERSAO` e na linha `set "VERSAO=..."` de `script/Backup.bat`.
2. Envie para a `main`.

O GitHub testa em Windows, Mac e Linux e, se tudo passar, publica a versão.

## Desenvolvimento

`go test .` roda os testes e `ferramentas/montar.sh` gera os arquivos em `pacote/`.
