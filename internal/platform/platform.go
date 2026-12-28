// Package platform hides everything specific to the operating system.
package platform

import (
	"encoding/json"
	"os"
	"path/filepath"

	"grabtide/internal/brand"
)

// DataDir holds settings, the download list and the running instance record.
func DataDir() string {
	if d := os.Getenv("GRABTIDE_DATA"); d != "" {
		return d
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	return filepath.Join(base, brand.B.Name)
}

// Instance tells the browser host how to reach the running app.
type Instance struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

func instanceFile() string { return filepath.Join(DataDir(), "run.json") }

func ReadInstance() (i Instance, err error) {
	b, err := os.ReadFile(instanceFile())
	if err == nil {
		err = json.Unmarshal(b, &i)
	}
	return
}

func WriteInstance(i Instance) error {
	b, _ := json.Marshal(i)
	return os.WriteFile(instanceFile(), b, 0o600)
}

func RemoveInstance() { os.Remove(instanceFile()) }

// hostManifest is the native messaging description browsers read.
func hostManifest(hostExe string) []byte {
	b, _ := json.MarshalIndent(map[string]any{
		"name":            brand.B.Host,
		"description":     brand.B.Name + " browser link",
		"path":            hostExe,
		"type":            "stdio",
		"allowed_origins": []string{"chrome-extension://" + brand.B.ExtensionID + "/"},
	}, "", "  ")
	return b
}

func HostManifestPath() string { return filepath.Join(DataDir(), brand.B.Host+".json") }
