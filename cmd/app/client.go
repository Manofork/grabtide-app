package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"grabtide/internal/platform"
)

// callRunning talks to the copy of the app that is already running.
func callRunning(method, body string) error {
	in, err := platform.ReadInstance()
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/%s", in.Port, method), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-Token", in.Token)
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return nil
}
