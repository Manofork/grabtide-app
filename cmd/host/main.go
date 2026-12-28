// The host is started by the browser. It passes messages from the extension
// to the app and starts the app when it is not running.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"grabtide/internal/brand"
	"grabtide/internal/platform"
)

type message struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

var client = &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{}}

func post(method string, body []byte) ([]byte, error) {
	in, err := platform.ReadInstance()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/%s", in.Port, method), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Token", in.Token)
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("the app answered %d", res.StatusCode)
	}
	return io.ReadAll(res.Body)
}

var launch sync.Mutex

func ensureApp() error {
	launch.Lock()
	defer launch.Unlock()
	if _, err := post("meta", []byte("{}")); err == nil {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	app := filepath.Join(filepath.Dir(exe), brand.B.Name)
	if runtime.GOOS == "windows" {
		app += ".exe"
	}
	c := exec.Command(app, "--background")
	platform.Detach(c)
	if c.Start() != nil { // some jobs do not allow breaking away
		c = exec.Command(app, "--background")
		if err := c.Start(); err != nil {
			return err
		}
	}
	for i := 0; i < 50; i++ {
		time.Sleep(200 * time.Millisecond)
		if _, err = post("meta", []byte("{}")); err == nil {
			return nil
		}
	}
	return errors.New(brand.B.Name + " did not start")
}

func handle(m message) []byte {
	fail := func(s string) []byte {
		b, _ := json.Marshal(map[string]any{"id": m.ID, "ok": false, "error": s})
		return b
	}
	if !strings.HasPrefix(m.Method, "ext.") {
		return fail("not allowed")
	}
	if len(m.Params) == 0 {
		m.Params = []byte("{}")
	}
	// Asking for the settings must not start the app, or it would open every
	// time the browser does.
	if m.Method != "ext.config" {
		if err := ensureApp(); err != nil {
			return fail(err.Error())
		}
	}
	b, err := post(m.Method, m.Params)
	if err != nil {
		return fail(err.Error())
	}
	var res map[string]any
	if json.Unmarshal(b, &res) != nil {
		return fail("bad answer from the app")
	}
	res["id"] = m.ID
	b, _ = json.Marshal(res)
	return b
}

func main() {
	var out sync.Mutex
	var wg sync.WaitGroup
	for {
		var n uint32
		if binary.Read(os.Stdin, binary.LittleEndian, &n) != nil || n > 64<<20 {
			break
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(os.Stdin, buf); err != nil {
			break
		}
		var m message
		if json.Unmarshal(buf, &m) != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := handle(m)
			out.Lock()
			defer out.Unlock()
			binary.Write(os.Stdout, binary.LittleEndian, uint32(len(b)))
			os.Stdout.Write(b)
		}()
	}
	wg.Wait()
}
