package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed VERSAO
var versionFile string

var version = strings.TrimSpace(versionFile)

const releasesURL = "https://github.com/cesarveras74/backup-hd/releases"

const oldSuffix = ".antigo"

// updater troca o programa pela versão publicada no GitHub. Só roda quando a
// pessoa pede e só mexe no próprio executável, nunca nos backups.
type updater struct {
	url, exe, asset, current string
}

func assetName() string {
	switch runtime.GOOS {
	case "windows":
		return "Backup-Windows.exe"
	case "darwin":
		return "Backup-Mac"
	}
	return "Backup-Linux"
}

func (u *updater) get(url string, limit int64, d time.Duration) ([]byte, error) {
	c := http.Client{Timeout: d}
	r, err := c.Get(url)
	if err != nil {
		return nil, errors.New("não consegui acessar o GitHub; confira a internet ou se a rede bloqueia o site")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("o GitHub respondeu com erro %d", r.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, errors.New("o download foi interrompido")
	}
	if int64(len(b)) > limit {
		return nil, errors.New("o arquivo baixado é maior que o esperado")
	}
	return b, nil
}

func parseVersion(s string) (v [3]int, ok bool) {
	p := strings.Split(s, ".")
	if len(p) != 3 {
		return v, false
	}
	for i, x := range p {
		n, err := strconv.Atoi(x)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func newer(a, b string) bool {
	va, ok1 := parseVersion(a)
	vb, ok2 := parseVersion(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range va {
		if va[i] != vb[i] {
			return va[i] > vb[i]
		}
	}
	return false
}

// check devolve a versão publicada, se for mais nova, e o SHA-256 esperado.
func (u *updater) check() (ver, sum string, err error) {
	b, err := u.get(u.url+"/latest/download/versao.txt", 1<<16, 20*time.Second)
	if err != nil {
		return "", "", err
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return "", "", errors.New("a informação de versão veio vazia")
	}
	if _, ok := parseVersion(f[0]); !ok {
		return "", "", errors.New("não entendi a informação de versão publicada")
	}
	if !newer(f[0], u.current) {
		return "", "", nil
	}
	for i := 1; i+1 < len(f); i += 2 {
		if f[i+1] == u.asset {
			return f[0], f[i], nil
		}
	}
	return "", "", errors.New("a versão nova não tem arquivo para este sistema")
}

func (u *updater) apply() (string, error) {
	ver, sum, err := u.check()
	if err != nil {
		return "", err
	}
	if ver == "" {
		return "", errors.New("o programa já está atualizado")
	}
	b, err := u.get(u.url+"/download/v"+ver+"/"+u.asset, 100<<20, 10*time.Minute)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	if !strings.EqualFold(hex.EncodeToString(h[:]), sum) {
		return "", errors.New("o arquivo baixado chegou com defeito e foi descartado")
	}
	tmp := u.exe + ".novo"
	defer os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	// O Windows não deixa apagar um programa aberto, mas deixa renomear.
	old := u.exe + oldSuffix
	os.Remove(old)
	if err := os.Rename(u.exe, old); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, u.exe); err != nil {
		if e := os.Rename(old, u.exe); e != nil {
			return "", fmt.Errorf("a troca falhou; renomeie %s para %s", old, u.exe)
		}
		return "", err
	}
	return ver, nil
}
