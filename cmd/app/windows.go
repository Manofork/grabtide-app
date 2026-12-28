package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"grabtide/internal/brand"
	"grabtide/internal/platform"
)

type shape struct {
	w, h  int
	title string
	top   bool
	fixed bool
}

var shapes = map[string]shape{
	"main":     {1100, 660, "", false, false},
	"capture":  {580, 440, "Download file", true, true},
	"progress": {580, 520, "Downloading", false, false},
	"complete": {520, 330, "Download complete", true, true},
	"links":    {860, 600, "Download links", true, false},
	"power":    {460, 260, "Queue finished", true, true},
}

// windows keeps track of the child process behind every open window.
type windows struct {
	mu     sync.Mutex
	open   map[string]*child
	url    func(view, id string) string
	closed func(view, id string)
}

type child struct {
	cmd *exec.Cmd
	in  io.WriteCloser
}

func (w *windows) Open(view, id string) {
	s, ok := shapes[view]
	if !ok {
		return
	}
	if os.Getenv("GRABTIDE_DEV") != "" {
		fmt.Println("window", view, id, w.url(view, id))
		return
	}
	key := view + ":" + id
	w.mu.Lock()
	defer w.mu.Unlock()
	if c := w.open[key]; c != nil {
		platform.AllowForeground(c.cmd.Process.Pid)
		io.WriteString(c.in, "focus\n")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		log.Print(err)
		return
	}
	title := brand.B.Name
	if s.title != "" {
		title = s.title + " - " + title
	}
	flag := func(b bool) string { return strconv.FormatBool(b) }
	c := exec.Command(exe, "--window", w.url(view, id), title, strconv.Itoa(s.w), strconv.Itoa(s.h), flag(s.top), flag(s.fixed))
	in, err := c.StdinPipe()
	if err != nil {
		log.Print(err)
		return
	}
	if err := c.Start(); err != nil {
		log.Print("window: ", err)
		return
	}
	platform.AllowForeground(c.Process.Pid)
	if w.open == nil {
		w.open = map[string]*child{}
	}
	w.open[key] = &child{c, in}
	began := time.Now()
	go func() {
		err := c.Wait()
		w.mu.Lock()
		delete(w.open, key)
		w.mu.Unlock()
		if err != nil && time.Since(began) < 15*time.Second {
			// The window engine is missing or broken: use a browser window.
			log.Print("window failed, using a browser: ", err)
			openInBrowser(w.url(view, id))
			return
		}
		w.closed(view, id)
	}()
}

func (w *windows) CloseAll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.open {
		c.in.Close() // a window leaves when its pipe closes
	}
}
