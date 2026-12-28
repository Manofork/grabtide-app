"""Collects the licence texts of everything that ends up in the app."""
import glob, os, subprocess, sys

def go(*args):
    return subprocess.run(["go", *args], capture_output=True, text=True, check=True, env={**os.environ, "GOOS": "windows"}).stdout

texts = [("Go standard library and runtime", go("env", "GOROOT").strip() + "/LICENSE")]
for line in sorted(set(filter(None, go("list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}|{{.Dir}}{{end}}{{end}}", "./cmd/app", "./cmd/host").split("\n")))):
    path, d = line.split("|")
    found = sorted(glob.glob(d + "/LICENSE*") + glob.glob(d + "/COPYING*"))
    if not found:
        sys.exit(f"No licence text was found for {path}.")
    texts += [(path, f) for f in found]
    if path == "github.com/jchv/go-webview2":  # carries Microsoft's loader inside
        texts.append(("Microsoft Edge WebView2 loader", d + "/webviewloader/sdk/LICENSE.txt"))
if not any(name.startswith("Microsoft") for name, _ in texts):
    sys.exit("The licence of the WebView2 loader is missing.")
with open(sys.argv[1], "w") as out:
    for name, f in texts:  # a missing file stops the build
        text = open(f, encoding="utf-8-sig", errors="replace").read()
        if not text.strip():
            sys.exit(f"{f} is empty.")
        out.write(f"===== {name} =====\n\n{text}\n\n")
