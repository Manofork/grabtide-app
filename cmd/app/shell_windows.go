//go:build windows

package main

import (
	"bufio"
	_ "embed"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"syscall"

	"fyne.io/systray"
	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"

	"grabtide/internal/api"
	"grabtide/internal/brand"
	"grabtide/internal/platform"
)

//go:embed icon.ico
var icon []byte

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	dpi      = user32.NewProc("GetDpiForSystem")
	setPos   = user32.NewProc("SetWindowPos")
	setFront = user32.NewProc("SetForegroundWindow")
	show     = user32.NewProc("ShowWindow")
	iconic   = user32.NewProc("IsIconic")
)

func runWindow(a []string) {
	if len(a) < 6 {
		os.Exit(2)
	}
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		os.Exit(3) // the parent falls back to a browser window
	}
	runtime.LockOSThread()
	w, _ := strconv.Atoi(a[2])
	h, _ := strconv.Atoi(a[3])
	scale := 1.0
	if dpi.Find() == nil {
		if d, _, _ := dpi.Call(); d > 0 {
			scale = float64(d) / 96
		}
	}
	px := func(n int) int { return int(float64(n) * scale) }
	view := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true, DataPath: filepath.Join(platform.DataDir(), "webview"),
		WindowOptions: webview2.WindowOptions{Title: a[1], Width: uint(px(w)), Height: uint(px(h)), IconId: 1, Center: true},
	})
	if view == nil {
		os.Exit(3)
	}
	if a[5] == "true" {
		view.SetSize(px(w), px(h), webview2.HintFixed)
	} else {
		view.SetSize(px(min(w, 560)), px(min(h, 380)), webview2.HintMin)
	}
	hwnd := uintptr(view.Window())
	const noMoveSize = 0x3
	if a[4] == "true" {
		setPos.Call(hwnd, ^uintptr(0), 0, 0, 0, 0, noMoveSize) // stay on top
	}
	front := func() {
		if r, _, _ := iconic.Call(hwnd); r != 0 {
			show.Call(hwnd, 9)
		}
		setFront.Call(hwnd)
	}
	view.Bind("nativeClose", func() { view.Dispatch(view.Terminate) })
	view.Bind("nativeTitle", func(s string) { view.Dispatch(func() { view.SetTitle(s) }) })
	go func() {
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			view.Dispatch(front)
		}
		view.Dispatch(view.Terminate) // the app is gone
	}()
	view.Navigate(a[0])
	front()
	view.Run()
	os.Exit(0)
}

func openInBrowser(u string) {
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		edge := filepath.Join(os.Getenv(env), `Microsoft\Edge\Application\msedge.exe`)
		if _, err := os.Stat(edge); err == nil {
			if exec.Command(edge, "--app="+u).Start() == nil {
				return
			}
		}
	}
	platform.Open(u)
}

var trayUp atomic.Bool

func startTray(s *api.Server) {
	go func() {
		runtime.LockOSThread()
		systray.Run(func() { trayReady(s) }, nil)
	}()
}

func trayReady(s *api.Server) {
	trayUp.Store(true)
	systray.SetIcon(icon)
	systray.SetTooltip(brand.B.Name)
	main := func() { s.W.Open("main", "") }
	systray.SetOnTapped(main)
	item := func(t string, f func()) *systray.MenuItem {
		mi := systray.AddMenuItem(t, "")
		go func() {
			for range mi.ClickedCh {
				f()
			}
		}()
		return mi
	}
	check := func(t string, get func() bool, set func(bool)) {
		mi := systray.AddMenuItemCheckbox(t, "", get())
		go func() {
			for range mi.ClickedCh {
				set(!get())
				if get() {
					mi.Check()
				} else {
					mi.Uncheck()
				}
			}
		}()
	}
	item("Open "+brand.B.Name, main)
	systray.AddSeparator()
	item("Start main queue", func() { s.M.RunQueue(s.M.Queues()[0].ID, true) })
	item("Pause all", s.M.StopAll)
	systray.AddSeparator()
	check("Speed limiter", func() bool { return s.M.Settings().LimitOn }, func(b bool) {
		c := s.M.Settings()
		c.LimitOn = b
		s.M.SetSettings(c)
	})
	check("Watch clipboard for links", func() bool { return s.M.Settings().ClipboardMonitor }, func(b bool) {
		c := s.M.Settings()
		c.ClipboardMonitor = b
		s.M.SetSettings(c)
	})
	systray.AddSeparator()
	item("Exit", func() { log.Print("exit from tray"); s.Quit() })
}

func stopTray() {
	if trayUp.Load() {
		systray.Quit()
	}
}
