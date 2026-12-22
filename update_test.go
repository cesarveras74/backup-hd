package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersaoIgualNoScript(t *testing.T) {
	b, err := os.ReadFile("script/Backup.bat")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `set "VERSAO=`+version+`"`) {
		t.Fatalf("Backup.bat e VERSAO (%s) têm versões diferentes", version)
	}
	if _, ok := parseVersion(version); !ok {
		t.Fatal("VERSAO inválida")
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.10.0", "1.9.9", true}, {"1.1.0", "1.1.0", false}, {"1.0.9", "1.1.0", false}, {"x", "1.0.0", false}} {
		if newer(c.a, c.b) != c.want {
			t.Errorf("newer(%s, %s)", c.a, c.b)
		}
	}
}

func TestAtualizar(t *testing.T) {
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte("novo")))
	body := "novo"
	mux := http.NewServeMux()
	mux.HandleFunc("/latest/download/versao.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "2.0.0\r\n%s  App\r\n", sum)
	})
	mux.HandleFunc("/download/v2.0.0/App", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	exe := filepath.Join(t.TempDir(), "App")
	os.WriteFile(exe, []byte("velho"), 0o755)
	is := func(p, want string) {
		t.Helper()
		if b, _ := os.ReadFile(p); string(b) != want {
			t.Fatalf("%s = %q", p, b)
		}
	}
	u := &updater{srv.URL, exe, "App", "1.0.0"}
	body = "corrompido"
	if _, err := u.apply(); err == nil {
		t.Fatal("aceitou arquivo corrompido")
	}
	is(exe, "velho")
	body = "novo"
	if v, err := u.apply(); err != nil || v != "2.0.0" {
		t.Fatal(v, err)
	}
	is(exe, "novo")
	is(exe+oldSuffix, "velho")
	u.current = "2.0.0"
	if v, _, err := u.check(); v != "" || err != nil {
		t.Fatal(v, err)
	}
}
