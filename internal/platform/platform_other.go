//go:build !windows

package platform

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
)

// This build exists for development and automated tests only.

var errOnlyWindows = errors.New("this action is only available on Windows")

func Protect(b []byte) ([]byte, error)            { return b, nil }
func Unprotect(b []byte) ([]byte, error)          { return b, nil }
func SystemProxy(*http.Request) (*url.URL, error) { return nil, nil }
func PreparePart(*os.File)                        {}
func MarkFromWeb(path, url, ref string)           {}
func HideWindow(*exec.Cmd)                        {}
func FreeSpace(string) (int64, bool)              { return 0, false }
func Open(string) error                           { return errOnlyWindows }
func Reveal(string) error                         { return errOnlyWindows }
func PickFolder(string) (string, error)           { return "", errOnlyWindows }
func SetAutostart(bool) error                     { return nil }
func Power(string) error                          { return errOnlyWindows }
func WatchClipboard(func() bool, func(string))    {}
func SingleInstance() bool                        { return true }
func Register(exe string) error                   { return os.WriteFile(HostManifestPath(), hostManifest(exe), 0o600) }
func Unregister()                                 {}
func Detach(*exec.Cmd)                            {}
func AllowForeground(int)                         {}
func Alert(string)                                {}
