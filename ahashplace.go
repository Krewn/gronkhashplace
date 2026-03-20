//https://x.com/i/grok?conversation=2034467201659343038

// aHashPlace MVP - Complete single-file version
// Lowest SHA-256 hash wins each pixel forever
// go run ahashplace.go → http://localhost:8080


package main

import (
    "bytes"
    "context"
    "crypto/sha256"
    //"encoding/hex"
    "encoding/json"
    "fmt"
    "image"
    "image/color"
    "image/png"
    "io"
    "log"
    "net/http"
    "os"
    "os/signal"
    //"strconv"
    //"strings"
    "sync"
    "syscall"
    "time"
)

const (
    width      = 421
    height     = 421
    canvasFile = "canvas.json"
    addr       = ":8080"
)

type Pixel struct {
    Hash  [32]byte `json:"hash"`
    Color string   `json:"color"` // #rrggbb
}

type Canvas struct {
    Grid  [][]Pixel
    mutex sync.RWMutex
}

var canvas *Canvas

func main() {
    var err error
    canvas, err = loadOrCreateCanvas()
    if err != nil {
        log.Fatal(err)
    }

    // Auto-save every 20 seconds
    go func() {
        ticker := time.NewTicker(20 * time.Second)
        defer ticker.Stop()
        for range ticker.C {
            if err := canvas.save(); err != nil {
                log.Printf("auto-save error: %v", err)
            }
        }
    }()

    // Graceful shutdown
    ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
    defer stop()

    mux := http.NewServeMux()
    mux.HandleFunc("/", handleIndex)
    mux.HandleFunc("/canvas.png", handlePNG)
    mux.HandleFunc("/claim", handleClaim)

    srv := &http.Server{
        Addr:    addr,
        Handler: mux,
    }

    go func() {
        log.Printf("aHashPlace MVP running at http://localhost%s", addr)
        if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
            log.Fatalf("server error: %v", err)
        }
    }()

    <-ctx.Done()
    log.Println("shutting down...")
    shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()
    if err := srv.Shutdown(shutdownCtx); err != nil {
        log.Printf("shutdown error: %v", err)
    }
    if err := canvas.save(); err != nil {
        log.Printf("final save error: %v", err)
    }
    log.Println("goodbye")
}

func loadOrCreateCanvas() (*Canvas, error) {
    c := &Canvas{
        Grid: make([][]Pixel, height),
    }
    for y := range c.Grid {
        c.Grid[y] = make([]Pixel, width)
    }

    data, err := os.ReadFile(canvasFile)
    if err == nil {
        var loaded [][]Pixel
        if jsonErr := json.Unmarshal(data, &loaded); jsonErr == nil && len(loaded) == height && len(loaded[0]) == width {
            c.Grid = loaded
            log.Printf("Loaded existing canvas from %s", canvasFile)
        }
    }
    return c, nil
}

func (c *Canvas) save() error {
    c.mutex.RLock()
    data, err := json.MarshalIndent(c.Grid, "", "  ")
    c.mutex.RUnlock()
    if err != nil {
        return err
    }
    return os.WriteFile(canvasFile, data, 0644)
}

func (c *Canvas) claim(x, y int, col, proof string) bool {
    if x < 0 || x >= width || y < 0 || y >= height {
        return false
    }
    if len(col) != 7 || col[0] != '#' {
        return false
    }
    if proof == "" {
        return false
    }

    hash := sha256.Sum256([]byte(proof))

    c.mutex.Lock()
    defer c.mutex.Unlock()

    current := c.Grid[y][x]
    if current.Hash == [32]byte{} || bytes.Compare(hash[:], current.Hash[:]) < 0 {
        c.Grid[y][x] = Pixel{Hash: hash, Color: col}
        return true
    }
    return false
}

func (c *Canvas) renderPNG(w io.Writer) error {
    c.mutex.RLock()
    defer c.mutex.RUnlock()

    img := image.NewRGBA(image.Rect(0, 0, width, height))
    for y := 0; y < height; y++ {
        for x := 0; x < width; x++ {
            p := c.Grid[y][x]
            var r, g, b uint8
            if p.Color == "" {
                r, g, b = 0, 0, 0 // black for unclaimed
            } else {
                fmt.Sscanf(p.Color[1:], "%02x%02x%02x", &r, &g, &b)
            }
            img.SetRGBA(x, y, color.RGBA{r, g, b, 255})
        }
    }
    return png.Encode(w, img)
}

// ── Handlers ────────────────────────────────────────────────────────────────

func handleIndex(w http.ResponseWriter, r *http.Request) {
    if r.URL.Path != "/" {
        http.NotFound(w, r)
        return
    }

    fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>aHashPlace MVP</title>
  <style>
    body { font-family: sans-serif; background:#111; color:#eee; text-align:center; }
    canvas { border:2px solid #444; image-rendering:pixelated; background:#000; }
    form { margin:2em 0; }
    input { margin:0.4em; padding:0.5em; font-size:1em; }
    button { padding:0.6em 1.2em; font-size:1em; cursor:pointer; }
    #status { margin-top:1em; font-weight:bold; }
  </style>
</head>
<body>
  <h1>aHashPlace</h1>
  <p>Lowest SHA-256 hash wins each pixel. Proof = any string you choose (brute force encouraged).</p>

  <canvas id="c" width="%d" height="%d"></canvas>
  <br>

  <form id="claimForm">
    <input type="number" id="x" min="0" max="%d" placeholder="X (0-%d)" required>
    <input type="number" id="y" min="0" max="%d" placeholder="Y (0-%d)" required>
    <input type="color" id="color" value="#ff0000">
    <input type="text" id="proof" placeholder="Your proof string (try random junk)" required style="width:300px;">
    <button type="submit">Claim Pixel</button>
  </form>

  <div id="status"></div>

  <script>
    const canvas = document.getElementById('c');
    const ctx = canvas.getContext('2d');
    const status = document.getElementById('status');

    function refresh() {
      fetch('/canvas.png')
        .then(r => r.blob())
        .then(blob => {
          const url = URL.createObjectURL(blob);
          const img = new Image();
          img.onload = () => {
            ctx.drawImage(img, 0, 0, %d, %d);
            URL.revokeObjectURL(url);
          };
          img.src = url;
        })
        .catch(e => console.error(e));
    }

    document.getElementById('claimForm').addEventListener('submit', e => {
      e.preventDefault();
      const x = parseInt(document.getElementById('x').value);
      const y = parseInt(document.getElementById('y').value);
      const col = document.getElementById('color').value;
      const proof = document.getElementById('proof').value.trim();

      if (!proof) {
        status.textContent = "Need a proof string!";
        return;
      }

      fetch('/claim', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({x, y, color: col, proof})
      })
      .then(r => r.json())
      .then(data => {
        if (data.won) {
          status.textContent = "You won the pixel! Refreshing...";
          setTimeout(refresh, 500);
        } else {
          status.textContent = "Someone has a better hash there.";
        }
      })
      .catch(err => {
        status.textContent = "Error: " + err;
      });
    });

    // Initial load + auto-refresh every 8 seconds
    refresh();
    setInterval(refresh, 8000);
  </script>
</body>
</html>`, width, height, width-1, width-1, height-1, height-1, width, height)
}

func handlePNG(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Content-Type", "image/png")
    w.Header().Set("Cache-Control", "no-cache")
    if err := canvas.renderPNG(w); err != nil {
        http.Error(w, err.Error(), http.StatusInternalServerError)
    }
}

func handleClaim(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        http.Error(w, "POST only", http.StatusMethodNotAllowed)
        return
    }

    var req struct {
        X     int    `json:"x"`
        Y     int    `json:"y"`
        Color string `json:"color"`
        Proof string `json:"proof"`
    }

    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        http.Error(w, "bad json", http.StatusBadRequest)
        return
    }

    won := canvas.claim(req.X, req.Y, req.Color, req.Proof)

    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(map[string]bool{"won": won})
}