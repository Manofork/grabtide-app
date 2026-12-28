//go:build !windows

package main

import "grabtide/internal/api"

func runWindow([]string)     {}
func startTray(*api.Server)  {}
func stopTray()              {}
func openInBrowser(u string) {}
