// Torneo Tuttigiorni - versione senza internet.
// Un solo programma: mostra la pagina del torneo sulla rete locale
// e salva i risultati in un file accanto al programma.
package main

import (
	"bufio"
	"crypto/rand"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed static
var staticFS embed.FS

const dataFileName = "torneo-dati.json"

type state struct {
	Ver     int64                     `json:"ver"`
	Results map[string]map[string]any `json:"results"`
	Sub     string                    `json:"sub"`
	Pin     string                    `json:"pin"`
}

var (
	mu       sync.Mutex
	st       state
	dataPath string
)

var validMatch = func() map[string]bool {
	m := map[string]bool{"sf1": true, "sf2": true, "f12": true, "f34": true, "t1": true, "t2": true, "t3": true}
	for i := 1; i <= 21; i++ {
		m[fmt.Sprintf("g%02d", i)] = true
	}
	return m
}()

var validTeam = map[string]bool{"P1": true, "P2": true, "VI": true, "TE": true, "AS": true, "QU": true, "LA": true}

func main() {
	exe, err := os.Executable()
	if err != nil {
		fail("Impossibile trovare la cartella del programma: %v", err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dataPath = filepath.Join(filepath.Dir(exe), dataFileName)
	load()

	sub, _ := fs.Sub(staticFS, "static")
	mux := http.NewServeMux()
	mux.Handle("/", noCache(http.FileServer(http.FS(sub))))
	mux.HandleFunc("/api/state", handleState)
	mux.HandleFunc("/api/result", handleResult)
	mux.HandleFunc("/api/info", handleInfo)

	var ln net.Listener
	port := 0
	for p := 8080; p <= 8090; p++ {
		if l, err := net.Listen("tcp", fmt.Sprintf(":%d", p)); err == nil {
			ln, port = l, p
			break
		}
	}
	if ln == nil {
		fail("Le porte da 8080 a 8090 sono occupate. Chiudi altri programmi e riprova.")
	}

	ips := lanIPs()
	line := strings.Repeat("=", 62)
	fmt.Println(line)
	fmt.Println("  TORNEO TUTTIGIORNI - Pulcini   (versione senza internet)")
	fmt.Println(line)
	fmt.Println()
	fmt.Printf("  PIN ORGANIZZATORE:  %s\n", st.Pin)
	fmt.Println("  (serve per inserire o correggere i risultati)")
	fmt.Println()
	fmt.Println("  Su QUESTO computer:")
	fmt.Printf("     http://localhost:%d\n", port)
	fmt.Println()
	if len(ips) == 0 {
		fmt.Println("  Nessuna rete trovata: attiva l'hotspot o collegati al router,")
		fmt.Println("  poi chiudi e riapri questo programma per vedere l'indirizzo")
		fmt.Println("  da scrivere sul telefono.")
	} else {
		fmt.Println("  Sul TELEFONO (collegato allo stesso Wi-Fi) scrivi nel browser:")
		for _, ip := range ips {
			fmt.Printf("     http://%s:%d\n", ip, port)
		}
	}
	fmt.Println()
	fmt.Println("  Schermata per la TV: premi il pulsante giallo \"Modalita TV\".")
	fmt.Printf("  Risultati salvati in: %s\n", dataPath)
	fmt.Println()
	fmt.Println("  NON chiudere questa finestra durante il torneo.")
	fmt.Println(line)

	go func() {
		time.Sleep(700 * time.Millisecond)
		openBrowser(fmt.Sprintf("http://localhost:%d/", port))
	}()

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.Serve(ln); err != nil {
		fail("Il server si e' fermato: %v", err)
	}
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func load() {
	st = state{Results: map[string]map[string]any{}}
	b, err := os.ReadFile(dataPath)
	if err == nil {
		if err := json.Unmarshal(b, &st); err != nil {
			// File rovinato: lo mettiamo da parte e ripartiamo puliti.
			bak := dataPath + ".rovinato-" + time.Now().Format("150405")
			_ = os.Rename(dataPath, bak)
			fmt.Printf("ATTENZIONE: il file dei risultati era illeggibile, spostato in %s\n", bak)
			st = state{Results: map[string]map[string]any{}}
		}
	}
	if st.Results == nil {
		st.Results = map[string]map[string]any{}
	}
	if st.Pin == "" {
		n, _ := rand.Int(rand.Reader, big.NewInt(9000))
		st.Pin = fmt.Sprintf("%04d", n.Int64()+1000)
	}
	st.Ver = time.Now().UnixMilli()
	if err := save(); err != nil {
		fail("Non riesco a scrivere il file dei risultati (%s): %v\nSposta il programma in una cartella dove puoi scrivere, ad esempio Documenti o Desktop.", dataPath, err)
	}
}

// save scrive su un file temporaneo e poi lo rinomina: se il computer
// si spegne a meta', il file precedente resta intatto.
func save() error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := dataPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dataPath)
}

func handleState(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	out := map[string]any{"ver": st.Ver, "results": st.Results, "sub": st.Sub}
	b, _ := json.Marshal(out)
	mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func checkPost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "metodo non permesso", http.StatusMethodNotAllowed)
		return false
	}
	mu.Lock()
	pin := st.Pin
	mu.Unlock()
	if strings.TrimSpace(r.Header.Get("X-Pin")) != pin {
		http.Error(w, "pin", http.StatusForbidden)
		return false
	}
	return true
}

func intField(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok || f != float64(int(f)) || f < 0 || f > 99 {
		return 0, false
	}
	return int(f), true
}

func handleResult(w http.ResponseWriter, r *http.Request) {
	if !checkPost(w, r) {
		return
	}
	var req struct {
		ID   string         `json:"id"`
		Data map[string]any `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || !validMatch[req.ID] {
		http.Error(w, "richiesta non valida", http.StatusBadRequest)
		return
	}
	var clean map[string]any
	if req.Data != nil {
		clean = map[string]any{"at": time.Now().UnixMilli()}
		for _, k := range []string{"h", "a", "ph", "pa"} {
			if n, ok := intField(req.Data[k]); ok {
				clean[k] = n
			}
		}
		for _, k := range []string{"th", "ta"} {
			if s, ok := req.Data[k].(string); ok && validTeam[s] {
				clean[k] = s
			}
		}
		if f, ok := req.Data["fin"].(bool); ok {
			clean["fin"] = f
		}
		for _, k := range []string{"kh", "ka"} {
			if arr, ok := req.Data[k].([]any); ok {
				ks := []int{}
				for _, v := range arr {
					if f, ok := v.(float64); ok && (f == 0 || f == 1) && len(ks) < 40 {
						ks = append(ks, int(f))
					}
				}
				clean[k] = ks
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	old, had := st.Results[req.ID]
	if clean == nil {
		delete(st.Results, req.ID)
	} else {
		st.Results[req.ID] = clean
	}
	st.Ver++
	if err := save(); err != nil {
		if had {
			st.Results[req.ID] = old
		} else {
			delete(st.Results, req.ID)
		}
		http.Error(w, "salvataggio non riuscito", http.StatusInternalServerError)
		return
	}
	logLine(req.ID, clean)
	w.WriteHeader(http.StatusNoContent)
}

func handleInfo(w http.ResponseWriter, r *http.Request) {
	if !checkPost(w, r) {
		return
	}
	var req struct {
		Sub string `json:"sub"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "richiesta non valida", http.StatusBadRequest)
		return
	}
	s := strings.TrimSpace(req.Sub)
	if len([]rune(s)) > 120 {
		s = string([]rune(s)[:120])
	}
	mu.Lock()
	defer mu.Unlock()
	old := st.Sub
	st.Sub = s
	st.Ver++
	if err := save(); err != nil {
		st.Sub = old
		http.Error(w, "salvataggio non riuscito", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func logLine(id string, d map[string]any) {
	t := time.Now().Format("15:04:05")
	if d == nil {
		fmt.Printf("  [%s] Partita %s: risultato cancellato\n", t, id)
		return
	}
	if h, ok := d["h"]; ok {
		stato := "FINE PARTITA"
		if f, ok := d["fin"].(bool); ok && !f {
			stato = "in corso"
		}
		fmt.Printf("  [%s] Partita %s: %v - %v (%s)\n", t, id, h, d["a"], stato)
		return
	}
	fmt.Printf("  [%s] Partita %s: squadre aggiornate\n", t, id)
}

func lanIPs() []string {
	var out []string
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipn.IP.To4()
			if ip == nil || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, ip.String())
		}
	}
	sort.Strings(out)
	return out
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func fail(format string, a ...any) {
	fmt.Println()
	fmt.Printf("ERRORE: "+format+"\n", a...)
	fmt.Println()
	fmt.Println("Premi Invio per chiudere.")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	os.Exit(1)
}
