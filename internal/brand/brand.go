// Package brand is the single place that holds the product name. Edit
// brand.json and run build.sh to rename the app, installer and extension.
package brand

import (
	_ "embed"
	"encoding/json"
)

//go:embed brand.json
var raw []byte

type Info struct {
	Name, ID, Host, Publisher, Version, Contact string
	ExtensionID, ExtensionKey                   string
}

var B = func() (i Info) {
	if err := json.Unmarshal(raw, &i); err != nil {
		panic(err)
	}
	return
}()
