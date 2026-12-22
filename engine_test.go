package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

type env struct {
	t              *testing.T
	src, base, cur string
	n              int
}

func newEnv(t *testing.T) *env {
	d := t.TempDir()
	e := &env{t: t, src: filepath.Join(d, "src"), base: filepath.Join(d, "hd")}
	e.cur = filepath.Join(e.base, "Atual")
	os.MkdirAll(e.src, 0o755)
	os.MkdirAll(e.base, 0o755)
	return e
}
func (e *env) put(p, c string) {
	e.t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
		e.t.Fatal(err)
	}
}
func (e *env) want(p, c string) {
	e.t.Helper()
	b, err := os.ReadFile(p)
	if err != nil || string(b) != c {
		e.t.Fatalf("%s = %q (%v), queria %q", p, b, err, c)
	}
}
func (e *env) gone(p string) {
	e.t.Helper()
	if _, err := os.Lstat(p); err == nil {
		e.t.Fatalf("%s não deveria existir", p)
	}
}
func (e *env) run() (*syncer, string) {
	e.t.Helper()
	e.n++
	v := filepath.Join(e.base, "v", string(rune('0'+e.n)))
	s := &syncer{base: e.base, dstRoot: e.cur, verDir: v}
	s.ctx, s.stop = context.WithCancelCause(context.Background())
	if err := s.run([]pair{{e.src, "s"}}); err != nil {
		e.t.Fatal(err)
	}
	return s, v
}

func TestCiclo(t *testing.T) {
	e := newEnv(t)
	f := func(n string) string { return filepath.Join(e.src, n) }
	c := func(n string) string { return filepath.Join(e.cur, "s", n) }
	e.put(f("a.txt"), "um")
	e.put(f("sub/ação.txt"), "dois")
	e.put(f("tipo"), "arquivo")
	e.put(f("pasta/x"), "x")
	e.put(f("vazio"), "")
	s, _ := e.run()
	if s.st.Copied != 5 || s.st.ErrCount != 0 || s.st.Bytes != s.st.TotalBytes {
		t.Fatalf("%+v", s.st)
	}
	e.want(c("sub/ação.txt"), "dois")
	if s, _ = e.run(); s.st.Copied != 0 || s.st.Same != 5 || s.st.Archived != 0 {
		t.Fatalf("segunda vez: %+v", s.st)
	}
	// só a data muda: não recopia
	later := time.Now().Add(time.Hour)
	os.Chtimes(f("a.txt"), later, later)
	if s, _ = e.run(); s.st.Copied != 0 || s.st.Archived != 0 {
		t.Fatalf("data: %+v", s.st)
	}
	// altera mantendo o tamanho, apaga, troca arquivo por pasta e pasta por arquivo
	e.put(f("a.txt"), "UM")
	os.RemoveAll(f("sub"))
	os.Remove(f("tipo"))
	e.put(f("tipo/dentro"), "d")
	os.RemoveAll(f("pasta"))
	e.put(f("pasta"), "agora arquivo")
	e.put(c("lixo"+tmpSuffix), "resto")
	s, v := e.run()
	if s.st.ErrCount != 0 || s.st.Archived != 4 || s.st.Files != s.st.TotalFiles {
		t.Fatalf("%+v %v", s.st, s.errs)
	}
	e.want(c("a.txt"), "UM")
	e.want(filepath.Join(v, "s/a.txt"), "um")
	e.want(filepath.Join(v, "s/sub/ação.txt"), "dois")
	e.want(filepath.Join(v, "s/tipo"), "arquivo")
	e.want(filepath.Join(v, "s/pasta/x"), "x")
	e.want(c("tipo/dentro"), "d")
	e.want(c("pasta"), "agora arquivo")
	e.gone(c("sub"))
	e.gone(c("lixo" + tmpSuffix))
	// origem sumiu: a cópia fica intacta
	os.RemoveAll(e.src)
	if s, _ = e.run(); s.st.ErrCount != 1 || s.st.Archived != 0 {
		t.Fatalf("%+v", s.st)
	}
	e.want(c("a.txt"), "UM")
}

func TestBaseDentroDaOrigem(t *testing.T) {
	e := newEnv(t)
	e.src = filepath.Dir(e.base) // a origem contém o próprio HD
	e.put(filepath.Join(e.src, "a"), "1")
	for range 2 {
		if s, _ := e.run(); s.st.Copied+s.st.Same != 1 || s.st.ErrCount != 0 {
			t.Fatalf("%+v", s.st)
		}
		e.gone(filepath.Join(e.cur, "s", "hd"))
	}
}

func TestLinks(t *testing.T) {
	e := newEnv(t)
	e.put(filepath.Join(e.src, "a"), "1")
	if err := os.Symlink(e.src, filepath.Join(e.src, "laco")); err != nil {
		t.Skip(err)
	}
	s, _ := e.run()
	if s.st.Copied != 1 || s.st.Links != 1 {
		t.Fatalf("%+v", s.st)
	}
}

func TestJuncaoNoWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("só no Windows")
	}
	e := newEnv(t)
	e.put(filepath.Join(e.src, "a"), "1")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(e.src, "laco"), e.src).CombinedOutput(); err != nil {
		t.Skip(string(out))
	}
	if s, _ := e.run(); s.st.Copied != 1 || s.st.Links != 1 || s.st.ErrCount != 0 {
		t.Fatalf("%+v", s.st)
	}
}

func TestCancelar(t *testing.T) {
	e := newEnv(t)
	e.put(filepath.Join(e.src, "a"), "1")
	s := &syncer{base: e.base, dstRoot: e.cur, verDir: e.base + "/v"}
	s.ctx, s.stop = context.WithCancelCause(context.Background())
	s.stop(errCancelled)
	if err := s.run([]pair{{e.src, "s"}}); !errors.Is(err, errCancelled) {
		t.Fatal(err)
	}
	e.gone(filepath.Join(e.cur, "s", "a"))
}
