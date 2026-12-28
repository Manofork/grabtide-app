"""Writes the Windows resource descriptions (icon, version, manifest)."""
import json, os, subprocess, sys
root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
b = json.load(open(root + "/internal/brand/brand.json"))
v = b["version"] + ".0"
for d, desc in (("app", b["name"]), ("host", b["name"] + " browser link")):
    f = f"{root}/cmd/{d}/winres.json"
    json.dump({
        "RT_GROUP_ICON": {"#1": {"0000": "../app/icon.ico"}},
        "RT_MANIFEST": {"#1": {"0409": {"identity": {"name": b["name"], "version": v}, "description": desc, "minimum-os": "win10", "execution-level": "as invoker", "dpi-awareness": "per monitor v2", "use-common-controls-v6": True, "long-path-aware": True}}},
        "RT_VERSION": {"#1": {"0000": {"fixed": {"file_version": v, "product_version": v}, "info": {"0409": {
            "CompanyName": b["publisher"], "FileDescription": desc, "FileVersion": v, "ProductName": b["name"], "ProductVersion": b["version"],
            "OriginalFilename": b["name"] + ".exe" if d == "app" else b["id"] + "-host.exe"}}}}},
    }, open(f, "w"), indent=1)
    subprocess.run(["go-winres", "make", "--in", f, "--out", f"{root}/cmd/{d}/rsrc", "--arch", "amd64"], check=True)
    os.remove(f)
