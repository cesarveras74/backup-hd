package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"
)

const tmpSuffix = ".parcial-backup"

const maxDepth = 200 // proteção contra atalhos em círculo

var ignored = map[string]bool{"thumbs.db": true, "desktop.ini": true, ".ds_store": true}

// Stats é o progresso mostrado na tela.
type Stats struct {
	TotalFiles int64 `json:"totalFiles"`
	TotalBytes int64 `json:"totalBytes"`
	Files      int64 `json:"files"`  // já processados, entre os TotalFiles
	Bytes      int64 `json:"bytes"`  // já processados, entre os TotalBytes
	Copied     int64 `json:"copied"` // realmente copiados
	Same       int64 `json:"same"`
	Archived   int64 `json:"archived"`
	Links      int64 `json:"links"`
	ErrCount   int64 `json:"errCount"`
}

type FileError struct {
	Path string `json:"path"`
	Msg  string `json:"msg"`
}

// syncer deixa a pasta de destino igual à de origem. Nada é apagado do
// destino: o que seria substituído ou removido vai para verDir.
type syncer struct {
	ctx      context.Context
	stop     context.CancelCauseFunc
	base     string // pasta do programa, nunca copiada para dentro de si mesma
	baseInfo os.FileInfo
	dstRoot  string
	verDir   string
	foldCase bool // o destino não distingue maiúsculas de minúsculas

	mu     sync.Mutex
	dry    bool // só conta o que há para fazer
	need   int64
	st     Stats
	phase  string
	cur    string
	errs   []FileError
	allErr []FileError
}

func nameKey(s string) string { return strings.ToLower(norm.NFC.String(s)) }

func explain(err error) string {
	switch {
	case isInUse(err):
		return "arquivo em uso por outro programa"
	case errors.Is(err, fs.ErrPermission):
		return "sem permissão para acessar"
	case isTooBig(err):
		return "arquivo grande demais para o formato do disco (FAT32 aceita até 4 GB; use exFAT ou NTFS)"
	case errors.Is(err, fs.ErrNotExist):
		return "não encontrado"
	}
	return err.Error()
}

func (s *syncer) fail(path string, err error) {
	if s.ctx.Err() != nil {
		return
	}
	if isDiskFull(err) {
		s.stop(errors.New("o disco de destino ficou sem espaço"))
		return
	}
	if _, e := os.Stat(s.dstRoot); e != nil {
		s.stop(errors.New("o disco de destino foi desconectado"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dry {
		return // a segunda passada encontra o mesmo erro e o registra
	}
	fe := FileError{path, explain(err)}
	s.st.ErrCount++
	s.allErr = append(s.allErr, fe)
	if len(s.errs) < 200 {
		s.errs = append(s.errs, fe)
	}
}

func (s *syncer) add(f func(*Stats)) { s.mu.Lock(); f(&s.st); s.mu.Unlock() }

// resolve decide como tratar uma entrada: arquivo, pasta ou atalho (ignorado).
func resolve(path string, e fs.DirEntry) (info os.FileInfo, link bool, err error) {
	info, err = e.Info()
	if err != nil {
		return nil, false, err
	}
	m := info.Mode()
	if m.IsRegular() || (m.IsDir() && m&(fs.ModeSymlink|fs.ModeIrregular) == 0) {
		return info, false, nil
	}
	if m&fs.ModeIrregular != 0 {
		// No Windows: junções são links; arquivos do OneDrive não são.
		if _, e := os.Readlink(path); e == nil {
			return nil, true, nil
		}
		info, err = os.Stat(path)
		if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return info, false, nil
		}
		return nil, err == nil, err
	}
	return nil, true, nil
}

// isBase diz se p é a pasta do programa. Confere pelo caminho e também pela
// identidade em disco, porque no Windows a identidade lida na listagem da
// pasta pode não bater com a do Stat.
func (s *syncer) isBase(p string) bool {
	if nameKey(filepath.Clean(p)) == nameKey(filepath.Clean(s.base)) {
		return true
	}
	fi, err := os.Stat(p)
	return err == nil && os.SameFile(fi, s.baseInfo)
}

// probeCase verifica se o destino trata "A" e "a" como o mesmo nome.
func probeCase(dir string) bool {
	p := filepath.Join(dir, "teste-caixa"+tmpSuffix)
	if os.WriteFile(p, nil, 0o644) != nil {
		return true
	}
	defer os.Remove(p)
	_, err := os.Lstat(filepath.Join(dir, "TESTE-CAIXA"+tmpSuffix))
	return err == nil
}

func (s *syncer) syncDir(src, rel string) {
	if s.ctx.Err() != nil {
		return
	}
	if strings.Count(rel, string(filepath.Separator)) > maxDepth {
		s.fail(src, errors.New("pastas demais, uma dentro da outra"))
		return
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		// Sem a lista completa não dá para saber o que foi apagado: não mexe em nada.
		s.fail(src, err)
		return
	}
	dst := filepath.Join(s.dstRoot, rel)
	replaced := false
	if di, err := os.Lstat(dst); err == nil && !di.IsDir() {
		if !s.archive(rel) {
			return
		}
		replaced = true
	}
	if !s.dry {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			s.fail(dst, err)
			return
		}
	}

	keep := make(map[string]bool, len(entries))
	for _, e := range entries {
		keep[nameKey(e.Name())] = true
	}
	old, err := os.ReadDir(dst)
	if err != nil && !replaced && !errors.Is(err, fs.ErrNotExist) {
		s.fail(dst, err)
		return
	}
	for _, d := range old {
		if s.ctx.Err() != nil {
			return
		}
		if strings.HasSuffix(d.Name(), tmpSuffix) {
			if !s.dry {
				os.Remove(filepath.Join(dst, d.Name())) // sobra de uma cópia interrompida
			}
			continue
		}
		if !keep[nameKey(d.Name())] {
			s.archive(filepath.Join(rel, d.Name()))
		}
	}

	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if s.ctx.Err() != nil {
			return
		}
		name := e.Name()
		if ignored[strings.ToLower(name)] || strings.HasSuffix(name, tmpSuffix) {
			continue
		}
		p := filepath.Join(src, name)
		info, link, err := resolve(p, e)
		if err != nil {
			s.fail(p, err)
			continue
		}
		if link {
			s.add(func(t *Stats) { t.Links++ })
			continue
		}
		if s.foldCase {
			if seen[nameKey(name)] {
				s.fail(p, errors.New("há outro arquivo com o mesmo nome, mudando só maiúsculas/minúsculas, e o disco não aceita os dois"))
				continue
			}
			seen[nameKey(name)] = true
		}
		if info.IsDir() {
			if s.isBase(p) {
				continue
			}
			s.syncDir(p, filepath.Join(rel, name))
		} else {
			s.syncFile(p, filepath.Join(rel, name), info)
		}
	}
}

// archive move um item do destino para a pasta de versões anteriores.
func (s *syncer) archive(rel string) bool {
	s.add(func(t *Stats) { t.Archived++ })
	if s.dry {
		return true
	}
	to := filepath.Join(s.verDir, rel)
	err := os.MkdirAll(filepath.Dir(to), 0o755)
	if err == nil {
		if _, e := os.Lstat(to); e == nil {
			err = fmt.Errorf("já existe uma versão guardada em %s", to)
		} else {
			err = os.Rename(filepath.Join(s.dstRoot, rel), to)
		}
	}
	if err != nil {
		s.add(func(t *Stats) { t.Archived-- })
		s.fail(filepath.Join(s.dstRoot, rel), err)
		return false
	}
	return true
}

func (s *syncer) syncFile(src, rel string, info os.FileInfo) {
	dst := filepath.Join(s.dstRoot, rel)
	di, err := os.Lstat(dst)
	exists := err == nil
	sameSize := exists && di.Mode().IsRegular() && di.Size() == info.Size()
	if sameSize {
		d := di.ModTime().Sub(info.ModTime())
		if d < 0 {
			d = -d
		}
		if d <= 2*time.Second { // FAT guarda a hora com precisão de 2 s
			s.add(func(t *Stats) { t.Same++ })
			return
		}
	}
	if s.dry {
		s.mu.Lock()
		s.st.TotalFiles++
		s.st.TotalBytes += info.Size()
		if !sameSize {
			s.need += info.Size()
		}
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	s.cur = src
	start := s.st.Bytes
	s.mu.Unlock()
	defer s.add(func(t *Stats) { t.Files++; t.Bytes = start + info.Size() })

	if sameSize {
		// Só a data mudou? Então não há por que copiar de novo.
		if eq, err := s.sameContent(src, dst); err == nil && eq {
			os.Chtimes(dst, info.ModTime(), info.ModTime())
			s.add(func(t *Stats) { t.Same++ })
			return
		}
		s.add(func(t *Stats) { t.Bytes = start })
	}

	// Copia para um nome provisório; o arquivo bom só é trocado no final.
	tmp := dst + tmpSuffix
	if err := s.copyFile(src, tmp, info); err != nil {
		os.Remove(tmp)
		s.fail(src, err)
		return
	}
	if exists && !s.archive(rel) {
		os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		s.fail(src, err)
		return
	}
	s.add(func(t *Stats) { t.Copied++ })
}

func (s *syncer) copyFile(src, tmp string, info os.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	n, err := s.pump(out, in)
	if err == nil && n != info.Size() {
		err = errors.New("o arquivo mudou durante a cópia; rode o backup de novo")
	}
	if err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Chtimes(tmp, info.ModTime(), info.ModTime())
}

func (s *syncer) pump(w io.Writer, r io.Reader) (int64, error) {
	buf := make([]byte, 1<<20)
	var total int64
	for {
		if s.ctx.Err() != nil {
			return total, s.ctx.Err()
		}
		n, err := r.Read(buf)
		if n > 0 {
			if _, e := w.Write(buf[:n]); e != nil {
				return total, e
			}
			total += int64(n)
			s.add(func(t *Stats) { t.Bytes += int64(n) })
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

func (s *syncer) sameContent(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	ba, bb := make([]byte, 1<<20), make([]byte, 1<<20)
	for {
		if s.ctx.Err() != nil {
			return false, s.ctx.Err()
		}
		na, ea := io.ReadFull(fa, ba)
		nb, eb := io.ReadFull(fb, bb)
		if !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		s.add(func(t *Stats) { t.Bytes += int64(na) })
		endA := ea == io.EOF || ea == io.ErrUnexpectedEOF
		endB := eb == io.EOF || eb == io.ErrUnexpectedEOF
		if endA && endB {
			return true, nil
		}
		if ea != nil || eb != nil {
			return false, errors.Join(ea, eb)
		}
	}
}

type pair struct{ src, rel string }

// run faz duas passadas: a primeira conta e confere o espaço, a segunda copia.
func (s *syncer) run(items []pair) error {
	if err := os.MkdirAll(s.dstRoot, 0o755); err != nil {
		return err
	}
	bi, err := os.Stat(s.base)
	if err != nil {
		return err
	}
	s.baseInfo = bi
	s.foldCase = probeCase(s.dstRoot)
	for _, dry := range []bool{true, false} {
		s.mu.Lock()
		s.dry = dry
		s.phase = "copiando"
		if dry {
			s.phase = "analisando"
		}
		s.st = Stats{TotalFiles: s.st.TotalFiles, TotalBytes: s.st.TotalBytes}
		s.mu.Unlock()
		for _, it := range items {
			if fi, err := os.Stat(it.src); err != nil {
				s.fail(it.src, err)
				continue
			} else if !fi.IsDir() {
				s.fail(it.src, errors.New("não é uma pasta"))
				continue
			}
			s.syncDir(it.src, it.rel)
		}
		if s.ctx.Err() != nil {
			return context.Cause(s.ctx)
		}
		if dry {
			if free, _, ok := freeSpace(s.dstRoot); ok && uint64(s.need) > free {
				return fmt.Errorf("não há espaço suficiente: são necessários %s e há %s livres. Nada foi alterado", human(uint64(s.need)), human(free))
			}
		}
	}
	return nil
}

func human(n uint64) string {
	f, u := float64(n), []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for f >= 1024 && i < len(u)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return strings.Replace(fmt.Sprintf("%.1f %s", f, u[i]), ".", ",", 1)
}
