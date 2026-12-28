// The app: a background process that owns the downloads, a tray icon, and one
// small child process per window. A window that crashes cannot hurt a download.
package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"grabtide/internal/api"
	"grabtide/internal/brand"
	"grabtide/internal/engine"
	"grabtide/internal/platform"
	"grabtide/internal/ui"
)

func main() {
	args := os.Args[1:]
	exe, _ := os.Executable()
	host := filepath.Join(filepath.Dir(exe), brand.B.ID+"-host")
	if runtime.GOOS == "windows" {
		host += ".exe"
	}
	switch {
	case len(args) > 0 && args[0] == "--window":
		runWindow(args[1:])
		return
	case slices.Contains(args, "--register"):
		if err := platform.Register(host); err != nil {
			platform.Alert("The browser link could not be set up: " + err.Error())
			os.Exit(1)
		}
		return
	case slices.Contains(args, "--unregister"):
		platform.Unregister()
		return
	case slices.Contains(args, "--quit"):
		if callRunning("quit", "{}") == nil {
			for i := 0; i < 50 && callRunning("meta", "{}") == nil; i++ {
				time.Sleep(200 * time.Millisecond)
			}
			time.Sleep(500 * time.Millisecond)
		}
		return
	}
	background := slices.Contains(args, "--background")

	os.MkdirAll(platform.DataDir(), 0o700)
	if !platform.SingleInstance() {
		if background {
			return
		}
		for i := 0; i < 25; i++ {
			if callRunning("window", `{"view":"main"}`) == nil {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		platform.Alert(brand.B.Name + " is already running but does not answer. End it in Task Manager and try again.")
		return
	}
	if f, err := os.Create(filepath.Join(platform.DataDir(), "log.txt")); err == nil {
		log.SetOutput(io.MultiWriter(f, os.Stderr))
	}

	var srv *api.Server
	wins := &windows{}
	m, err := engine.New(platform.DataDir(), engine.Hooks{
		Protect: platform.Protect, Unprotect: platform.Unprotect, SystemProxy: platform.SystemProxy,
		PreparePart: platform.PreparePart, MarkFromWeb: platform.MarkFromWeb, HideWindow: platform.HideWindow,
		FreeSpace: platform.FreeSpace,
		Finished: func(id string) {
			if srv != nil && srv.M.Settings().ShowComplete {
				wins.Open("complete", id)
			}
		},
		QueueDone: func(a string) { srv.SchedulePower(a) },
	})
	if err != nil {
		platform.Alert("The settings folder cannot be used: " + err.Error())
		os.Exit(1)
	}
	quit := make(chan struct{}, 1)
	srv = &api.Server{M: m, W: wins, Token: api.Token(), ExtDir: filepath.Join(filepath.Dir(exe), "extension"),
		Quit: func() {
			select {
			case quit <- struct{}{}:
			default:
			}
		}}
	wins.url, wins.closed = srv.URL, func(view, id string) {
		if view == "capture" && m.IsPending(id) {
			m.Delete(id, false)
		}
	}
	if err := srv.Listen(ui.Files()); err != nil {
		platform.Alert("The app could not start: " + err.Error())
		os.Exit(1)
	}
	if err := platform.WriteInstance(api2instance(srv)); err != nil {
		platform.Alert("The app could not start: " + err.Error())
		os.Exit(1)
	}
	if os.Getenv("GRABTIDE_DATA") != "" {
		log.Print("test copy: the browser link is left alone")
	} else if err := platform.Register(host); err != nil {
		log.Print("browser link: ", err)
	}
	go platform.WatchClipboard(func() bool { return m.Settings().ClipboardMonitor }, srv.OfferText)
	startTray(srv)
	if !background {
		wins.Open("main", "")
	}
	if os.Getenv("GRABTIDE_DEV") != "" {
		fmt.Println(srv.URL("main", ""))
	}
	<-quit
	platform.RemoveInstance()
	wins.CloseAll()
	m.Close()
	stopTray()
}

func api2instance(s *api.Server) platform.Instance {
	return platform.Instance{Port: s.Port, Token: s.Token}
}
