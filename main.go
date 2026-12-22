// Backup no HD: programa portátil que roda direto do disco externo.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed ui.html
var page []byte

const (
	dirBackups  = "Backups"
	dirCurrent  = "Atual"
	dirVersions = "Versoes anteriores"
	dirData     = "dados"
)

type LastRun struct {
	When     time.Time `json:"when"`
	Status   string    `json:"status"` // ok, avisos, cancelado, erro
	Msg      string    `json:"msg"`
	Copied   int64     `json:"copied"`
	Archived int64     `json:"archived"`
	Errors   int64     `json:"errors"`
}

type Machine struct {
	Sources []string `json:"sources"`
	Last    *LastRun `json:"last,omitempty"`
}

type Config struct {
	Machines map[string]*Machine `json:"machines"`
}

type Job struct {
	Kind    string
	Running bool
	Status  string
	Msg     string
	Folder  string
	Start   time.Time
	End     time.Time
	s       *syncer
}

type App struct {
	base, machine, token, home string

	mu       sync.Mutex
	cfg      Config
	job      *Job
	lastPing atomic.Int64 // batidas do relógio sem notícia da página
	quit     chan struct{}
	upd      *updater
	updMu    sync.Mutex
	updated  bool // já trocado; vale na próxima abertura
	quitOnce sync.Once
}

func (a *App) me() *Machine {
	m := a.cfg.Machines[a.machine]
	if m == nil {
		m = &Machine{}
		a.cfg.Machines[a.machine] = m
	}
	return m
}

func (a *App) cfgPath() string { return filepath.Join(a.base, dirData, "config.json") }

func (a *App) load() error {
	a.cfg.Machines = map[string]*Machine{}
	b, err := os.ReadFile(a.cfgPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &a.cfg); err != nil {
		// Guarda o arquivo ruim e recomeça: os backups não dependem dele.
		os.Rename(a.cfgPath(), a.cfgPath()+".danificado")
		a.cfg = Config{}
	}
	if a.cfg.Machines == nil {
		a.cfg.Machines = map[string]*Machine{}
	}
	return nil
}

func (a *App) save() error {
	b, _ := json.MarshalIndent(a.cfg, "", "  ")
	tmp := a.cfgPath() + ".novo"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, a.cfgPath())
}

func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	return strings.Trim(s, " .")
}

func machineName() string {
	h, _ := os.Hostname()
	if runtime.GOOS == "darwin" {
		// O hostname do Mac muda conforme a rede; este nome é fixo.
		if b, err := exec.Command("scutil", "--get", "LocalHostName").Output(); err == nil {
			h = strings.TrimSpace(string(b))
		}
	}
	u := ""
	if cu, err := user.Current(); err == nil {
		u = cu.Username
		if i := strings.LastIndexAny(u, `\/`); i >= 0 {
			u = u[i+1:]
		}
	}
	n := clean(strings.TrimSuffix(h, ".local") + " - " + u)
	if n == "" || n == "-" {
		n = "Computador"
	}
	return n
}

// relFor transforma C:\Users\Ana\Fotos em C/Users/Ana/Fotos.
func relFor(p string) string {
	vol := filepath.VolumeName(p)
	var parts []string
	for _, x := range strings.FieldsFunc(vol, func(r rune) bool { return r == '\\' || r == '/' }) {
		if c := clean(x); c != "" {
			parts = append(parts, strings.TrimRight(c, "_"))
		}
	}
	rest := strings.Trim(p[len(vol):], `/\`)
	if vol == "" {
		rest = strings.Trim(p, "/")
	}
	return filepath.Join(append(parts, rest)...)
}

func within(child, parent string) bool {
	if runtime.GOOS != "linux" {
		child, parent = nameKey(child), nameKey(parent)
	}
	r, err := filepath.Rel(parent, child)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

func realDir(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errors.New("caminho inválido")
	}
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	fi, err := os.Stat(p)
	if err != nil {
		return "", errors.New("pasta não encontrada")
	}
	if !fi.IsDir() {
		return "", errors.New("isso não é uma pasta")
	}
	return p, nil
}

func (a *App) suggestions() []string {
	roots := []string{a.home}
	if m, _ := filepath.Glob(filepath.Join(a.home, "OneDrive*")); m != nil {
		roots = append(roots, m...)
	}
	names := []string{"Desktop", "Área de Trabalho", "Documents", "Documentos", "Pictures", "Imagens", "Downloads", "Videos", "Vídeos", "Movies", "Music", "Música", "Músicas"}
	var out []string
	var infos []os.FileInfo
next:
	for _, r := range roots {
		for _, n := range names {
			p, err := realDir(filepath.Join(r, n))
			if err != nil {
				continue
			}
			fi, err := os.Stat(p)
			if err != nil {
				continue
			}
			dup := false
			for _, o := range infos {
				dup = dup || os.SameFile(o, fi)
			}
			if !dup {
				infos = append(infos, fi)
				out = append(out, p)
			}
			if len(out) >= 14 {
				break next
			}
		}
	}
	return out
}

func (a *App) addSource(p string) error {
	p, err := realDir(p)
	if err != nil {
		return err
	}
	if within(p, a.base) {
		return errors.New("essa pasta faz parte do próprio backup")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	m := a.me()
	var kept []string
	for _, s := range m.Sources {
		if within(p, s) {
			return fmt.Errorf("essa pasta já está incluída em %s", s)
		}
		if !within(s, p) {
			kept = append(kept, s)
		}
	}
	m.Sources = append(kept, p)
	return a.save()
}

func (a *App) removeSource(p string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	m := a.me()
	var kept []string
	for _, s := range m.Sources {
		if s != p {
			kept = append(kept, s)
		}
	}
	m.Sources = kept
	return a.save()
}

// start dispara um trabalho em segundo plano; só um por vez.
func (a *App) start(kind string, s *syncer, items []pair, folder string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.job != nil && a.job.Running {
		return errors.New("já há uma cópia em andamento")
	}
	s.base = a.base
	s.ctx, s.stop = context.WithCancelCause(context.Background())
	j := &Job{Kind: kind, Running: true, Folder: folder, Start: time.Now(), s: s}
	a.job = j
	go func() {
		err := s.run(items)
		a.finish(j, err)
	}()
	return nil
}

var errCancelled = errors.New("interrompido por você")

func (a *App) finish(j *Job, err error) {
	j.s.mu.Lock()
	st := j.s.st
	if j.s.dry {
		st = Stats{}
	}
	all := j.s.allErr
	j.s.mu.Unlock()
	status, msg := "ok", ""
	switch {
	case errors.Is(err, errCancelled):
		status, msg = "cancelado", "O que já foi copiado está salvo. Na próxima vez, a cópia continua de onde parou."
		if j.Kind == "restaurar" {
			msg = "Os arquivos já restaurados continuam na pasta de destino."
		}
	case err != nil:
		status, msg = "erro", explain(err)
	case st.ErrCount > 0:
		status = "avisos"
	}
	logErr := a.writeLog(j, st, status, msg, all)

	a.mu.Lock()
	defer a.mu.Unlock()
	if j.Kind == "backup" {
		a.me().Last = &LastRun{time.Now(), status, msg, st.Copied, st.Archived, st.ErrCount}
		if e := a.save(); e != nil {
			logErr = e
		}
	}
	if logErr != nil && status == "ok" {
		status, msg = "avisos", "Não foi possível gravar o registro no HD: "+explain(logErr)
	}
	j.Status, j.Msg, j.End, j.Running = status, msg, time.Now(), false
	fmt.Printf("%s  %s: %s %s\n", time.Now().Format("15:04"), j.Kind, status, msg)
}

func (a *App) writeLog(j *Job, st Stats, status, msg string, errs []FileError) error {
	dir := filepath.Join(a.base, dirData, "registros")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var b strings.Builder
	nl := "\r\n"
	fmt.Fprintf(&b, "%s - %s%s", j.Kind, a.machine, nl)
	fmt.Fprintf(&b, "Início: %s%sFim: %s%s", j.Start.Format("02/01/2006 15:04:05"), nl, time.Now().Format("02/01/2006 15:04:05"), nl)
	fmt.Fprintf(&b, "Resultado: %s %s%s", status, msg, nl)
	fmt.Fprintf(&b, "Copiados: %d | Sem mudança: %d | Movidos para versões anteriores: %d | Atalhos ignorados: %d | Falhas: %d%s", st.Copied, st.Same, st.Archived, st.Links, st.ErrCount, nl)
	for _, e := range errs {
		fmt.Fprintf(&b, "FALHA: %s: %s%s", e.Path, e.Msg, nl)
	}
	return os.WriteFile(filepath.Join(dir, j.Start.Format("2006-01-02 15h04m05")+" "+j.Kind+".txt"), []byte(b.String()), 0o644)
}

func (a *App) backup() error {
	a.mu.Lock()
	src := append([]string(nil), a.me().Sources...)
	a.mu.Unlock()
	if len(src) == 0 {
		return errors.New("escolha ao menos uma pasta")
	}
	root := filepath.Join(a.base, dirBackups, a.machine)
	var items []pair
	for _, p := range src {
		items = append(items, pair{p, relFor(p)})
	}
	return a.start("backup", &syncer{
		dstRoot: filepath.Join(root, dirCurrent),
		verDir:  filepath.Join(root, dirVersions, time.Now().Format("2006-01-02 15h04m05")),
	}, items, root)
}

func (a *App) restore(from, to string) error {
	from, err := realDir(from)
	if err != nil {
		return err
	}
	root := filepath.Join(a.base, dirBackups)
	if !within(from, root) || from == root {
		return errors.New("escolha uma pasta dentro do backup")
	}
	if to, err = realDir(to); err != nil {
		return err
	}
	if within(to, a.base) {
		return errors.New("escolha um destino fora da pasta do backup")
	}
	// Sempre uma pasta nova: restaurar nunca substitui nada no computador.
	out := filepath.Join(to, "Restaurado "+time.Now().Format("2006-01-02 15h04m05"))
	if _, err := os.Lstat(out); err == nil {
		return errors.New("espere um segundo e tente de novo")
	}
	return a.start("restaurar", &syncer{dstRoot: out, verDir: out + " (duplicados)"},
		[]pair{{from, filepath.Base(from)}}, out)
}

type entry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func (a *App) list(path, scope string) (any, error) {
	root := ""
	if scope == "backup" {
		root = filepath.Join(a.base, dirBackups)
		if path == "" {
			path = root
		}
	}
	dirs := []entry{}
	if path == "" {
		if d := drives(); d != nil {
			dirs = append(dirs, entry{"Minha pasta de usuário", a.home})
			for _, x := range d {
				dirs = append(dirs, entry{x, x})
			}
			return map[string]any{"path": "", "parent": nil, "dirs": dirs}, nil
		}
		path = a.home
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("caminho inválido")
	}
	path = filepath.Clean(path)
	if root != "" && !within(path, root) {
		return nil, errors.New("fora da pasta do backup")
	}
	es, err := os.ReadDir(path)
	if err != nil {
		return nil, errors.New(explain(err))
	}
	files := 0
	for _, e := range es {
		p := filepath.Join(path, e.Name())
		if strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "$") {
			continue
		}
		fi, link, err := resolve(p, e)
		if err != nil || link {
			continue
		}
		if fi.IsDir() {
			dirs = append(dirs, entry{e.Name(), p})
		} else {
			files++
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return nameKey(dirs[i].Name) < nameKey(dirs[j].Name) })
	var parent any
	if up := filepath.Dir(path); root != "" {
		if path != root {
			parent = up
		}
	} else if up != path {
		parent = up
	} else if drives() != nil {
		parent = ""
	}
	return map[string]any{"path": path, "parent": parent, "dirs": dirs, "files": files, "root": path == root}, nil
}

func (a *App) state() any {
	type src struct {
		Path string `json:"path"`
		OK   bool   `json:"ok"`
	}
	a.mu.Lock()
	m := a.me()
	paths := append([]string(nil), m.Sources...)
	last := m.Last
	var job map[string]any
	if j := a.job; j != nil {
		end := j.End
		if j.Running {
			end = time.Now()
		}
		j.s.mu.Lock()
		job = map[string]any{"kind": j.Kind, "running": j.Running, "status": j.Status, "msg": j.Msg, "folder": j.Folder,
			"seconds": end.Sub(j.Start).Seconds(), "id": j.Start.UnixNano() / 1e6, "phase": j.s.phase, "current": j.s.cur,
			"stats": j.s.st, "errors": append([]FileError{}, j.s.errs...)}
		j.s.mu.Unlock()
	}
	a.mu.Unlock()
	srcs := []src{}
	for _, p := range paths {
		fi, err := os.Stat(p)
		srcs = append(srcs, src{p, err == nil && fi.IsDir()})
	}
	sug := []string{}
	for _, p := range a.suggestions() {
		in := within(p, a.base)
		for _, s := range paths {
			in = in || within(p, s)
		}
		if !in {
			sug = append(sug, p)
		}
	}
	free, total, _ := freeSpace(a.base)
	_, bErr := os.Stat(filepath.Join(a.base, dirBackups))
	return map[string]any{"version": version, "machine": a.machine, "base": a.base, "free": free, "total": total, "sources": srcs,
		"suggestions": sug, "last": last, "job": job, "internal": sameVolume(a.base, a.home), "hasBackup": bErr == nil}
}

func (a *App) update() (string, error) {
	if !a.updMu.TryLock() {
		return "", errors.New("a atualização já está em andamento")
	}
	defer a.updMu.Unlock()
	if a.updated {
		return "", errors.New("já atualizado; encerre e abra o programa de novo")
	}
	a.mu.Lock()
	busy := a.job != nil && a.job.Running
	a.mu.Unlock()
	if busy {
		return "", errors.New("espere a cópia terminar")
	}
	v, err := a.upd.apply()
	a.updated = err == nil
	return v, err
}

func (a *App) handler(host string) http.Handler {
	okToken := func(t string) bool { return subtle.ConstantTimeCompare([]byte(t), []byte(a.token)) == 1 }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if !okToken(r.URL.Query().Get("t")) {
			http.Error(w, "Abra pelo programa de backup.", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("POST /api/{op}", func(w http.ResponseWriter, r *http.Request) {
		if !okToken(r.Header.Get("X-Token")) {
			http.Error(w, "proibido", http.StatusForbidden)
			return
		}
		var in struct{ Path, To, Scope string }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			http.Error(w, "pedido inválido", http.StatusBadRequest)
			return
		}
		a.lastPing.Store(0)
		var out any = map[string]any{}
		var err error
		switch r.PathValue("op") {
		case "state":
			out = a.state()
		case "ls":
			out, err = a.list(in.Path, in.Scope)
		case "add":
			err = a.addSource(in.Path)
		case "remove":
			err = a.removeSource(in.Path)
		case "backup":
			err = a.backup()
		case "restore":
			err = a.restore(in.Path, in.To)
		case "check":
			var v string
			v, _, err = a.upd.check()
			out = map[string]string{"new": v}
		case "update":
			var v string
			v, err = a.update()
			out = map[string]string{"new": v}
		case "cancel":
			a.mu.Lock()
			if a.job != nil && a.job.Running {
				a.job.s.stop(errCancelled)
			}
			a.mu.Unlock()
		case "open":
			p := filepath.Join(a.base, dirBackups)
			a.mu.Lock()
			if in.Scope == "job" && a.job != nil {
				p = a.job.Folder
			}
			a.mu.Unlock()
			if _, e := os.Stat(p); e != nil {
				p = a.base
			}
			err = openInSystem(p)
		case "quit":
			a.mu.Lock()
			busy := a.job != nil && a.job.Running
			a.mu.Unlock()
			if busy {
				err = errors.New("há uma cópia em andamento")
			} else {
				defer a.quitOnce.Do(func() { close(a.quit) })
			}
		default:
			err = errors.New("operação desconhecida")
		}
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			out = map[string]string{"error": explain(err)}
		}
		json.NewEncoder(w).Encode(out)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "proibido", http.StatusForbidden)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func fatal(msg string) {
	fmt.Println("\nERRO:", msg)
	fmt.Println("Pressione Enter para fechar.")
	fmt.Scanln()
	os.Exit(1)
}

// alreadyOpen reaproveita o programa se ele já estiver aberto.
func alreadyOpen(file string) (string, bool) {
	b, err := os.ReadFile(file)
	if err != nil || !strings.HasPrefix(string(b), "http://127.0.0.1:") {
		return "", false
	}
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(string(b))
	if err != nil {
		return "", false
	}
	r.Body.Close()
	return string(b), r.StatusCode == 200
}

func main() {
	exe, err := os.Executable()
	if err == nil {
		if p, e := filepath.EvalSymlinks(exe); e == nil {
			exe = p
		}
	}
	if err != nil {
		fatal(err.Error())
	}
	a := &App{base: filepath.Dir(exe), machine: machineName(), quit: make(chan struct{})}
	a.upd = &updater{releasesURL, exe, assetName(), version}
	a.home, _ = os.UserHomeDir()
	fmt.Println("BACKUP NO HD", version)
	fmt.Println("Pasta:", a.base)
	if err := os.MkdirAll(filepath.Join(a.base, dirData), 0o755); err != nil {
		fatal("não consigo gravar neste disco (" + explain(err) + "). No Mac, discos em formato NTFS são somente leitura.")
	}
	inst := filepath.Join(a.base, dirData, "aberto.txt")
	if url, ok := alreadyOpen(inst); ok {
		fmt.Println("O programa já está aberto. Mostrando a janela dele...")
		openInSystem(url)
		return
	}
	os.Remove(exe + oldSuffix) // versão anterior, depois de uma atualização
	if err := a.load(); err != nil {
		fatal(explain(err))
	}
	tok := make([]byte, 16)
	rand.Read(tok)
	a.token = hex.EncodeToString(tok)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fatal(err.Error())
	}
	host := ln.Addr().String()
	url := "http://" + host + "/?t=" + a.token
	if err := os.WriteFile(inst, []byte(url), 0o600); err != nil {
		fatal("não consigo gravar neste disco: " + explain(err))
	}
	srv := &http.Server{Handler: a.handler(host)}
	go srv.Serve(ln)

	fmt.Println("\nA tela do programa abre no navegador. Se não abrir, copie este endereço:")
	fmt.Println(url)
	fmt.Println("\nNão feche esta janela durante a cópia.")
	if os.Getenv("BACKUP_SEM_NAVEGADOR") == "" {
		openInSystem(url)
	}

	// Fecha sozinho uns 5 minutos depois que a página é fechada, para liberar o HD.
	go func() {
		for range time.Tick(5 * time.Second) {
			a.mu.Lock()
			busy := a.job != nil && a.job.Running
			a.mu.Unlock()
			if busy {
				a.lastPing.Store(0)
			} else if a.lastPing.Add(1) > 60 {
				a.quitOnce.Do(func() { close(a.quit) })
				return
			}
		}
	}()
	<-a.quit
	ctx, c := context.WithTimeout(context.Background(), 2*time.Second)
	defer c()
	srv.Shutdown(ctx)
	os.Remove(inst)
	fmt.Println("Encerrado. Já pode ejetar o HD com segurança.")
}
