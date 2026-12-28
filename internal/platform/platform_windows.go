//go:build windows

package platform

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/ncruces/zenity"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"grabtide/internal/brand"
)

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	kernel32        = windows.NewLazySystemDLL("kernel32.dll")
	clipSequence    = user32.NewProc("GetClipboardSequenceNumber")
	openClipboard   = user32.NewProc("OpenClipboard")
	closeClipboard  = user32.NewProc("CloseClipboard")
	getClipboard    = user32.NewProc("GetClipboardData")
	allowForeground = user32.NewProc("AllowSetForegroundWindow")
	globalLock      = kernel32.NewProc("GlobalLock")
	globalUnlock    = kernel32.NewProc("GlobalUnlock")
	globalSize      = kernel32.NewProc("GlobalSize")
)

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func take(d windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(d.Data)))
	return append([]byte(nil), unsafe.Slice(d.Data, d.Size)...)
}

// Protect encrypts with the Windows account key (DPAPI).
func Protect(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(b), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return take(out), nil
}

func Unprotect(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(b), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return take(out), nil
}

// SystemProxy follows the manual proxy set in Windows Settings.
func SystemProxy(r *http.Request) (*url.URL, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return http.ProxyFromEnvironment(r)
	}
	defer k.Close()
	if on, _, err := k.GetIntegerValue("ProxyEnable"); err != nil || on == 0 {
		return http.ProxyFromEnvironment(r)
	}
	server, _, _ := k.GetStringValue("ProxyServer")
	bypass, _, _ := k.GetStringValue("ProxyOverride")
	host := strings.ToLower(r.URL.Hostname())
	for _, p := range strings.Split(strings.ToLower(bypass), ";") {
		p = strings.TrimSpace(p)
		if p == "<local>" && !strings.Contains(host, ".") {
			return nil, nil
		}
		if ok, _ := filepath.Match(p, host); ok && p != "" {
			return nil, nil
		}
	}
	if strings.Contains(server, "=") {
		found := ""
		for _, p := range strings.Split(server, ";") {
			if s, a, ok := strings.Cut(p, "="); ok && strings.EqualFold(strings.TrimSpace(s), r.URL.Scheme) {
				found = a
			}
		}
		server = found
	}
	if server == "" {
		return nil, nil
	}
	if !strings.Contains(server, "://") {
		server = "http://" + server
	}
	return url.Parse(server)
}

// PreparePart marks the file sparse so that writing its last bytes first does
// not make Windows fill everything before them with zeros.
func PreparePart(f *os.File) {
	const fsctlSetSparse = 0x900c4
	var n uint32
	windows.DeviceIoControl(windows.Handle(f.Fd()), fsctlSetSparse, nil, 0, nil, 0, &n, nil)
}

// MarkFromWeb adds the same mark browsers add, so SmartScreen and Office
// protected view keep working for downloaded files.
func MarkFromWeb(path, u, ref string) {
	strip := func(s string) string {
		p, err := url.Parse(s)
		if err != nil {
			return ""
		}
		p.User, p.RawQuery, p.Fragment = nil, "", ""
		return p.String()
	}
	s := "[ZoneTransfer]\r\nZoneId=3\r\n"
	if r := strip(ref); r != "" {
		s += "ReferrerUrl=" + r + "\r\n"
	}
	s += "HostUrl=" + strip(u) + "\r\n"
	os.WriteFile(path+":Zone.Identifier", []byte(s), 0o644)
}

func HideWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

// Detach starts a process that outlives the browser's job object.
func Detach(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB | windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
}

func FreeSpace(dir string) (int64, bool) {
	for !exists(dir) {
		up := filepath.Dir(dir)
		if up == dir {
			return 0, false
		}
		dir = up
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, false
	}
	var free uint64
	if windows.GetDiskFreeSpaceEx(p, &free, nil, nil) != nil {
		return 0, false
	}
	return int64(free), true
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func shell(verb, file, args string) error {
	f, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	var v, a *uint16
	if verb != "" {
		v, _ = windows.UTF16PtrFromString(verb)
	}
	if args != "" {
		a, _ = windows.UTF16PtrFromString(args)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	defer windows.CoUninitialize()
	return windows.ShellExecute(0, v, f, a, nil, windows.SW_SHOWNORMAL)
}

func Open(path string) error { return shell("", path, "") }

func Reveal(path string) error {
	if !exists(path) {
		return shell("", filepath.Dir(path), "")
	}
	return shell("", "explorer.exe", `/select,"`+path+`"`)
}

func PickFolder(start string) (string, error) {
	for start != "" && !exists(start) {
		up := filepath.Dir(start)
		if up == start {
			start = ""
			break
		}
		start = up
	}
	p, err := zenity.SelectFile(zenity.Directory(), zenity.Filename(start+`\`), zenity.Title("Choose a folder"))
	if errors.Is(err, zenity.ErrCanceled) {
		return "", nil
	}
	return p, err
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func SetAutostart(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		k.DeleteValue(brand.B.Name)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(brand.B.Name, `"`+exe+`" --background`)
}

func Power(action string) error {
	var c *exec.Cmd
	switch action {
	case "shutdown":
		c = exec.Command("shutdown.exe", "/s", "/t", "0")
	case "sleep":
		c = exec.Command("rundll32.exe", "powrprof.dll,SetSuspendState", "0,1,0")
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	HideWindow(c)
	return c.Run()
}

// WatchClipboard calls found with new clipboard text while on() is true.
func WatchClipboard(on func() bool, found func(string)) {
	last, _, _ := clipSequence.Call()
	for ; ; time.Sleep(700 * time.Millisecond) {
		n, _, _ := clipSequence.Call()
		if n == last {
			continue
		}
		last = n
		if on() {
			if s := clipboardText(); s != "" {
				found(s)
			}
		}
	}
}

func clipboardText() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := openClipboard.Call(0); r == 0 {
		return ""
	}
	defer closeClipboard.Call()
	h, _, _ := getClipboard.Call(13) // CF_UNICODETEXT
	if h == 0 {
		return ""
	}
	p, _, _ := globalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer globalUnlock.Call(h)
	size, _, _ := globalSize.Call(h)
	n := min(int(size/2), 8192)
	return windows.UTF16ToString(unsafe.Slice(*(**uint16)(unsafe.Pointer(&p)), n))
}

var instanceMutex windows.Handle

// SingleInstance is false when another copy is already running.
func SingleInstance() bool {
	name := `Local\` + brand.B.Name + `-instance`
	if d := os.Getenv("GRABTIDE_DATA"); d != "" { // a separate copy for tests
		name += strings.NewReplacer(`\`, "-", ":", "").Replace(d)
	}
	n, _ := windows.UTF16PtrFromString(name)
	h, err := windows.CreateMutex(nil, false, n)
	instanceMutex = h
	return err == nil
}

// Chrome's key is also read by Brave, Vivaldi and Opera.
var browserKeys = []string{
	`Software\Google\Chrome\NativeMessagingHosts\`,
	`Software\Microsoft\Edge\NativeMessagingHosts\`,
	`Software\Chromium\NativeMessagingHosts\`,
}

// Register tells the browsers where the link program is. No admin rights needed.
func Register(hostExe string) error {
	if err := os.MkdirAll(DataDir(), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(HostManifestPath(), hostManifest(hostExe), 0o600); err != nil {
		return err
	}
	for _, p := range browserKeys {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, p+brand.B.Host, registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = k.SetStringValue("", HostManifestPath())
		k.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func Unregister() {
	for _, p := range browserKeys {
		registry.DeleteKey(registry.CURRENT_USER, p+brand.B.Host)
	}
	SetAutostart(false)
	os.Remove(HostManifestPath())
}

func AllowForeground(pid int) { allowForeground.Call(uintptr(pid)) }

func Alert(msg string) {
	t, _ := windows.UTF16PtrFromString(brand.B.Name)
	m, _ := windows.UTF16PtrFromString(msg)
	windows.MessageBox(0, m, t, windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
}
